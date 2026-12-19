package chaos

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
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
	Mode           Mode           `yaml:"mode"`
	Infrastructure Infrastructure `yaml:"infrastructure"`
	Timeout        time.Duration  `yaml:"timeout"` // per action
	// Limit is the number of resources a match may destroy. 0 means all of
	// them.
	Limit     int                       `yaml:"limit"`
	Providers map[string]ProviderConfig `yaml:"providers"`

	// AllowLive has to be set in addition to Mode. It can't come from the
	// file, so a config alone never destroys anything.
	AllowLive bool `yaml:"-"`
	// Logger gets a line for every event. Nil means slog.Default().
	Logger *slog.Logger `yaml:"-"`
}

// LogValue lists the providers that take part in the mode. It leaves out the
// values of their options, they may be secrets.
func (c Config) LogValue() slog.Value {
	var providers []slog.Attr
	for _, name := range c.activeProviders() {
		providers = append(providers, slog.Any(name, c.Providers[name]))
	}
	return slog.GroupValue(
		slog.String("mode", string(c.Mode)),
		slog.String("infrastructure", string(c.Infrastructure)),
		slog.Duration("timeout", c.Timeout),
		slog.Int("limit", c.Limit),
		slog.Attr{Key: "providers", Value: slog.GroupValue(providers...)},
	)
}

func (c *Config) logger() *slog.Logger {
	if c.Logger == nil {
		return slog.Default()
	}
	return c.Logger
}

type ProviderConfig struct {
	Enabled bool              `yaml:"enabled"`
	Actions []string          `yaml:"actions"`
	Options map[string]string `yaml:",inline"`
}

// LogValue names the options that are set without their values.
func (c ProviderConfig) LogValue() slog.Value {
	return slog.GroupValue(
		slog.Any("actions", c.Actions),
		slog.Any("options", slices.Sorted(maps.Keys(c.Options))),
	)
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

// Validate reports everything that is wrong with the config at once, without
// touching the network. Disabled providers are checked too, but they may
// leave out required options.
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
	switch {
	case c.Limit < 0:
		fail("limit must not be negative, got %d", c.Limit)
	case c.Limit == 0 && c.Mode == Live:
		fail("mode live needs a limit, the number of resources a match may destroy")
	}

	for _, name := range slices.Sorted(maps.Keys(c.Providers)) {
		provider, ok := providers[name]
		if !ok {
			fail("unknown provider %q, available: %s", name, strings.Join(slices.Sorted(maps.Keys(providers)), ", "))
			continue
		}
		cfg, info := c.Providers[name], provider.Info()
		for _, action := range cfg.Actions {
			if !slices.Contains(info.Actions, action) {
				fail("unknown action %q for provider %s, available: %s", action, name, strings.Join(info.Actions, ", "))
			}
		}
		for _, option := range slices.Sorted(maps.Keys(cfg.Options)) {
			if !slices.Contains(info.Options, option) {
				fail("unknown option %q for provider %s, available: %s", option, name, strings.Join(info.Options, ", "))
			}
		}
		for _, option := range info.Required {
			if cfg.Enabled && cfg.Options[option] == "" {
				fail("provider %s needs the option %q", name, option)
			}
		}
		if err := provider.Check(cfg); err != nil {
			fail("provider %s: %w", name, err)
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
		simulated := providers[name].Info().Simulated
		cfg, mentioned := c.Providers[name]
		enabled := cfg.Enabled || (simulated && !mentioned)
		if enabled && simulated == (c.Mode == Simulation) {
			active = append(active, name)
		}
	}
	return active
}
