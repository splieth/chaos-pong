package providers

import (
	"context"
	"testing"

	"github.com/splieth/chaos-pong/chaos"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// exampleConfig is the config that comes with the game. It names every
// option and action of every provider.
func exampleConfig(t *testing.T) *chaos.Config {
	t.Helper()
	cfg, err := chaos.LoadConfig("../../chaos.yaml")
	require.NoError(t, err)
	return cfg
}

func TestExampleConfig_IsValidInEveryMode(t *testing.T) {
	for _, mode := range []chaos.Mode{chaos.Simulation, chaos.DryRun, chaos.Live} {
		t.Run(string(mode), func(t *testing.T) {
			cfg := exampleConfig(t)
			cfg.Mode = mode
			for name, provider := range cfg.Providers {
				provider.Enabled = true
				cfg.Providers[name] = provider
			}
			if mode == chaos.Live {
				cfg.AllowLive = true
				cfg.Limit = 3
			}

			assert.NoError(t, cfg.Validate())
		})
	}
}

func TestExampleConfig_Plays(t *testing.T) {
	engine, err := chaos.NewEngine(context.Background(), exampleConfig(t), "left", "right")
	require.NoError(t, err)

	result := engine.Trigger(context.Background(), chaos.Event{ID: "1", Player: "left"})

	assert.True(t, result.Success)
	assert.Equal(t, "mock", result.Provider)
}
