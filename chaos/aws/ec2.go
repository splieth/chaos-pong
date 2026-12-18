// Package aws is a chaos provider for EC2 instances and EBS volumes.
package aws

import (
	"context"
	"errors"
	"fmt"
	"math/rand"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	"github.com/aws/aws-sdk-go-v2/service/ec2/types"
	"github.com/aws/smithy-go"
	"github.com/splieth/chaos-pong/chaos"
)

const (
	instanceTerminateName = "ec2-instance-terminate"
	ebsDestroyName        = "ebs-destroy"

	// maxDetachWait is how long a volume may take to let go of its instance.
	// The timeout of the engine usually ends the wait earlier.
	maxDetachWait = 5 * time.Minute
)

func init() {
	chaos.RegisterProvider("aws", provider{})
}

type provider struct{}

func (provider) Info() chaos.Info {
	return chaos.Info{
		Actions:  []string{instanceTerminateName, ebsDestroyName},
		Options:  []string{"region", "profile"},
		Required: []string{"region"},
	}
}

func (provider) Check(chaos.ProviderConfig) error { return nil }

func (provider) Open(ctx context.Context, env chaos.Env, cfg chaos.ProviderConfig) (chaos.Stage, error) {
	client, err := newClient(ctx, cfg.Options["region"], cfg.Options["profile"])
	if err != nil {
		return nil, err
	}
	opened, err := openStage(ctx, client, env, cfg)
	if err != nil {
		return nil, err
	}
	return opened, nil
}

// newClient fails on a profile that doesn't exist. Without a profile the SDK
// looks for credentials in the usual places.
func newClient(ctx context.Context, region, profile string) (*ec2.Client, error) {
	options := []func(*config.LoadOptions) error{config.WithRegion(region)}
	if profile != "" {
		options = append(options, config.WithSharedConfigProfile(profile))
	}
	cfg, err := config.LoadDefaultConfig(ctx, options...)
	if err != nil {
		return nil, err
	}
	return ec2.NewFromConfig(cfg), nil
}

// api is the part of EC2 that the provider uses.
type api interface {
	ec2.DescribeInstancesAPIClient
	ec2.DescribeVolumesAPIClient
	TerminateInstances(context.Context, *ec2.TerminateInstancesInput, ...func(*ec2.Options)) (*ec2.TerminateInstancesOutput, error)
	DetachVolume(context.Context, *ec2.DetachVolumeInput, ...func(*ec2.Options)) (*ec2.DetachVolumeOutput, error)
	DeleteVolume(context.Context, *ec2.DeleteVolumeInput, ...func(*ec2.Options)) (*ec2.DeleteVolumeOutput, error)
}

// action destroys one kind of resource and counts what is left of it.
type action interface {
	Name() string
	Execute(ctx context.Context) chaos.Result
	count(ctx context.Context) (int, error)
}

// stage is what the tags of one player select in a region.
type stage struct {
	actions []action
	total   int
}

func openStage(ctx context.Context, client api, env chaos.Env, cfg chaos.ProviderConfig) (*stage, error) {
	opened := &stage{}
	if cfg.HasAction(instanceTerminateName) {
		opened.actions = append(opened.actions, instanceTerminate{client, env})
	}
	if cfg.HasAction(ebsDestroyName) {
		opened.actions = append(opened.actions, ebsDestroy{client, env})
	}

	total, err := opened.Remaining(ctx)
	if err != nil {
		return nil, err
	}
	opened.total = total
	return opened, nil
}

func (s *stage) Actions() []string {
	var names []string
	for _, action := range s.actions {
		names = append(names, action.Name())
	}
	return names
}

func (s *stage) Execute(ctx context.Context, name string) chaos.Result {
	for _, action := range s.actions {
		if action.Name() == name {
			return action.Execute(ctx)
		}
	}
	return chaos.Failed("", "unknown action "+name)
}

func (s *stage) Total() int { return s.total }

func (s *stage) Remaining(ctx context.Context) (int, error) {
	remaining := 0
	for _, action := range s.actions {
		count, err := action.count(ctx)
		if err != nil {
			return 0, err
		}
		remaining += count
	}
	return remaining, nil
}

func (s *stage) Close() error { return nil }

// instanceTerminate terminates a random running instance of its player.
type instanceTerminate struct {
	client api
	env    chaos.Env
}

func (instanceTerminate) Name() string { return instanceTerminateName }

func (a instanceTerminate) Execute(ctx context.Context) chaos.Result {
	ids, err := a.instances(ctx)
	if err != nil {
		return chaos.Failed("", err.Error())
	}
	if len(ids) == 0 {
		return chaos.Failed("", "no running instances tagged "+a.env.Selector())
	}

	id := ids[rand.Intn(len(ids))]
	_, err = a.client.TerminateInstances(ctx, &ec2.TerminateInstancesInput{
		DryRun:      aws.Bool(a.env.DryRun),
		InstanceIds: []string{id},
	})
	if err := checkDryRun(a.env, err); err != nil {
		return chaos.Failed(id, "terminating instance: "+err.Error())
	}
	if a.env.DryRun {
		return chaos.Succeeded(id, "Would terminate EC2 instance")
	}
	return chaos.Succeeded(id, "Terminated EC2 instance")
}

