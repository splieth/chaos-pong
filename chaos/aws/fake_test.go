package aws

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	"github.com/aws/aws-sdk-go-v2/service/ec2/types"
	"github.com/aws/smithy-go"
	"github.com/splieth/chaos-pong/chaos"
)

// fakeEC2 behaves like EC2 where the provider depends on it: it filters by
// tag and state, serves one resource per page, answers dry runs with an
// error and refuses to delete a volume that is still attached.
type fakeEC2 struct {
	mu        sync.Mutex
	instances []*fakeInstance
	volumes   []*fakeVolume
	host      *fakeInstance // carries the volumes, has no tags
	created   int

	// fail makes an operation fail, by name.
	fail map[string]error
	// slowDetach is how many DescribeVolumes calls a detach takes.
	slowDetach int

	dryRuns int
	detachs []ec2.DetachVolumeInput
}

type fakeInstance struct {
	id      string
	tags    map[string]string
	running bool
}

type fakeVolume struct {
	id        string
	tags      map[string]string
	attached  bool
	detaching int // DescribeVolumes calls until it is free, 0 means it stays
}

const fakeDevice = "/dev/sdf"

func (f *fakeEC2) addInstance(tags map[string]string) *fakeInstance {
	f.created++
	instance := &fakeInstance{id: fmt.Sprint("i-", f.created), tags: tags, running: true}
	f.instances = append(f.instances, instance)
	return instance
}

func (f *fakeEC2) addVolume(tags map[string]string, attached bool) *fakeVolume {
	f.created++
	volume := &fakeVolume{id: fmt.Sprint("vol-", f.created), tags: tags, attached: attached}
	f.volumes = append(f.volumes, volume)
	return volume
}

// --- chaostest.Cloud ---

func (f *fakeEC2) Add(tags map[string]string) []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.host == nil {
		f.host = f.addInstance(nil)
	}
	return []string{f.addInstance(tags).id, f.addVolume(tags, true).id}
}

func (f *fakeEC2) Alive() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var alive []string
	for _, instance := range f.instances {
		if instance.running && instance != f.host {
			alive = append(alive, instance.id)
		}
	}
	for _, volume := range f.volumes {
		alive = append(alive, volume.id)
	}
	return alive
}

func (f *fakeEC2) Open(env chaos.Env) (chaos.Stage, error) {
	return openStage(context.Background(), f, env, chaos.ProviderConfig{})
}

// --- EC2 ---

func (f *fakeEC2) DescribeInstances(_ context.Context, in *ec2.DescribeInstancesInput, _ ...func(*ec2.Options)) (*ec2.DescribeInstancesOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.fail["DescribeInstances"]; err != nil {
		return nil, err
	}

	var found []types.Instance
	for _, instance := range f.instances {
		state := types.InstanceStateNameTerminated
		if instance.running {
			state = types.InstanceStateNameRunning
		}
		if matches(in.Filters, instance.tags, map[string]string{"instance-state-name": string(state)}) {
			found = append(found, types.Instance{InstanceId: aws.String(instance.id)})
		}
	}
	page, next := onePage(found, in.NextToken)
	return &ec2.DescribeInstancesOutput{Reservations: []types.Reservation{{Instances: page}}, NextToken: next}, nil
}

func (f *fakeEC2) DescribeVolumes(_ context.Context, in *ec2.DescribeVolumesInput, _ ...func(*ec2.Options)) (*ec2.DescribeVolumesOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.fail["DescribeVolumes"]; err != nil {
		return nil, err
	}

	for _, id := range in.VolumeIds {
		if f.volume(&id) == nil {
			return nil, apiError("InvalidVolume.NotFound")
		}
	}
	var found []types.Volume
	for _, volume := range f.volumes {
		if volume.detaching > 0 {
			if volume.detaching--; volume.detaching == 0 {
				volume.attached = false
			}
		}
		described := types.Volume{VolumeId: aws.String(volume.id), State: types.VolumeStateAvailable}
		if volume.attached {
			state := types.VolumeAttachmentStateAttached
			if volume.detaching > 0 {
				state = types.VolumeAttachmentStateDetaching
			}
			described.State = types.VolumeStateInUse
			described.Attachments = []types.VolumeAttachment{{
				InstanceId: aws.String(f.host.id),
				Device:     aws.String(fakeDevice),
				State:      state,
			}}
		}
		byID := len(in.VolumeIds) == 0 || slices.Contains(in.VolumeIds, volume.id)
		if byID && matches(in.Filters, volume.tags, map[string]string{"status": string(described.State)}) {
			found = append(found, described)
		}
	}
	page, next := onePage(found, in.NextToken)
	return &ec2.DescribeVolumesOutput{Volumes: page, NextToken: next}, nil
}

