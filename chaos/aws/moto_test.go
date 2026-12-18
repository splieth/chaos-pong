package aws

import (
	"fmt"
	"net/http"
	"os"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	"github.com/aws/aws-sdk-go-v2/service/ec2/types"
	"github.com/splieth/chaos-pong/chaos"
	"github.com/splieth/chaos-pong/chaos/chaostest"
	"github.com/stretchr/testify/require"
)

const motoRegion = "eu-central-1"

// TestProvider_KeepsToTheRulesOnMoto runs the provider against a simulated
// AWS, from loading the credentials to deleting volumes. "make test-moto"
// starts one.
func TestProvider_KeepsToTheRulesOnMoto(t *testing.T) {
	url := os.Getenv("MOTO_URL")
	if url == "" {
		t.Skip("MOTO_URL is not set")
	}
	useAWSConfig(t, "")
	t.Setenv("AWS_ENDPOINT_URL", url)
	t.Setenv("AWS_ACCESS_KEY_ID", "moto")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "moto")

	chaostest.TestCloud(t, func(t *testing.T) chaostest.Cloud {
		response, err := http.Post(url+"/moto-api/reset", "", nil)
		require.NoError(t, err)
		require.NoError(t, response.Body.Close())

		client, err := newClient(ctx, motoRegion, "")
		require.NoError(t, err)
		images, err := client.DescribeImages(ctx, &ec2.DescribeImagesInput{Owners: []string{"amazon"}})
		require.NoError(t, err)
		require.NotEmpty(t, images.Images)

		cloud := &moto{t: t, client: client, image: images.Images[0].ImageId}
		cloud.host = cloud.run(nil)
		return cloud
	})
}

type moto struct {
	t      *testing.T
	client *ec2.Client
	image  *string
	host   types.Instance // carries the volumes, has no tags

	instances, volumes []string
}

func (m *moto) Add(tags map[string]string) []string {
	instance := m.run(tags)
	m.instances = append(m.instances, *instance.InstanceId)

	volume, err := m.client.CreateVolume(ctx, &ec2.CreateVolumeInput{
		AvailabilityZone:  m.host.Placement.AvailabilityZone,
		Size:              aws.Int32(1),
		TagSpecifications: tagSpecifications(types.ResourceTypeVolume, tags),
	})
	require.NoError(m.t, err)
	_, err = m.client.AttachVolume(ctx, &ec2.AttachVolumeInput{
		VolumeId:   volume.VolumeId,
		InstanceId: m.host.InstanceId,
		Device:     aws.String(fmt.Sprintf("/dev/sd%c", 'f'+len(m.volumes))),
	})
	require.NoError(m.t, err)
	m.volumes = append(m.volumes, *volume.VolumeId)

	return []string{*instance.InstanceId, *volume.VolumeId}
}

func (m *moto) run(tags map[string]string) types.Instance {
	reservation, err := m.client.RunInstances(ctx, &ec2.RunInstancesInput{
		ImageId:           m.image,
		InstanceType:      types.InstanceTypeT3Micro,
		MinCount:          aws.Int32(1),
		MaxCount:          aws.Int32(1),
		TagSpecifications: tagSpecifications(types.ResourceTypeInstance, tags),
	})
	require.NoError(m.t, err)
	return reservation.Instances[0]
}

func tagSpecifications(resource types.ResourceType, tags map[string]string) []types.TagSpecification {
	if len(tags) == 0 {
		return nil
	}
	specification := types.TagSpecification{ResourceType: resource}
	for key, value := range tags {
		specification.Tags = append(specification.Tags, types.Tag{Key: aws.String(key), Value: aws.String(value)})
	}
	return []types.TagSpecification{specification}
}

func (m *moto) Alive() []string {
	var alive []string
	instances, err := m.client.DescribeInstances(ctx, &ec2.DescribeInstancesInput{
		Filters: []types.Filter{filter("instance-id", m.instances...), filter("instance-state-name", "running")},
	})
	require.NoError(m.t, err)
	for _, reservation := range instances.Reservations {
		for _, instance := range reservation.Instances {
			alive = append(alive, *instance.InstanceId)
		}
	}
	volumes, err := m.client.DescribeVolumes(ctx, &ec2.DescribeVolumesInput{
		Filters: []types.Filter{filter("volume-id", m.volumes...)},
	})
	require.NoError(m.t, err)
	for _, volume := range volumes.Volumes {
		alive = append(alive, *volume.VolumeId)
	}
	return alive
}

func (m *moto) Open(env chaos.Env) (chaos.Stage, error) {
	return provider{}.Open(ctx, env, chaos.ProviderConfig{Options: map[string]string{"region": motoRegion}})
}
