package aws

import (
	"context"
	"errors"
	"testing"

	"github.com/aws/aws-sdk-go/aws"
	"github.com/aws/aws-sdk-go/aws/request"
	"github.com/aws/aws-sdk-go/service/ec2"
	"github.com/aws/aws-sdk-go/service/ec2/ec2iface"
	"github.com/splieth/chaos-pong/chaos"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeEC2 serves one instance per page and records destructive calls.
type fakeEC2 struct {
	ec2iface.EC2API
	instances []*ec2.Instance

	listErr, terminateErr, detachErr, deleteErr error

	filters                       []*ec2.Filter
	terminated, detached, deleted []string
}

func (f *fakeEC2) DescribeInstancesPagesWithContext(_ aws.Context, in *ec2.DescribeInstancesInput, fn func(*ec2.DescribeInstancesOutput, bool) bool, _ ...request.Option) error {
	f.filters = in.Filters
	for i, instance := range f.instances {
		page := &ec2.DescribeInstancesOutput{
			Reservations: []*ec2.Reservation{{Instances: []*ec2.Instance{instance}}},
		}
		if !fn(page, i == len(f.instances)-1) {
			break
		}
	}
	return f.listErr
}

func (f *fakeEC2) TerminateInstancesWithContext(_ aws.Context, in *ec2.TerminateInstancesInput, _ ...request.Option) (*ec2.TerminateInstancesOutput, error) {
	f.terminated = append(f.terminated, aws.StringValueSlice(in.InstanceIds)...)
	return &ec2.TerminateInstancesOutput{}, f.terminateErr
}

func (f *fakeEC2) DetachVolumeWithContext(_ aws.Context, in *ec2.DetachVolumeInput, _ ...request.Option) (*ec2.VolumeAttachment, error) {
	f.detached = append(f.detached, *in.VolumeId)
	return &ec2.VolumeAttachment{}, f.detachErr
}

func (f *fakeEC2) DeleteVolumeWithContext(_ aws.Context, in *ec2.DeleteVolumeInput, _ ...request.Option) (*ec2.DeleteVolumeOutput, error) {
	f.deleted = append(f.deleted, *in.VolumeId)
	return &ec2.DeleteVolumeOutput{}, f.deleteErr
}

func instance(id string, volumes ...string) *ec2.Instance {
	result := &ec2.Instance{InstanceId: aws.String(id)}
	for _, volume := range volumes {
		result.BlockDeviceMappings = append(result.BlockDeviceMappings, &ec2.InstanceBlockDeviceMapping{
			Ebs: &ec2.EbsInstanceBlockDevice{VolumeId: aws.String(volume)},
		})
	}
	return result
}

func TestRunningInstances_ReadsAllPages(t *testing.T) {
	client := &fakeEC2{instances: []*ec2.Instance{instance("i-1"), instance("i-2"), instance("i-3")}}

	instances, err := runningInstances(context.Background(), client)

	require.NoError(t, err)
	assert.Len(t, instances, 3)
	require.Len(t, client.filters, 1)
	assert.Equal(t, "instance-state-name", *client.filters[0].Name)
	assert.Equal(t, []string{"running"}, aws.StringValueSlice(client.filters[0].Values))
}

func TestInstanceTerminate(t *testing.T) {
	client := &fakeEC2{instances: []*ec2.Instance{instance("i-1")}}

	result := instanceTerminate{client: client}.Execute(context.Background())

	assert.True(t, result.Success)
	assert.Equal(t, "i-1", result.Target)
	assert.Equal(t, []string{"i-1"}, client.terminated)
}

func TestInstanceTerminate_Failures(t *testing.T) {
	broken := errors.New("denied")
	tests := map[string]struct {
		client  *fakeEC2
		target  string
		message string
	}{
		"no instances": {&fakeEC2{}, "", "no running instances"},
		"list fails":   {&fakeEC2{listErr: broken}, "", "listing instances: denied"},
		"terminate fails": {
			&fakeEC2{instances: []*ec2.Instance{instance("i-1")}, terminateErr: broken},
			"i-1", "terminating instance: denied",
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			result := instanceTerminate{client: tt.client}.Execute(context.Background())
			assert.Equal(t, chaos.Failed(tt.target, tt.message), result)
		})
	}
}

func TestEBSDestroy(t *testing.T) {
	client := &fakeEC2{instances: []*ec2.Instance{instance("i-1"), instance("i-2", "vol-1")}}

	result := ebsDestroy{client: client}.Execute(context.Background())

	assert.True(t, result.Success)
	assert.Equal(t, "vol-1", result.Target)
	assert.Equal(t, []string{"vol-1"}, client.detached)
	assert.Equal(t, []string{"vol-1"}, client.deleted)
}

func TestEBSDestroy_Failures(t *testing.T) {
	broken := errors.New("denied")
	withVolume := []*ec2.Instance{instance("i-1", "vol-1")}
	tests := map[string]struct {
		client  *fakeEC2
		target  string
		message string
	}{
		"no volumes":   {&fakeEC2{instances: []*ec2.Instance{instance("i-1")}}, "", "no attached EBS volumes"},
		"list fails":   {&fakeEC2{listErr: broken}, "", "listing instances: denied"},
		"detach fails": {&fakeEC2{instances: withVolume, detachErr: broken}, "vol-1", "detaching volume: denied"},
		"delete fails": {&fakeEC2{instances: withVolume, deleteErr: broken}, "vol-1", "deleting volume: denied"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			result := ebsDestroy{client: tt.client}.Execute(context.Background())
			assert.Equal(t, chaos.Failed(tt.target, tt.message), result)
			if tt.client.detachErr != nil {
				assert.Empty(t, tt.client.deleted)
			}
		})
	}
}
