package chaos

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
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
		New: func(env Env, _ ProviderConfig) (Stage, error) {
			*envs = append(*envs, env)
			return Stage{Actions: []Action{fakeAction{"boom", func(context.Context) Result {
				return Succeeded(env.Scope, "")
			}}}}, nil
		},
	}
}

// engineWith returns an engine for mario and luigi in which every action
// calls execute.
func engineWith(t *testing.T, change func(*Config), execute func(context.Context) Result) *Engine {
	t.Helper()
	withProviders(t, map[string]Provider{"mock": {
		Simulated: true,
		New: func(Env, ProviderConfig) (Stage, error) {
			return Stage{Actions: []Action{fakeAction{"boom", execute}}}, nil
		},
	}})
	cfg := DefaultConfig()
	cfg.Providers = map[string]ProviderConfig{"mock": {Enabled: true}}
	if change != nil {
		change(cfg)
	}
	engine, err := NewEngine(cfg, "mario", "luigi")
	require.NoError(t, err)
	return engine
}

// --- NewEngine ---

func TestNewEngine_ModePicksProviders(t *testing.T) {
	tests := map[Mode]struct {
		mock, cloud []Env
	}{
		Simulation: {mock: []Env{{Scope: "mario"}, {Scope: "luigi"}}},
		DryRun:     {cloud: []Env{{Scope: "mario", DryRun: true}, {Scope: "luigi", DryRun: true}}},
		Live:       {cloud: []Env{{Scope: "mario"}, {Scope: "luigi"}}},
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

			_, err := NewEngine(cfg, "mario", "luigi")

			require.NoError(t, err)
			assert.Equal(t, want.mock, mock)
			assert.Equal(t, want.cloud, cloud)
		})
	}
}

func TestNewEngine_InvalidConfigBuildsNothing(t *testing.T) {
	var envs []Env
	withProviders(t, map[string]Provider{"cloud": recorder(false, &envs)})
	cfg := DefaultConfig()
	cfg.Mode = Live // without AllowLive
	cfg.Providers = map[string]ProviderConfig{"cloud": {Enabled: true, Actions: []string{"boom"}}}

	_, err := NewEngine(cfg, "mario")

	assert.Error(t, err)
	assert.Empty(t, envs)
}

func TestNewEngine_SkipsDisabledProvider(t *testing.T) {
	var envs []Env
	withProviders(t, map[string]Provider{"mock": recorder(true, &envs)})
	cfg := DefaultConfig()
	cfg.Providers = map[string]ProviderConfig{"mock": {Enabled: false}}

	_, err := NewEngine(cfg, "mario")

	assert.NoError(t, err)
	assert.Empty(t, envs)
}

func TestNewEngine_ProviderError(t *testing.T) {
	broken := errors.New("no credentials")
	withProviders(t, map[string]Provider{"mock": {
		Simulated: true,
		New:       func(Env, ProviderConfig) (Stage, error) { return Stage{}, broken },
	}})
	for _, infrastructure := range []Infrastructure{Separate, Shared} {
		cfg := DefaultConfig()
		cfg.Infrastructure = infrastructure
		cfg.Providers = map[string]ProviderConfig{"mock": {Enabled: true}}

		_, err := NewEngine(cfg, "mario")

		assert.ErrorIs(t, err, broken)
		assert.ErrorContains(t, err, "mock")
	}
}

func TestNewEngine_PlayerNames(t *testing.T) {
	for want, players := range map[string][]string{
		"at least one player": {},
		"must not be empty":   {"mario", ""},
		"is reserved":         {"mario", "shared"},
		"is taken":            {"mario", "mario"},
	} {
		_, err := NewEngine(DefaultConfig(), players...)
		assert.ErrorContains(t, err, want)
	}
}

// --- Trigger ---

func TestTrigger_HitsTheRightInfrastructure(t *testing.T) {
	players := []string{"mario", "luigi", "peach"}
	for _, infrastructure := range []Infrastructure{Separate, Shared} {
		t.Run(string(infrastructure), func(t *testing.T) {
			var envs []Env
			withProviders(t, map[string]Provider{"mock": recorder(true, &envs)})
			cfg := DefaultConfig()
			cfg.Infrastructure = infrastructure
			cfg.Providers = map[string]ProviderConfig{"mock": {Enabled: true}}
			engine, err := NewEngine(cfg, players...)
			require.NoError(t, err)

			for _, player := range players {
				want := player
				if infrastructure == Shared {
					want = "shared"
				}
				result := engine.Trigger(context.Background(), Event{ID: player, Player: player})
				assert.Equal(t, want, result.Target)
			}
			if infrastructure == Shared {
				assert.Len(t, envs, 1)
			}
		})
	}
}