func (a instanceTerminate) count(ctx context.Context) (int, error) {
	ids, err := a.instances(ctx)
	return len(ids), err
}

func (a instanceTerminate) instances(ctx context.Context) ([]string, error) {
	pages := ec2.NewDescribeInstancesPaginator(a.client, &ec2.DescribeInstancesInput{
		Filters: append(tagFilters(a.env), filter("instance-state-name", string(types.InstanceStateNameRunning))),
	})

	var ids []string
	for pages.HasMorePages() {
		page, err := pages.NextPage(ctx)
		if err != nil {
			return nil, fmt.Errorf("listing instances: %w", err)
		}
		for _, reservation := range page.Reservations {
			for _, instance := range reservation.Instances {
				ids = append(ids, aws.ToString(instance.InstanceId))
			}
		}
	}
	return ids, nil
}

// ebsDestroy deletes a random volume of its player. The volume needs the tags
// itself, a tagged instance is not enough.
type ebsDestroy struct {
	client api
	env    chaos.Env
}

func (ebsDestroy) Name() string { return ebsDestroyName }

func (a ebsDestroy) Execute(ctx context.Context) chaos.Result {
	volumes, err := a.volumes(ctx)
	if err != nil {
		return chaos.Failed("", err.Error())
	}
	if len(volumes) == 0 {
		return chaos.Failed("", "no EBS volumes tagged "+a.env.Selector())
	}

	volume := volumes[rand.Intn(len(volumes))]
	id := aws.ToString(volume.VolumeId)
	if err := a.detach(ctx, volume); err != nil {
		return chaos.Failed(id, err.Error())
	}
	_, err = a.client.DeleteVolume(ctx, &ec2.DeleteVolumeInput{
		DryRun:   aws.Bool(a.env.DryRun),
		VolumeId: volume.VolumeId,
	})
	if err := checkDryRun(a.env, err); err != nil {
		return chaos.Failed(id, "deleting volume: "+err.Error())
	}
	if a.env.DryRun {
		return chaos.Succeeded(id, "Would destroy EBS volume")
	}
	return chaos.Succeeded(id, "Destroyed EBS volume")
}

// detach takes the volume away from its instances by force and waits until
// AWS is done with it. Deleting it any earlier fails.
func (a ebsDestroy) detach(ctx context.Context, volume types.Volume) error {
	if len(volume.Attachments) == 0 {
		return nil
	}
	for _, attachment := range volume.Attachments {
		if attachment.State == types.VolumeAttachmentStateDetaching {
			continue // an earlier try ran out of time
		}
		_, err := a.client.DetachVolume(ctx, &ec2.DetachVolumeInput{
			DryRun:     aws.Bool(a.env.DryRun),
			Force:      aws.Bool(true),
			VolumeId:   volume.VolumeId,
			InstanceId: attachment.InstanceId,
			Device:     attachment.Device,
		})
		if err := checkDryRun(a.env, err); err != nil {
			return fmt.Errorf("detaching volume: %w", err)
		}
	}
	if a.env.DryRun {
		return nil
	}

	waiter := ec2.NewVolumeAvailableWaiter(a.client, func(o *ec2.VolumeAvailableWaiterOptions) {
		o.MinDelay, o.MaxDelay = time.Second, 5*time.Second
	})
	input := &ec2.DescribeVolumesInput{VolumeIds: []string{aws.ToString(volume.VolumeId)}}
	if err := waiter.Wait(ctx, input, maxDetachWait); err != nil {
		return fmt.Errorf("waiting for the detach: %w", err)
	}
	return nil
}

func (a ebsDestroy) count(ctx context.Context) (int, error) {
	volumes, err := a.volumes(ctx)
	return len(volumes), err
}

// volumes also finds detached ones. Those are left over when an earlier try
// ran out of time during the detach.
func (a ebsDestroy) volumes(ctx context.Context) ([]types.Volume, error) {
	pages := ec2.NewDescribeVolumesPaginator(a.client, &ec2.DescribeVolumesInput{
		Filters: append(tagFilters(a.env), filter("status", string(types.VolumeStateInUse), string(types.VolumeStateAvailable))),
	})

	var volumes []types.Volume
	for pages.HasMorePages() {
		page, err := pages.NextPage(ctx)
		if err != nil {
			return nil, fmt.Errorf("listing volumes: %w", err)
		}
		volumes = append(volumes, page.Volumes...)
	}
	return volumes, nil
}

// checkDryRun drops the error AWS returns for a dry run that would have worked.
func checkDryRun(env chaos.Env, err error) error {
	var apiErr smithy.APIError
	if env.DryRun && errors.As(err, &apiErr) && apiErr.ErrorCode() == "DryRunOperation" {
		return nil
	}
	return err
}

func tagFilters(env chaos.Env) []types.Filter {
	var filters []types.Filter
	for _, tag := range env.Tags() {
		filters = append(filters, filter("tag:"+tag.Key, tag.Value))
	}
	return filters
}

func filter(name string, values ...string) types.Filter {
	return types.Filter{Name: aws.String(name), Values: values}
}
