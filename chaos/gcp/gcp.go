package gcp

import (
	"context"

	"github.com/splieth/chaos-pong/chaos"
)

const instanceTerminateName = "instance-terminate"

func init() {
	chaos.RegisterProvider("gcp", chaos.Provider{
		Actions: []string{instanceTerminateName},
		New:     newStage,
	})
}

func newStage(_ chaos.Env, cfg chaos.ProviderConfig) (chaos.Stage, error) {
	var stage chaos.Stage
	if cfg.HasAction(instanceTerminateName) {
		stage.Actions = append(stage.Actions, instanceTerminate{
			project: cfg.Options["project"],
			zone:    cfg.Options["zone"],
		})
	}
	return stage, nil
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