func TestTrigger_CompletesResult(t *testing.T) {
	for _, outcome := range []Result{Succeeded("i-1", "gone"), Failed("i-1", "still there")} {
		engine := engineWith(t, nil, func(context.Context) Result { return outcome })
		before := time.Now()

		result := engine.Trigger(context.Background(), Event{ID: "1", Player: "mario"})

		assert.Equal(t, "mock", result.Provider)
		assert.Equal(t, "boom", result.Action)
		assert.Equal(t, outcome.Target, result.Target)
		assert.Equal(t, outcome.Success, result.Success)
		assert.Equal(t, outcome.Message, result.Message)
		assert.False(t, result.Timestamp.Before(before))
	}
}

func TestTrigger_MeasuresTheDuration(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		engine := engineWith(t, nil, func(context.Context) Result {
			time.Sleep(3 * time.Second)
			return Succeeded("i-1", "gone")
		})

		result := engine.Trigger(context.Background(), Event{ID: "1", Player: "mario"})

		assert.Equal(t, 3*time.Second, result.Duration)
	})
}

func TestTrigger_Rejects(t *testing.T) {
	calls := 0
	engine := engineWith(t, nil, func(context.Context) Result { calls++; return Result{} })
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()

	tests := map[string]struct {
		ctx   context.Context
		event Event
	}{
		`unknown player "bowser"`: {context.Background(), Event{ID: "1", Player: "bowser"}},
		"event without an ID":     {context.Background(), Event{Player: "mario"}},
		context.Canceled.Error():  {cancelled, Event{ID: "1", Player: "mario"}},
	}
	for want, tt := range tests {
		result := engine.Trigger(tt.ctx, tt.event)
		assert.False(t, result.Success)
		assert.Equal(t, want, result.Message)
		assert.False(t, result.Timestamp.IsZero())
	}
	assert.Zero(t, calls)

	// None of these used up the ID.
	engine.Trigger(context.Background(), Event{ID: "1", Player: "mario"})
	assert.Equal(t, 1, calls)
}

func TestTrigger_WithoutActions(t *testing.T) {
	engine, err := NewEngine(DefaultConfig(), "mario")
	require.NoError(t, err)

	result := engine.Trigger(context.Background(), Event{ID: "1", Player: "mario"})

	assert.False(t, result.Success)
	assert.Equal(t, "no chaos actions available", result.Message)
}

func TestTrigger_TriesAnotherActionIfNothingWasHit(t *testing.T) {
	tests := map[string]struct {
		first     Result
		wantCalls int
	}{
		"nothing there":    {Failed("", "nothing left"), 1},
		"hit but survived": {Failed("i-1", "denied"), 0},
		"destroyed":        {Succeeded("i-1", ""), 0},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			// The order is random, so only look at runs that start with "first".
			for range 50 {
				var order []string
				action := func(name string, result Result) Action {
					return fakeAction{name, func(context.Context) Result {
						order = append(order, name)
						return result
					}}
				}
				withProviders(t, map[string]Provider{"mock": {Simulated: true, New: func(Env, ProviderConfig) (Stage, error) {
					return Stage{Actions: []Action{action("first", tt.first), action("second", Succeeded("vol-1", ""))}}, nil
				}}})
				engine, err := NewEngine(DefaultConfig(), "mario")
				require.NoError(t, err)

				result := engine.Trigger(context.Background(), Event{ID: "1", Player: "mario"})

				if order[0] == "second" {
					assert.Len(t, order, 1)
					continue
				}
				assert.Len(t, order, 1+tt.wantCalls)
				assert.Equal(t, order[len(order)-1], result.Action)
			}
		})
	}
}

func TestTrigger_TimesOut(t *testing.T) {
	engine := engineWith(t, func(c *Config) { c.Timeout = time.Millisecond }, func(ctx context.Context) Result {
		<-ctx.Done()
		return Failed("", ctx.Err().Error())
	})

	result := engine.Trigger(context.Background(), Event{ID: "1", Player: "mario"})

	assert.Equal(t, context.DeadlineExceeded.Error(), result.Message)
}

func TestTrigger_SameEventRunsOnce(t *testing.T) {
	for _, success := range []bool{true, false} {
		calls := 0
		engine := engineWith(t, nil, func(context.Context) Result {
			calls++
			return Result{Target: fmt.Sprint("i-", calls), Success: success}
		})

		first := engine.Trigger(context.Background(), Event{ID: "1", Player: "mario"})
		again := engine.Trigger(context.Background(), Event{ID: "1", Player: "mario"})
		other := engine.Trigger(context.Background(), Event{ID: "2", Player: "mario"})

		assert.Equal(t, first, again)
		assert.Equal(t, "i-2", other.Target)
		assert.Equal(t, 2, calls)
	}
}

