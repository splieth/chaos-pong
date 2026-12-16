package chaos

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type fakeAction struct {
	name    string
	execute func(context.Context) Result
}

func (f fakeAction) Name() string                       { return f.name }
func (f fakeAction) Execute(ctx context.Context) Result { return f.execute(ctx) }

// withProviders swaps the registry for the duration of a test.
func withProviders(t *testing.T, registry map[string]Provider) {
	t.Helper()
	old := providers
	providers = registry
	t.Cleanup(func() { providers = old })
}

// recorder is a provider whose action reports the scope as its target.
func recorder(simulated bool, envs *[]Env) Provider {
	return Provider{
		Simulated: simulated,
		Actions:   []string{"boom"},
		New: func(env Env, _ ProviderConfig) ([]Action, error) {
			*envs = append(*envs, env)
			return []Action{fakeAction{"boom", func(context.Context) Result {
				return Succeeded(env.Scope, "")
			}}}, nil
		},
	}
}

func engineWith(execute func(context.Context) Result) *Engine {
	return &Engine{timeout: time.Minute, actions: []providerAction{
		{provider: "fake", action: fakeAction{"boom", execute}},
	}}
}

func TestNewEngines_ModePicksProviders(t *testing.T) {
	tests := map[Mode]struct {
		mock, cloud []Env
	}{
		Simulation: {mock: []Env{{Scope: "left"}, {Scope: "right"}}},
		DryRun:     {cloud: []Env{{Scope: "left", DryRun: true}, {Scope: "right", DryRun: true}}},
		Live:       {cloud: []Env{{Scope: "left"}, {Scope: "right"}}},
	}
	for mode, want := range tests {
		t.Run(string(mode), func(t *testing.T) {
			var mock, cloud []Env
			withProviders(t, map[string]Provider{
				"mock":  recorder(true, &mock),
				"cloud": recorder(false, &cloud),
			})
			cfg := DefaultConfig()
			cfg.Mode = mode
			cfg.AllowLive = mode == Live
			cfg.Providers = map[string]ProviderConfig{
				"mock":  {Enabled: true, Actions: []string{"boom"}},
				"cloud": {Enabled: true, Actions: []string{"boom"}},
			}

			_, err := NewEngines(cfg)

			require.NoError(t, err)
			assert.Equal(t, want.mock, mock)
			assert.Equal(t, want.cloud, cloud)
		})
	}
}

func TestNewEngines_Infrastructure(t *testing.T) {
	tests := map[Infrastructure]struct{ left, right string }{
		Separate: {"left", "right"},
		Shared:   {"shared", "shared"},
	}
	for infrastructure, want := range tests {
		t.Run(string(infrastructure), func(t *testing.T) {
			var envs []Env
			withProviders(t, map[string]Provider{"mock": recorder(true, &envs)})
			cfg := DefaultConfig()
			cfg.Infrastructure = infrastructure
			cfg.Providers = map[string]ProviderConfig{"mock": {Enabled: true}}

			engines, err := NewEngines(cfg)

			require.NoError(t, err)
			assert.Equal(t, want.left, engines.Left.Random(context.Background()).Target)
			assert.Equal(t, want.right, engines.Right.Random(context.Background()).Target)
			assert.Equal(t, infrastructure == Shared, engines.Left == engines.Right)
		})
	}
}

func TestNewEngines_SkipsDisabledProvider(t *testing.T) {
	var envs []Env
	withProviders(t, map[string]Provider{"mock": recorder(true, &envs)})
	cfg := DefaultConfig()
	cfg.Providers = map[string]ProviderConfig{"mock": {Enabled: false}}

	_, err := NewEngines(cfg)

	assert.NoError(t, err)
	assert.Empty(t, envs)
}

func TestNewEngines_InvalidConfigBuildsNothing(t *testing.T) {
	var envs []Env
	withProviders(t, map[string]Provider{"cloud": recorder(false, &envs)})
	cfg := DefaultConfig()
	cfg.Mode = Live // without AllowLive
	cfg.Providers = map[string]ProviderConfig{"cloud": {Enabled: true, Actions: []string{"boom"}}}

	_, err := NewEngines(cfg)

	assert.Error(t, err)
	assert.Empty(t, envs)
}

func TestNewEngines_ProviderError(t *testing.T) {
	broken := errors.New("no credentials")
	withProviders(t, map[string]Provider{"mock": {
		Simulated: true,
		New:       func(Env, ProviderConfig) ([]Action, error) { return nil, broken },
	}})
	for _, infrastructure := range []Infrastructure{Separate, Shared} {
		cfg := DefaultConfig()
		cfg.Infrastructure = infrastructure
		cfg.Providers = map[string]ProviderConfig{"mock": {Enabled: true}}

		_, err := NewEngines(cfg)

		assert.ErrorIs(t, err, broken)
		assert.ErrorContains(t, err, "mock")
	}
}

func TestEngine_Random_CompletesResult(t *testing.T) {
	for _, outcome := range []Result{Succeeded("i-1", "gone"), Failed("i-1", "still there")} {
		engine := engineWith(func(context.Context) Result { return outcome })
		before := time.Now()

		result := engine.Random(context.Background())

		assert.Equal(t, "fake", result.Provider)
		assert.Equal(t, "boom", result.Action)
		assert.Equal(t, outcome.Target, result.Target)
		assert.Equal(t, outcome.Success, result.Success)
		assert.Equal(t, outcome.Message, result.Message)
		assert.False(t, result.Timestamp.Before(before))
		assert.GreaterOrEqual(t, result.Duration, time.Duration(0))
	}
}

func TestEngine_Random_WithoutActions(t *testing.T) {
	result := (&Engine{}).Random(context.Background())

	assert.False(t, result.Success)
	assert.Equal(t, "no chaos actions available", result.Message)
	assert.False(t, result.Timestamp.IsZero())
}

func TestEngine_Random_CancelledContextSkipsAction(t *testing.T) {
	calls := 0
	engine := engineWith(func(context.Context) Result { calls++; return Result{} })
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	result := engine.Random(ctx)

	assert.Zero(t, calls)
	assert.False(t, result.Success)
	assert.Equal(t, "boom", result.Action)
	assert.Equal(t, context.Canceled.Error(), result.Message)
}

func TestEngine_Random_TimesOut(t *testing.T) {
	engine := engineWith(func(ctx context.Context) Result {
		<-ctx.Done()
		return Failed("", ctx.Err().Error())
	})
	engine.timeout = time.Millisecond

	result := engine.Random(context.Background())

	assert.Equal(t, context.DeadlineExceeded.Error(), result.Message)
}
