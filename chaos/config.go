package chaos

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"slices"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// DefaultConfigPath is read when no other path is given.
const DefaultConfigPath = "chaos.yaml"

const defaultTimeout = 10 * time.Second

// Mode decides how real the chaos is.
type Mode string

const (
	Simulation Mode = "simulation" // simulated providers only
	DryRun     Mode = "dry-run"    // real providers, nothing gets destroyed
	Live       Mode = "live"       // real providers, real damage
)

// Infrastructure decides whether players have their own resources.
type Infrastructure string

const (
	Separate Infrastructure = "separate"
	Shared   Infrastructure = "shared"
)

type Config struct {
	Mode           Mode                      `yaml:"mode"`
	Infrastructure Infrastructure            `yaml:"infrastructure"`
	Timeout        time.Duration             `yaml:"timeout"` // per action
	Providers      map[string]ProviderConfig `yaml:"providers"`

	// AllowLive has to be set in addition to Mode. It can't come from the
	// file, so a config alone never destroys anything.
	AllowLive bool `yaml:"-"`
}

type ProviderConfig struct {
	Enabled bool              `yaml:"enabled"`
	Actions []string          `yaml:"actions"`
	Options map[string]string `yaml:",inline"`
}

// HasAction reports whether the named action is configured. An empty list
// means all of them.
func (c ProviderConfig) HasAction(name string) bool {
	return len(c.Actions) == 0 || slices.Contains(c.Actions, name)
}

// DefaultConfig is safe to play with.
func DefaultConfig() *Config {
	return &Config{
		Mode:           Simulation,
		Infrastructure: Separate,
		Timeout:        defaultTimeout,
	}
}

// LoadConfig reads the config at path on top of the defaults. An empty path
// means DefaultConfigPath, which may be missing.
func LoadConfig(path string) (*Config, error) {
	cfg := DefaultConfig()

	optional := path == ""
	if optional {
		path = DefaultConfigPath
	}
	data, err := os.ReadFile(path)
	if optional && errors.Is(err, fs.ErrNotExist) {
		return cfg, nil
	}
	if err != nil {
		return nil, fmt.Errorf("reading chaos config: %w", err)
	}

	decoder := yaml.NewDecoder(bytes.NewReader(data))
	decoder.KnownFields(true)
	if err := decoder.Decode(cfg); err != nil && !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("parsing %s: %w", path, err)
	}
	return cfg, nil
}

// Validate reports everything that is wrong with the config at once.
// Disabled providers are checked too.
func (c *Config) Validate() error {
	var errs []error
	fail := func(format string, args ...any) {
		errs = append(errs, fmt.Errorf(format, args...))
	}

	switch c.Mode {
	case Simulation, DryRun:
	case Live:
		if !c.AllowLive {
			fail("mode live destroys real resources, start with -live to allow it")
		}
	default:
		fail("unknown mode %q, use simulation, dry-run or live", c.Mode)
	}
	if c.Infrastructure != Separate && c.Infrastructure != Shared {
		fail("unknown infrastructure %q, use separate or shared", c.Infrastructure)
	}
	if c.Timeout <= 0 {
		fail("timeout must be positive, got %s", c.Timeout)
	}

	for _, name := range slices.Sorted(maps.Keys(c.Providers)) {
		provider, ok := providers[name]
		if !ok {
			fail("unknown provider %q, available: %s", name, strings.Join(slices.Sorted(maps.Keys(providers)), ", "))
			continue
		}
		for _, action := range c.Providers[name].Actions {
			if !slices.Contains(provider.Actions, action) {
				fail("unknown action %q for provider %s, available: %s", action, name, strings.Join(provider.Actions, ", "))
			}
		}
	}

	active := c.activeProviders()
	if len(active) == 0 && (c.Mode == DryRun || c.Mode == Live) {
		fail("mode %s needs an enabled cloud provider", c.Mode)
	}
	for _, name := range active {
		if c.Mode == Live && len(c.Providers[name].Actions) == 0 {
			fail("provider %s has to list its actions in live mode", name)
		}
	}

	return errors.Join(errs...)
}

// activeProviders returns the sorted names of all providers that take part in
// the configured mode.
func (c *Config) activeProviders() []string {
	var active []string
	for _, name := range slices.Sorted(maps.Keys(providers)) {
		provider := providers[name]
		cfg, mentioned := c.Providers[name]
		enabled := cfg.Enabled || (provider.Simulated && !mentioned)
		if enabled && provider.Simulated == (c.Mode == Simulation) {
			active = append(active, name)
		}
	}
	return active
}