func TestTrigger_SameEventAtTheSameTimeRunsOnce(t *testing.T) {
	var calls atomic.Int32
	engine := engineWith(t, nil, func(context.Context) Result {
		time.Sleep(10 * time.Millisecond)
		return Succeeded(fmt.Sprint("i-", calls.Add(1)), "")
	})

	var wg sync.WaitGroup
	for range 20 {
		wg.Go(func() {
			result := engine.Trigger(context.Background(), Event{ID: "1", Player: "mario"})
			assert.Equal(t, "i-1", result.Target)
		})
	}
	wg.Wait()

	assert.EqualValues(t, 1, calls.Load())
}

func TestTrigger_RepeatedEventStopsWaitingWhenCancelled(t *testing.T) {
	started, release := make(chan struct{}), make(chan struct{})
	engine := engineWith(t, nil, func(context.Context) Result {
		close(started)
		<-release
		return Result{}
	})
	event := Event{ID: "1", Player: "mario"}
	go engine.Trigger(context.Background(), event)
	<-started
	defer close(release)

	ctx, cancel := context.WithTimeout(context.Background(), time.Millisecond)
	defer cancel()

	assert.Equal(t, context.DeadlineExceeded.Error(), engine.Trigger(ctx, event).Message)
}

// --- Status ---

func TestStatus(t *testing.T) {
	counts := map[string]Resources{
		"mario":  {Total: 5, Remaining: 1},
		"luigi":  {Total: 5, Remaining: 4},
		"shared": {Total: 9, Remaining: 7},
	}
	// Two providers count, the third one can't tell.
	counting := Provider{Simulated: true, New: func(env Env, _ ProviderConfig) (Stage, error) {
		return Stage{Resources: func(context.Context) (Resources, error) { return counts[env.Scope], nil }}, nil
	}}
	silent := Provider{Simulated: true, New: func(Env, ProviderConfig) (Stage, error) { return Stage{}, nil }}

	tests := map[Infrastructure]map[string]Resources{
		Separate: {"mario": {Total: 10, Remaining: 2}, "luigi": {Total: 10, Remaining: 8}},
		Shared:   {"mario": {Total: 18, Remaining: 14}, "luigi": {Total: 18, Remaining: 14}},
	}
	for infrastructure, want := range tests {
		t.Run(string(infrastructure), func(t *testing.T) {
			withProviders(t, map[string]Provider{"a": counting, "b": counting, "c": silent})
			cfg := DefaultConfig()
			cfg.Infrastructure = infrastructure
			cfg.Providers = map[string]ProviderConfig{"a": {Enabled: true}, "b": {Enabled: true}, "c": {Enabled: true}}
			engine, err := NewEngine(cfg, "mario", "luigi")
			require.NoError(t, err)

			status, err := engine.Status(context.Background())

			require.NoError(t, err)
			assert.Equal(t, Status{Mode: Simulation, Infrastructure: infrastructure, Players: want}, status)
		})
	}
}

func TestStatus_CountsTheSharedStageOnce(t *testing.T) {
	calls := 0
	withProviders(t, map[string]Provider{"mock": {Simulated: true, New: func(Env, ProviderConfig) (Stage, error) {
		return Stage{Resources: func(context.Context) (Resources, error) {
			calls++
			return Resources{Total: 1, Remaining: 1}, nil
		}}, nil
	}}})
	cfg := DefaultConfig()
	cfg.Infrastructure = Shared
	engine, err := NewEngine(cfg, "mario", "luigi")
	require.NoError(t, err)

	_, err = engine.Status(context.Background())

	require.NoError(t, err)
	assert.Equal(t, 1, calls, "cloud APIs are slow")
}

func TestStatus_ProviderError(t *testing.T) {
	broken := errors.New("denied")
	withProviders(t, map[string]Provider{"mock": {Simulated: true, New: func(Env, ProviderConfig) (Stage, error) {
		return Stage{Resources: func(context.Context) (Resources, error) { return Resources{}, broken }}, nil
	}}})
	cfg := DefaultConfig()
	cfg.Providers = map[string]ProviderConfig{"mock": {Enabled: true}}
	engine, err := NewEngine(cfg, "mario")
	require.NoError(t, err)

	_, err = engine.Status(context.Background())

	assert.ErrorIs(t, err, broken)
	assert.ErrorContains(t, err, "mario")
}

func TestResources_Health(t *testing.T) {
	health, known := Resources{Total: 4, Remaining: 1}.Health()
	assert.True(t, known)
	assert.Equal(t, 0.25, health)

	_, known = Resources{}.Health()
	assert.False(t, known)
}
