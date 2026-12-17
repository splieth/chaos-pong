package gcp

import (
	"context"
	"testing"

	"github.com/splieth/chaos-pong/chaos"
	"github.com/stretchr/testify/assert"
)

func TestInstanceTerminate_NotImplemented(t *testing.T) {
	result := instanceTerminate{}.Execute(context.Background())
	assert.False(t, result.Success)
	assert.Equal(t, "GCP chaos not yet implemented", result.Message)
}

func TestNewStage_AllByDefault(t *testing.T) {
	stage, err := newStage(chaos.Env{Scope: "mario"}, chaos.ProviderConfig{
		Options: map[string]string{"project": "test-project", "zone": "us-central1-a"},
	})
	assert.NoError(t, err)
	assert.Equal(t, []chaos.Action{instanceTerminate{project: "test-project", zone: "us-central1-a"}}, stage.Actions)
}

func TestNewStage_Filtered(t *testing.T) {
	stage, err := newStage(chaos.Env{Scope: "mario"}, chaos.ProviderConfig{Actions: []string{"nonexistent-action"}})
	assert.NoError(t, err)
	assert.Empty(t, stage.Actions)
}
