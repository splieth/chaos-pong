package providers

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/splieth/chaos-pong/chaos"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestExampleConfig_WorksInEveryMode(t *testing.T) {
	tests := map[chaos.Mode][]string{
		chaos.Simulation: {"mock"},
		chaos.DryRun:     {"aws", "gcp"},
		chaos.Live:       {"aws", "gcp"},
	}
	for mode, names := range tests {
		for _, name := range names {
			t.Run(string(mode)+" "+name, func(t *testing.T) {
				cfg := exampleConfig(t)
				cfg.Mode = mode
				cfg.AllowLive = mode == chaos.Live
				enableOnly(cfg, name)

				_, err := chaos.NewEngine(cfg, "left", "right")

				assert.NoError(t, err)
			})
		}
	}
}

func TestGCP_RunsThroughTheEngine(t *testing.T) {
	cfg := exampleConfig(t)
	cfg.Mode = chaos.DryRun
	enableOnly(cfg, "gcp")
	engine, err := chaos.NewEngine(cfg, "left", "right")
	require.NoError(t, err)

	result := engine.Trigger(context.Background(), chaos.Event{ID: "1", Player: "left"})

	assert.False(t, result.Success)
	assert.Equal(t, "gcp", result.Provider)
	assert.Equal(t, "instance-terminate", result.Action)
}

// exampleConfig is the config that comes with the game. It names every action
// of every provider. The local AWS setup stays out of it.
func exampleConfig(t *testing.T) *chaos.Config {
	t.Helper()
	for _, env := range os.Environ() {
		if name, _, _ := strings.Cut(env, "="); strings.HasPrefix(name, "AWS_") {
			t.Setenv(name, "")
		}
	}
	missing := filepath.Join(t.TempDir(), "missing")
	t.Setenv("AWS_CONFIG_FILE", missing)
	t.Setenv("AWS_SHARED_CREDENTIALS_FILE", missing)

	cfg, err := chaos.LoadConfig("../../chaos.yaml")
	require.NoError(t, err)
	return cfg
}

func enableOnly(cfg *chaos.Config, name string) {
	for provider, options := range cfg.Providers {
		options.Enabled = provider == name
		cfg.Providers[provider] = options
	}
}
