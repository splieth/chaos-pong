package aws

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go/aws"
	"github.com/aws/aws-sdk-go/aws/awserr"
	"github.com/aws/aws-sdk-go/aws/request"
	"github.com/aws/aws-sdk-go/service/ec2"
	"github.com/aws/aws-sdk-go/service/ec2/ec2iface"
	"github.com/splieth/chaos-pong/chaos"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeEC2 serves one resource per page and records what it was asked to
// destroy. Like AWS, it answers dry runs with a DryRunOperation error.
type fakeEC2 struct {
	ec2iface.EC2API
	instances, volumes []string

	listErr, terminateErr, detachErr, deleteErr error

	filters                       map[string]string
	terminated, detached, deleted []string
	dryRuns                       int
}

func (f *fakeEC2) list(filters []*ec2.Filter, ids []string, page func(id string, last bool) bool) error {
	f.filters = map[string]string{}
	for _, filter := range filters {
		f.filters[*filter.Name] = *filter.Values[0]
	}
	for i, id := range ids {
		if !page(id, i == len(ids)-1) {
			break
		}
	}
	return f.listErr
}

func (f *fakeEC2) destroy(log *[]string, id *string, dryRun *bool, err error) error {
	if err != nil {
		return err
	}
	if aws.BoolValue(dryRun) {
		f.dryRuns++
		return awserr.New("DryRunOperation", "Request would have succeeded, but DryRun flag is set.", nil)
	}
	*log = append(*log, *id)
	return nil
}

func (f *fakeEC2) DescribeInstancesPagesWithContext(_ aws.Context, in *ec2.DescribeInstancesInput, fn func(*ec2.DescribeInstancesOutput, bool) bool, _ ...request.Option) error {
	return f.list(in.Filters, f.instances, func(id string, last bool) bool {
		return fn(&ec2.DescribeInstancesOutput{Reservations: []*ec2.Reservation{
			{Instances: []*ec2.Instance{{InstanceId: aws.String(id)}}},
		}}, last)
	})
}

func (f *fakeEC2) DescribeVolumesPagesWithContext(_ aws.Context, in *ec2.DescribeVolumesInput, fn func(*ec2.DescribeVolumesOutput, bool) bool, _ ...request.Option) error {
	return f.list(in.Filters, f.volumes, func(id string, last bool) bool {
		return fn(&ec2.DescribeVolumesOutput{Volumes: []*ec2.Volume{{VolumeId: aws.String(id)}}}, last)
	})
}

func (f *fakeEC2) TerminateInstancesWithContext(_ aws.Context, in *ec2.TerminateInstancesInput, _ ...request.Option) (*ec2.TerminateInstancesOutput, error) {
	return nil, f.destroy(&f.terminated, in.InstanceIds[0], in.DryRun, f.terminateErr)
}

func (f *fakeEC2) DetachVolumeWithContext(_ aws.Context, in *ec2.DetachVolumeInput, _ ...request.Option) (*ec2.VolumeAttachment, error) {
	return nil, f.destroy(&f.detached, in.VolumeId, in.DryRun, f.detachErr)
}

func (f *fakeEC2) DeleteVolumeWithContext(_ aws.Context, in *ec2.DeleteVolumeInput, _ ...request.Option) (*ec2.DeleteVolumeOutput, error) {
	return nil, f.destroy(&f.deleted, in.VolumeId, in.DryRun, f.deleteErr)
}

var (
	live   = chaos.Env{Scope: "mario"}
	dryRun = chaos.Env{Scope: "mario", DryRun: true}
)

// useAWSConfig replaces the AWS setup of whoever runs the tests.
func useAWSConfig(t *testing.T, content string) {
	t.Helper()
	for _, env := range os.Environ() {
		if name, _, _ := strings.Cut(env, "="); strings.HasPrefix(name, "AWS_") {
			t.Setenv(name, "")
		}
	}
	path := filepath.Join(t.TempDir(), "config")
	require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
	t.Setenv("AWS_CONFIG_FILE", path)
	t.Setenv("AWS_SHARED_CREDENTIALS_FILE", path)
}

func TestNewStage(t *testing.T) {
	useAWSConfig(t, "")
	region := map[string]string{"region": "eu-central-1"}

	stage, err := newStage(live, chaos.ProviderConfig{Options: region})
	require.NoError(t, err)
	assert.Len(t, stage.Actions, 2)

	stage, err = newStage(live, chaos.ProviderConfig{Options: region, Actions: []string{ebsDestroyName}})
	require.NoError(t, err)
	require.Len(t, stage.Actions, 1)
	assert.Equal(t, ebsDestroyName, stage.Actions[0].Name())

	_, err = newStage(live, chaos.ProviderConfig{})
	assert.ErrorContains(t, err, "region is missing")

	useAWSConfig(t, "[broken")
	_, err = newStage(live, chaos.ProviderConfig{Options: region})
	assert.ErrorContains(t, err, "failed to load config file")
}

