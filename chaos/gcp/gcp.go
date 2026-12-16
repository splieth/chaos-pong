package gcp

import (
	"context"

	"github.com/splieth/chaos-pong/chaos"
)

const instanceTerminateName = "instance-terminate"

func init() {
	chaos.RegisterProvider("gcp", chaos.Provider{
		Actions: []string{instanceTerminateName},
		New:     newActions,
	})
}

func newActions(_ chaos.Env, cfg chaos.ProviderConfig) ([]chaos.Action, error) {
	var actions []chaos.Action
	if cfg.HasAction(instanceTerminateName) {
		actions = append(actions, instanceTerminate{
			project: cfg.Options["project"],
			zone:    cfg.Options["zone"],
		})
	}
	return actions, nil
}

// instanceTerminate is a placeholder and always fails.
type instanceTerminate struct {
	project string
	zone    string
}

func (instanceTerminate) Name() string { return instanceTerminateName }

func (instanceTerminate) Execute(context.Context) chaos.Result {
	// TODO: implement with cloud.google.com/go/compute SDK
	return chaos.Failed("", "GCP chaos not yet implemented")
}
