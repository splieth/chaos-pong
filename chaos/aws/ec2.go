package aws

import (
	"context"
	"math/rand"

	"github.com/aws/aws-sdk-go/aws"
	"github.com/aws/aws-sdk-go/aws/session"
	"github.com/aws/aws-sdk-go/service/ec2"
	"github.com/aws/aws-sdk-go/service/ec2/ec2iface"
	"github.com/splieth/chaos-pong/chaos"
)

const (
	instanceTerminateName = "ec2-instance-terminate"
	ebsDestroyName        = "ebs-destroy"
)

func init() {
	chaos.RegisterProvider("aws", newActions)
}

// TODO: limit actions to the resources of the scope. Every scope currently
// covers all running instances in the region.
func newActions(_ string, cfg chaos.ProviderConfig) ([]chaos.Action, error) {
	client, err := newClient(cfg.Options["region"], cfg.Options["profile"])
	if err != nil {
		return nil, err
	}

	var actions []chaos.Action
	if cfg.HasAction(instanceTerminateName) {
		actions = append(actions, instanceTerminate{client: client})
	}
	if cfg.HasAction(ebsDestroyName) {
		actions = append(actions, ebsDestroy{client: client})
	}
	return actions, nil
}

func newClient(region, profile string) (ec2iface.EC2API, error) {
	opts := session.Options{
		SharedConfigState: session.SharedConfigEnable,
		Profile:           profile,
	}
	if region != "" {
		opts.Config.Region = aws.String(region)
	}

	sess, err := session.NewSessionWithOptions(opts)
	if err != nil {
		return nil, err
	}
	return ec2.New(sess), nil
}

// instanceTerminate terminates a random running instance.
type instanceTerminate struct {
	client ec2iface.EC2API
}

func (instanceTerminate) Name() string { return instanceTerminateName }

func (a instanceTerminate) Execute(ctx context.Context) chaos.Result {
	instances, err := runningInstances(ctx, a.client)
	if err != nil {
		return chaos.Failed("", "listing instances: "+err.Error())
	}
	if len(instances) == 0 {
		return chaos.Failed("", "no running instances")
	}

	id := aws.StringValue(instances[rand.Intn(len(instances))].InstanceId)
	_, err = a.client.TerminateInstancesWithContext(ctx, &ec2.TerminateInstancesInput{
		InstanceIds: []*string{aws.String(id)},
	})
	if err != nil {
		return chaos.Failed(id, "terminating instance: "+err.Error())
	}
	return chaos.Succeeded(id, "Terminated EC2 instance")
}

// ebsDestroy deletes a random volume attached to a running instance.
type ebsDestroy struct {
	client ec2iface.EC2API
}

func (ebsDestroy) Name() string { return ebsDestroyName }

func (a ebsDestroy) Execute(ctx context.Context) chaos.Result {
	instances, err := runningInstances(ctx, a.client)
	if err != nil {
		return chaos.Failed("", "listing instances: "+err.Error())
	}
	volumes := attachedVolumes(instances)
	if len(volumes) == 0 {
		return chaos.Failed("", "no attached EBS volumes")
	}

	id := volumes[rand.Intn(len(volumes))]
	_, err = a.client.DetachVolumeWithContext(ctx, &ec2.DetachVolumeInput{
		Force:    aws.Bool(true),
		VolumeId: aws.String(id),
	})
	if err != nil {
		return chaos.Failed(id, "detaching volume: "+err.Error())
	}
	_, err = a.client.DeleteVolumeWithContext(ctx, &ec2.DeleteVolumeInput{VolumeId: aws.String(id)})
	if err != nil {
		return chaos.Failed(id, "deleting volume: "+err.Error())
	}
	return chaos.Succeeded(id, "Destroyed EBS volume")
}

func runningInstances(ctx context.Context, client ec2iface.EC2API) ([]*ec2.Instance, error) {
	input := &ec2.DescribeInstancesInput{
		Filters: []*ec2.Filter{{
			Name:   aws.String("instance-state-name"),
			Values: []*string{aws.String(ec2.InstanceStateNameRunning)},
		}},
	}

	var instances []*ec2.Instance
	err := client.DescribeInstancesPagesWithContext(ctx, input, func(page *ec2.DescribeInstancesOutput, _ bool) bool {
		for _, reservation := range page.Reservations {
			instances = append(instances, reservation.Instances...)
		}
		return true
	})
	return instances, err
}

func attachedVolumes(instances []*ec2.Instance) []string {
	var ids []string
	for _, instance := range instances {
		for _, mapping := range instance.BlockDeviceMappings {
			if mapping.Ebs != nil && mapping.Ebs.VolumeId != nil {
				ids = append(ids, *mapping.Ebs.VolumeId)
			}
		}
	}
	return ids
}