func TestListing_OnlyFindsTaggedResourcesInUse(t *testing.T) {
	client := &fakeEC2{instances: []string{"i-1", "i-2"}, volumes: []string{"vol-1", "vol-2"}}

	instances, err := runningInstances(context.Background(), client, "shared")
	require.NoError(t, err)
	assert.Equal(t, []string{"i-1", "i-2"}, instances)
	assert.Equal(t, map[string]string{"tag:chaos-engine": "shared", "instance-state-name": "running"}, client.filters)

	volumes, err := attachedVolumes(context.Background(), client, "shared")
	require.NoError(t, err)
	assert.Equal(t, []string{"vol-1", "vol-2"}, volumes)
	assert.Equal(t, map[string]string{"tag:chaos-engine": "shared", "attachment.status": "attached"}, client.filters)
}

func TestInstanceTerminate_Live(t *testing.T) {
	client := &fakeEC2{instances: []string{"i-1"}}

	result := instanceTerminate{client, live}.Execute(context.Background())

	assert.Equal(t, chaos.Succeeded("i-1", "Terminated EC2 instance"), result)
	assert.Equal(t, []string{"i-1"}, client.terminated)
	assert.Equal(t, "mario", client.filters["tag:chaos-engine"])
}

func TestInstanceTerminate_DryRun(t *testing.T) {
	client := &fakeEC2{instances: []string{"i-1"}}

	result := instanceTerminate{client, dryRun}.Execute(context.Background())

	assert.Equal(t, chaos.Succeeded("i-1", "Would terminate EC2 instance"), result)
	assert.Equal(t, 1, client.dryRuns)
	assert.Empty(t, client.terminated)
}

func TestEBSDestroy_Live(t *testing.T) {
	client := &fakeEC2{volumes: []string{"vol-1"}}

	result := ebsDestroy{client, live}.Execute(context.Background())

	assert.Equal(t, chaos.Succeeded("vol-1", "Destroyed EBS volume"), result)
	assert.Equal(t, []string{"vol-1"}, client.detached)
	assert.Equal(t, []string{"vol-1"}, client.deleted)
	assert.Equal(t, "mario", client.filters["tag:chaos-engine"])
}

func TestEBSDestroy_DryRun(t *testing.T) {
	client := &fakeEC2{volumes: []string{"vol-1"}}

	result := ebsDestroy{client, dryRun}.Execute(context.Background())

	assert.Equal(t, chaos.Succeeded("vol-1", "Would destroy EBS volume"), result)
	assert.Equal(t, 2, client.dryRuns)
	assert.Empty(t, client.detached)
	assert.Empty(t, client.deleted)
}

func TestActions_Failures(t *testing.T) {
	denied := errors.New("denied")
	instances, volumes := []string{"i-1"}, []string{"vol-1"}
	tests := map[string]struct {
		client *fakeEC2
		action func(ec2iface.EC2API, chaos.Env) chaos.Action
		want   chaos.Result
	}{
		"no instances":    {&fakeEC2{}, newTerminate, chaos.Failed("", "no running instances tagged chaos-engine=mario")},
		"list instances":  {&fakeEC2{listErr: denied}, newTerminate, chaos.Failed("", "listing instances: denied")},
		"terminate fails": {&fakeEC2{instances: instances, terminateErr: denied}, newTerminate, chaos.Failed("i-1", "terminating instance: denied")},
		"no volumes":      {&fakeEC2{}, newDestroy, chaos.Failed("", "no attached EBS volumes tagged chaos-engine=mario")},
		"list volumes":    {&fakeEC2{listErr: denied}, newDestroy, chaos.Failed("", "listing volumes: denied")},
		"detach fails":    {&fakeEC2{volumes: volumes, detachErr: denied}, newDestroy, chaos.Failed("vol-1", "detaching volume: denied")},
		"delete fails":    {&fakeEC2{volumes: volumes, deleteErr: denied}, newDestroy, chaos.Failed("vol-1", "deleting volume: denied")},
	}
	for name, tt := range tests {
		for _, env := range []chaos.Env{live, dryRun} {
			t.Run(name, func(t *testing.T) {
				assert.Equal(t, tt.want, tt.action(tt.client, env).Execute(context.Background()))
				assert.Empty(t, tt.client.deleted)
			})
		}
	}
}

func newTerminate(client ec2iface.EC2API, env chaos.Env) chaos.Action {
	return instanceTerminate{client, env}
}

func newDestroy(client ec2iface.EC2API, env chaos.Env) chaos.Action {
	return ebsDestroy{client, env}
}
