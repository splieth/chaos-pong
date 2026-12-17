package aws

import (
	"context"
	"errors"
	"math/rand"

	"github.com/aws/aws-sdk-go/aws"
	"github.com/aws/aws-sdk-go/aws/awserr"
	"github.com/aws/aws-sdk-go/aws/session"
	"github.com/aws/aws-sdk-go/service/ec2"
	"github.com/aws/aws-sdk-go/service/ec2/ec2iface"
	"github.com/splieth/chaos-pong/chaos"
)

const (
	instanceTerminateName = "ec2-instance-terminate"
	ebsDestroyName        = "ebs-destroy"

	// scopeTag marks resources as fair game. Its value is the scope.
	scopeTag = "chaos-engine"
)

func init() {
	chaos.RegisterProvider("aws", chaos.Provider{
		Actions: []string{instanceTerminateName, ebsDestroyName},
		New:     newStage,
	})
}

func newStage(env chaos.Env, cfg chaos.ProviderConfig) (chaos.Stage, error) {
	region := cfg.Options["region"]
	if region == "" {
		return chaos.Stage{}, errors.New("region is missing")
	}
	client, err := newClient(region, cfg.Options["profile"])
	if err != nil {
		return chaos.Stage{}, err
	}

	var stage chaos.Stage
	if cfg.HasAction(instanceTerminateName) {
		stage.Actions = append(stage.Actions, instanceTerminate{client: client, env: env})
	}
	if cfg.HasAction(ebsDestroyName) {
		stage.Actions = append(stage.Actions, ebsDestroy{client: client, env: env})
	}
	return stage, nil
}

func newClient(region, profile string) (ec2iface.EC2API, error) {
	sess, err := session.NewSessionWithOptions(session.Options{
		SharedConfigState: session.SharedConfigEnable,
		Profile:           profile,
		Config:            aws.Config{Region: aws.String(region)},
	})
	if err != nil {
		return nil, err
	}
	return ec2.New(sess), nil
}

// instanceTerminate terminates a random running instance in its scope.
type instanceTerminate struct {
	client ec2iface.EC2API
	env    chaos.Env
}

func (instanceTerminate) Name() string { return instanceTerminateName }

func (a instanceTerminate) Execute(ctx context.Context) chaos.Result {
	ids, err := runningInstances(ctx, a.client, a.env.Scope)
	if err != nil {
		return chaos.Failed("", "listing instances: "+err.Error())
	}
	if len(ids) == 0 {
		return chaos.Failed("", "no running instances tagged "+scopeTag+"="+a.env.Scope)
	}

	id := ids[rand.Intn(len(ids))]
	_, err = a.client.TerminateInstancesWithContext(ctx, &ec2.TerminateInstancesInput{
		DryRun:      aws.Bool(a.env.DryRun),
		InstanceIds: []*string{aws.String(id)},
	})
	if err := checkDryRun(a.env, err); err != nil {
		return chaos.Failed(id, "terminating instance: "+err.Error())
	}
	if a.env.DryRun {
		return chaos.Succeeded(id, "Would terminate EC2 instance")
	}
	return chaos.Succeeded(id, "Terminated EC2 instance")
}

// ebsDestroy deletes a random attached volume in its scope. The volume needs
// the tag itself, a tagged instance is not enough.
type ebsDestroy struct {
	client ec2iface.EC2API
	env    chaos.Env
}

func (ebsDestroy) Name() string { return ebsDestroyName }

func (a ebsDestroy) Execute(ctx context.Context) chaos.Result {
	ids, err := attachedVolumes(ctx, a.client, a.env.Scope)
	if err != nil {
		return chaos.Failed("", "listing volumes: "+err.Error())
	}
	if len(ids) == 0 {
		return chaos.Failed("", "no attached EBS volumes tagged "+scopeTag+"="+a.env.Scope)
	}

	id := ids[rand.Intn(len(ids))]
	_, err = a.client.DetachVolumeWithContext(ctx, &ec2.DetachVolumeInput{
		DryRun:   aws.Bool(a.env.DryRun),
		Force:    aws.Bool(true),
		VolumeId: aws.String(id),
	})
	if err := checkDryRun(a.env, err); err != nil {
		return chaos.Failed(id, "detaching volume: "+err.Error())
	}
	_, err = a.client.DeleteVolumeWithContext(ctx, &ec2.DeleteVolumeInput{
		DryRun:   aws.Bool(a.env.DryRun),
		VolumeId: aws.String(id),
	})
	if err := checkDryRun(a.env, err); err != nil {
		return chaos.Failed(id, "deleting volume: "+err.Error())
	}
	if a.env.DryRun {
		return chaos.Succeeded(id, "Would destroy EBS volume")
	}
	return chaos.Succeeded(id, "Destroyed EBS volume")
}

// checkDryRun drops the error AWS returns for a dry run that would have worked.
func checkDryRun(env chaos.Env, err error) error {
	var awsErr awserr.Error
	if env.DryRun && errors.As(err, &awsErr) && awsErr.Code() == "DryRunOperation" {
		return nil
	}
	return err
}

func runningInstances(ctx context.Context, client ec2iface.EC2API, scope string) ([]string, error) {
	input := &ec2.DescribeInstancesInput{Filters: []*ec2.Filter{
		filter("tag:"+scopeTag, scope),
		filter("instance-state-name", ec2.InstanceStateNameRunning),
	}}

	var ids []string
	err := client.DescribeInstancesPagesWithContext(ctx, input, func(page *ec2.DescribeInstancesOutput, _ bool) bool {
		for _, reservation := range page.Reservations {
			for _, instance := range reservation.Instances {
				ids = append(ids, aws.StringValue(instance.InstanceId))
			}
		}
		return true
	})
	return ids, err
}

func attachedVolumes(ctx context.Context, client ec2iface.EC2API, scope string) ([]string, error) {
	input := &ec2.DescribeVolumesInput{Filters: []*ec2.Filter{
		filter("tag:"+scopeTag, scope),
		filter("attachment.status", ec2.VolumeAttachmentStateAttached),
	}}

	var ids []string
	err := client.DescribeVolumesPagesWithContext(ctx, input, func(page *ec2.DescribeVolumesOutput, _ bool) bool {
		for _, volume := range page.Volumes {
			ids = append(ids, aws.StringValue(volume.VolumeId))
		}
		return true
	})
	return ids, err
}

func filter(name, value string) *ec2.Filter {
	return &ec2.Filter{Name: aws.String(name), Values: []*string{aws.String(value)}}
}
