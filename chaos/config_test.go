package chaos

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func writeConfig(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "chaos.yaml")
	require.NoError(t, os.WriteFile(path, []byte(content), 0o644))
	return path
}

func TestLoadConfig(t *testing.T) {
	path := writeConfig(t, `
mode: dry-run
infrastructure: shared
timeout: 3s
providers:
  aws:
    enabled: true
    region: "eu-central-1"
    actions:
      - ec2-instance-terminate
  gcp:
    enabled: false
`)

	cfg, err := LoadConfig(path)

	require.NoError(t, err)
	assert.Equal(t, &Config{
		Mode:           DryRun,
		Infrastructure: Shared,
		Timeout:        3 * time.Second,
		Providers: map[string]ProviderConfig{
			"aws": {
				Enabled: true,
				Actions: []string{"ec2-instance-terminate"},
				Options: map[string]string{"region": "eu-central-1"},
			},
			"gcp": {},
		},
	}, cfg)
}

func TestLoadConfig_FillsInDefaults(t *testing.T) {
	for name, content := range map[string]string{
		"empty file":   "",
		"only comment": "# nothing here\n",
		"no settings":  "providers: {}\n",
	} {
		t.Run(name, func(t *testing.T) {
			cfg, err := LoadConfig(writeConfig(t, content))
			require.NoError(t, err)
			assert.Equal(t, Simulation, cfg.Mode)
			assert.Equal(t, Separate, cfg.Infrastructure)
			assert.Equal(t, defaultTimeout, cfg.Timeout)
		})
	}
}

func TestLoadConfig_DefaultPath(t *testing.T) {
	t.Chdir(t.TempDir())

	cfg, err := LoadConfig("")
	require.NoError(t, err)
	assert.Equal(t, DefaultConfig(), cfg)

	require.NoError(t, os.WriteFile(DefaultConfigPath, []byte("timeout: 1s"), 0o644))
	cfg, err = LoadConfig("")
	require.NoError(t, err)
	assert.Equal(t, time.Second, cfg.Timeout)
}

func TestLoadConfig_Errors(t *testing.T) {
	_, err := LoadConfig(filepath.Join(t.TempDir(), "missing.yaml"))
	assert.ErrorIs(t, err, os.ErrNotExist)

	for name, content := range map[string]string{
		"typo in key":          "mod: live",
		"timeout without unit": "timeout: 10",
		"live flag in file":    "allowlive: true",
		"broken yaml":          "mode: [",
	} {
		t.Run(name, func(t *testing.T) {
			_, err := LoadConfig(writeConfig(t, content))
			assert.Error(t, err)
		})
	}
}

func TestDefaultConfig_IsValid(t *testing.T) {
	assert.NoError(t, DefaultConfig().Validate())
}

func TestExampleConfig_IsSafe(t *testing.T) {
	cfg, err := LoadConfig("../chaos.yaml")
	require.NoError(t, err)
	assert.Equal(t, Simulation, cfg.Mode)
	for name, provider := range cfg.Providers {
		assert.Equal(t, name == "mock", provider.Enabled, name)
	}
}

func TestProviderConfig_HasAction(t *testing.T) {
	assert.True(t, ProviderConfig{}.HasAction("anything"))

	cfg := ProviderConfig{Actions: []string{"a"}}
	assert.True(t, cfg.HasAction("a"))
	assert.False(t, cfg.HasAction("b"))
}

func TestValidate(t *testing.T) {
	withProviders(t, map[string]Provider{
		"cloud": {Actions: []string{"boom", "bang"}},
		"mock":  {Simulated: true, Actions: []string{"puff"}},
	})
	enabled := func(actions ...string) map[string]ProviderConfig {
		return map[string]ProviderConfig{"cloud": {Enabled: true, Actions: actions}}
	}

	tests := map[string]struct {
		change func(*Config)
		want   string // empty means valid
	}{
		"simulation ignores cloud providers": {func(c *Config) { c.Providers = enabled() }, ""},
		"dry-run":                            {func(c *Config) { c.Mode = DryRun; c.Providers = enabled() }, ""},
		"live":                               {func(c *Config) { c.Mode, c.AllowLive, c.Providers = Live, true, enabled("boom") }, ""},

		"live without flag":        {func(c *Config) { c.Mode, c.Providers = Live, enabled("boom") }, "start with -live"},
		"live without actions":     {func(c *Config) { c.Mode, c.AllowLive, c.Providers = Live, true, enabled() }, "cloud has to list its actions"},
		"dry-run without provider": {func(c *Config) { c.Mode = DryRun }, "dry-run needs an enabled cloud provider"},
		"live with mock only": {func(c *Config) {
			c.Mode, c.AllowLive = Live, true
			c.Providers = map[string]ProviderConfig{"mock": {Enabled: true, Actions: []string{"puff"}}}
		}, "live needs an enabled cloud provider"},

		"unknown mode":           {func(c *Config) { c.Mode = "yolo" }, `unknown mode "yolo"`},
		"unknown infrastructure": {func(c *Config) { c.Infrastructure = "both" }, `unknown infrastructure "both"`},
		"zero timeout":           {func(c *Config) { c.Timeout = 0 }, "timeout must be positive"},
		"unknown provider": {func(c *Config) {
			c.Providers = map[string]ProviderConfig{"azure": {}}
		}, `unknown provider "azure", available: cloud, mock`},
		"unknown action": {func(c *Config) { c.Providers = enabled("fizz") }, `unknown action "fizz" for provider cloud, available: boom, bang`},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			cfg := DefaultConfig()
			tt.change(cfg)
			err := cfg.Validate()
			if tt.want == "" {
				assert.NoError(t, err)
			} else {
				assert.ErrorContains(t, err, tt.want)
			}
		})
	}
}

func TestActiveProviders(t *testing.T) {
	withProviders(t, map[string]Provider{"cloud": {}, "mock": {Simulated: true}})
	on, off := ProviderConfig{Enabled: true}, ProviderConfig{}
	tests := map[string]struct {
		mode      Mode
		providers map[string]ProviderConfig
		want      []string
	}{
		"mock is the default":        {Simulation, nil, []string{"mock"}},
		"mock enabled":               {Simulation, map[string]ProviderConfig{"mock": on}, []string{"mock"}},
		"mock disabled":              {Simulation, map[string]ProviderConfig{"mock": off}, nil},
		"cloud is never the default": {DryRun, nil, nil},
		"cloud enabled":              {DryRun, map[string]ProviderConfig{"cloud": on}, []string{"cloud"}},
		"cloud in simulation":        {Simulation, map[string]ProviderConfig{"cloud": on}, []string{"mock"}},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			cfg := &Config{Mode: tt.mode, Providers: tt.providers}
			assert.Equal(t, tt.want, cfg.activeProviders())
		})
	}
}

func TestValidate_ReportsAllProblems(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Mode, cfg.Timeout = "yolo", -1

	err := cfg.Validate()

	assert.ErrorContains(t, err, "unknown mode")
	assert.ErrorContains(t, err, "timeout must be positive")
}
