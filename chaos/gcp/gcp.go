// Package gcp is a chaos provider for Compute Engine instances.
package gcp

import (
	"context"
	"errors"
	"fmt"
	"math/rand"
	"slices"

	"github.com/splieth/chaos-pong/chaos"
	"golang.org/x/oauth2/google"
)

const (
	instanceTerminateName = "instance-terminate"
	deletePermission      = "compute.instances.delete"
	running               = "RUNNING"
)

func init() {
	chaos.RegisterProvider("gcp", provider{})
}

type provider struct{}

func (provider) Info() chaos.Info {
	return chaos.Info{
		Actions:  []string{instanceTerminateName},
		Options:  []string{"project", "zone"},
		Required: []string{"project", "zone"},
	}
}

func (provider) Check(chaos.ProviderConfig) error { return nil }

func (provider) Open(ctx context.Context, env chaos.Env, cfg chaos.ProviderConfig) (chaos.Stage, error) {
	client, err := newClient()
	if err != nil {
		return nil, err
	}
	opened := &stage{action: instanceTerminate{
		client:  client,
		project: cfg.Options["project"],
		zone:    cfg.Options["zone"],
		env:     env,
	}}
	if opened.total, err = opened.action.count(ctx); err != nil {
		_ = opened.Close()
		return nil, err
	}
	return opened, nil
}

// newClient connects with the Application Default Credentials.
var newClient = func() (*compute, error) {
	client, err := google.DefaultClient(context.Background(), computeScope)
	if err != nil {
		return nil, err
	}
	return &compute{http: client, endpoint: computeEndpoint}, nil
}

// stage is what the labels of one player select in a zone.
type stage struct {
	action instanceTerminate
	total  int
}

func (s *stage) Actions() []string { return []string{instanceTerminateName} }

func (s *stage) Execute(ctx context.Context, name string) chaos.Result {
	if name != instanceTerminateName {
		return chaos.Failed("", "unknown action "+name)
	}
	return s.action.Execute(ctx)
}

func (s *stage) Total() int { return s.total }

func (s *stage) Remaining(ctx context.Context) (int, error) { return s.action.count(ctx) }

func (s *stage) Close() error {
	s.action.client.http.CloseIdleConnections()
	return nil
}

// instanceTerminate deletes a random running instance of its player. GCP
// calls a stopped instance terminated, this one is gone for good.
type instanceTerminate struct {
	client  *compute
	project string
	zone    string
	env     chaos.Env
}

func (a instanceTerminate) Execute(ctx context.Context) chaos.Result {
	names, err := a.instances(ctx)
	if err != nil {
		return chaos.Failed("", err.Error())
	}
	if len(names) == 0 {
		return chaos.Failed("", "no running instances labeled "+a.env.Selector())
	}

	name := names[rand.Intn(len(names))]
	if a.env.DryRun {
		if err := a.mayDelete(ctx, name); err != nil {
			return chaos.Failed(name, err.Error())
		}
		return chaos.Succeeded(name, "Would delete GCP instance")
	}
	if err := a.client.delete(ctx, a.project, a.zone, name); err != nil {
		return chaos.Failed(name, "deleting instance: "+err.Error())
	}
	return chaos.Succeeded(name, "Deleted GCP instance")
}

// mayDelete is the dry run. GCP has none of its own, so it asks whether the
// credentials are allowed to delete the instance.
func (a instanceTerminate) mayDelete(ctx context.Context, name string) error {
	granted, err := a.client.granted(ctx, a.project, a.zone, name, deletePermission)
	if err != nil {
		return fmt.Errorf("checking permissions: %w", err)
	}
	if !slices.Contains(granted, deletePermission) {
		return errors.New("the permission " + deletePermission + " is missing")
	}
	return nil
}

func (a instanceTerminate) count(ctx context.Context) (int, error) {
	names, err := a.instances(ctx)
	return len(names), err
}

// instances lists the whole zone and picks the labeled ones itself.
func (a instanceTerminate) instances(ctx context.Context) ([]string, error) {
	all, err := a.client.list(ctx, a.project, a.zone)
	if err != nil {
		return nil, fmt.Errorf("listing instances: %w", err)
	}
	var names []string
	for _, instance := range all {
		if instance.Status == running && a.owns(instance.Labels) {
			names = append(names, instance.Name)
		}
	}
	return names, nil
}

func (a instanceTerminate) owns(labels map[string]string) bool {
	for _, tag := range a.env.Tags() {
		if labels[tag.Key] != tag.Value {
			return false
		}
	}
	return true
}