func (f *fakeEC2) TerminateInstances(_ context.Context, in *ec2.TerminateInstancesInput, _ ...func(*ec2.Options)) (*ec2.TerminateInstancesOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.check("TerminateInstances", in.DryRun); err != nil {
		return nil, err
	}
	for _, instance := range f.instances {
		if slices.Contains(in.InstanceIds, instance.id) {
			instance.running = false
		}
	}
	return &ec2.TerminateInstancesOutput{}, nil
}

func (f *fakeEC2) DetachVolume(_ context.Context, in *ec2.DetachVolumeInput, _ ...func(*ec2.Options)) (*ec2.DetachVolumeOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.detachs = append(f.detachs, *in)
	if err := f.check("DetachVolume", in.DryRun); err != nil {
		return nil, err
	}
	volume := f.volume(in.VolumeId)
	switch {
	case volume == nil:
		return nil, apiError("InvalidVolume.NotFound")
	case !volume.attached || volume.detaching > 0:
		return nil, apiError("IncorrectState")
	case aws.ToString(in.InstanceId) != f.host.id || aws.ToString(in.Device) != fakeDevice:
		return nil, apiError("InvalidAttachment.NotFound")
	}
	if volume.detaching = f.slowDetach; volume.detaching == 0 {
		volume.attached = false
	}
	return &ec2.DetachVolumeOutput{}, nil
}

func (f *fakeEC2) DeleteVolume(_ context.Context, in *ec2.DeleteVolumeInput, _ ...func(*ec2.Options)) (*ec2.DeleteVolumeOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.check("DeleteVolume", in.DryRun); err != nil {
		return nil, err
	}
	volume := f.volume(in.VolumeId)
	switch {
	case volume == nil:
		return nil, apiError("InvalidVolume.NotFound")
	case volume.attached:
		return nil, apiError("VolumeInUse")
	}
	f.volumes = slices.DeleteFunc(f.volumes, func(v *fakeVolume) bool { return v == volume })
	return &ec2.DeleteVolumeOutput{}, nil
}

// check is what happens before an operation changes anything.
func (f *fakeEC2) check(operation string, dryRun *bool) error {
	if err := f.fail[operation]; err != nil {
		return err
	}
	if aws.ToBool(dryRun) {
		f.dryRuns++
		return apiError("DryRunOperation")
	}
	return nil
}

func (f *fakeEC2) volume(id *string) *fakeVolume {
	for _, volume := range f.volumes {
		if volume.id == aws.ToString(id) {
			return volume
		}
	}
	return nil
}

func apiError(code string) error {
	return &smithy.GenericAPIError{Code: code, Message: "says the fake"}
}

// matches applies EC2 filters. It panics on one it doesn't know, so a new
// filter can't pass the tests unchecked.
func matches(filters []types.Filter, tags, fields map[string]string) bool {
	for _, filter := range filters {
		name := aws.ToString(filter.Name)
		value, known := fields[name]
		if key, isTag := strings.CutPrefix(name, "tag:"); isTag {
			value, known = tags[key], true
		}
		if !known {
			panic("the fake doesn't know the filter " + name)
		}
		if !slices.Contains(filter.Values, value) {
			return false
		}
	}
	return true
}

// onePage returns the item the token points at and the token for the next.
func onePage[T any](items []T, token *string) ([]T, *string) {
	start, _ := strconv.Atoi(aws.ToString(token))
	if start >= len(items) {
		return nil, nil
	}
	if start+1 == len(items) {
		return items[start : start+1], nil
	}
	return items[start : start+1], aws.String(strconv.Itoa(start + 1))
}
