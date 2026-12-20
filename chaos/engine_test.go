package chaos

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/splieth/chaos-pong/logging/logtest"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var ctx = context.Background()

type opener = func(context.Context, Env, ProviderConfig) (Stage, error)

// fakeProvider opens empty stages unless open says otherwise.
type fakeProvider struct {
	info  Info
	check func(ProviderConfig) error
	open  opener
}

func (f fakeProvider) Info() Info { return f.info }

func (f fakeProvider) Check(cfg ProviderConfig) error {
	if f.check == nil {
		return nil
	}
	return f.check(cfg)
}

func (f fakeProvider) Open(ctx context.Context, env Env, cfg ProviderConfig) (Stage, error) {
	if f.open == nil {
		return &fakeStage{}, nil
	}
	return f.open(ctx, env, cfg)
}

// simulated is a provider for simulation mode.
func simulated(open opener) Provider {
	return fakeProvider{info: Info{Simulated: true}, open: open}
}

// fakeStage keeps all its resources unless remaining says otherwise.
type fakeStage struct {
	actions   []string
	execute   func(ctx context.Context, action string) Result
	total     int
	remaining func(context.Context) (int, error)
	closed    int
	closeErr  error
}

func (f *fakeStage) Actions() []string { return f.actions }
func (f *fakeStage) Total() int        { return f.total }

func (f *fakeStage) Execute(ctx context.Context, action string) Result {
	return f.execute(ctx, action)
}

func (f *fakeStage) Remaining(ctx context.Context) (int, error) {
	if f.remaining == nil {
		return f.total, nil
	}
	return f.remaining(ctx)
}

func (f *fakeStage) Close() error {
	f.closed++
	return f.closeErr
}

// boom is a stage with one resource and one action.
func boom(execute func(context.Context) Result) *fakeStage {
	return &fakeStage{
		actions: []string{"boom"},
		execute: func(ctx context.Context, _ string) Result { return execute(ctx) },
		total:   1,
	}
}

// withProviders swaps the registry for the duration of a test.
func withProviders(t *testing.T, registry map[string]Provider) {
	t.Helper()
	old := providers
	providers = registry
	t.Cleanup(func() { providers = old })
}

// recorder is a provider whose action reports its player as the target.
func recorder(simulated bool, envs *[]Env) Provider {
	return fakeProvider{
		info: Info{Simulated: simulated, Actions: []string{"boom"}},
		open: func(_ context.Context, env Env, _ ProviderConfig) (Stage, error) {
			*envs = append(*envs, env)
			return boom(func(context.Context) Result { return Succeeded("stage of "+env.Player, "") }), nil
		},
	}
}

// engineWith returns an engine for mario and luigi in which every action
// calls execute.
func engineWith(t *testing.T, change func(*Config), execute func(context.Context) Result) *Engine {
	t.Helper()
	withProviders(t, map[string]Provider{"mock": simulated(func(context.Context, Env, ProviderConfig) (Stage, error) {
		return boom(execute), nil
	})})
	cfg := DefaultConfig()
	cfg.Providers = map[string]ProviderConfig{"mock": {Enabled: true}}
	if change != nil {
		change(cfg)
	}
	engine, err := NewEngine(ctx, cfg, "mario", "luigi")
	require.NoError(t, err)
	return engine
}

// --- NewEngine ---

func TestNewEngine_ModePicksProviders(t *testing.T) {
	tests := map[Mode]struct {
		mock, cloud []Env
	}{
		Simulation: {mock: []Env{{Player: "mario"}, {Player: "luigi"}}},
		DryRun:     {cloud: []Env{{Player: "mario", DryRun: true}, {Player: "luigi", DryRun: true}}},
		Live:       {cloud: []Env{{Player: "mario"}, {Player: "luigi"}}},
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
			cfg.Limit = 1
			cfg.Providers = map[string]ProviderConfig{
				"mock":  {Enabled: true, Actions: []string{"boom"}},
				"cloud": {Enabled: true, Actions: []string{"boom"}},
			}

			_, err := NewEngine(ctx, cfg, "mario", "luigi")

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

	_, err := NewEngine(ctx, cfg, "mario")

	assert.Error(t, err)
	assert.Empty(t, envs)
}

func TestNewEngine_SkipsDisabledProvider(t *testing.T) {
	var envs []Env
	withProviders(t, map[string]Provider{"mock": recorder(true, &envs)})
	cfg := DefaultConfig()
	cfg.Providers = map[string]ProviderConfig{"mock": {Enabled: false}}

	_, err := NewEngine(ctx, cfg, "mario")

	assert.NoError(t, err)
	assert.Empty(t, envs)
}

func TestNewEngine_ProviderError(t *testing.T) {
	broken := errors.New("no credentials")
	withProviders(t, map[string]Provider{"mock": simulated(func(context.Context, Env, ProviderConfig) (Stage, error) {
		return nil, broken
	})})
	for _, infrastructure := range []Infrastructure{Separate, Shared} {
		cfg := DefaultConfig()
		cfg.Infrastructure = infrastructure
		cfg.Providers = map[string]ProviderConfig{"mock": {Enabled: true}}

		_, err := NewEngine(ctx, cfg, "mario")

		assert.ErrorIs(t, err, broken)
		assert.ErrorContains(t, err, "mock")
	}
}

func TestNewEngine_CloudWithoutResources(t *testing.T) {
	tests := map[string]struct {
		total          int
		simulated      bool
		infrastructure Infrastructure
		want           string // empty means fine
	}{
		"own stage":    {0, false, Separate, "cloud has nothing to destroy for mario, it looks for resources tagged chaos-engine=true and chaos-engine-player=mario"},
		"shared stage": {0, false, Shared, "cloud has nothing to destroy for the shared stage, it looks for resources tagged chaos-engine=true"},
		"simulated":    {0, true, Separate, ""},
		"full":         {1, false, Separate, ""},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			stage := &fakeStage{total: tt.total}
			withProviders(t, map[string]Provider{"cloud": fakeProvider{
				info: Info{Simulated: tt.simulated},
				open: func(context.Context, Env, ProviderConfig) (Stage, error) { return stage, nil },
			}})
			cfg := DefaultConfig()
			cfg.Infrastructure = tt.infrastructure
			cfg.Providers = map[string]ProviderConfig{"cloud": {Enabled: true}}
			if !tt.simulated {
				cfg.Mode = DryRun
			}

			_, err := NewEngine(ctx, cfg, "mario")

			if tt.want == "" {
				assert.NoError(t, err)
				assert.Zero(t, stage.closed)
			} else {
				assert.EqualError(t, err, "chaos provider "+tt.want)
				assert.Equal(t, 1, stage.closed)
			}
		})
	}
}

func TestNewEngine_ClosesWhatItOpenedWhenItFails(t *testing.T) {
	broken := errors.New("no credentials")
	var opened []*fakeStage
	open := func(fail bool) opener {
		return func(context.Context, Env, ProviderConfig) (Stage, error) {
			if fail && len(opened) == 3 {
				return nil, broken
			}
			opened = append(opened, &fakeStage{})
			return opened[len(opened)-1], nil
		}
	}
	// Mario gets both stages, Luigi only the first one.
	withProviders(t, map[string]Provider{"a": simulated(open(false)), "b": simulated(open(true))})

	_, err := NewEngine(ctx, DefaultConfig(), "mario", "luigi")

	assert.ErrorIs(t, err, broken)
	require.Len(t, opened, 3)
	for _, stage := range opened {
		assert.Equal(t, 1, stage.closed)
	}
}

func TestNewEngine_ProvidersGetTheTimeout(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var left time.Duration
		withProviders(t, map[string]Provider{"mock": simulated(func(ctx context.Context, _ Env, _ ProviderConfig) (Stage, error) {
			deadline, _ := ctx.Deadline()
			left = time.Until(deadline)
			return &fakeStage{}, ctx.Err()
		})})
		cfg := DefaultConfig()
		cfg.Timeout = 3 * time.Second

		_, err := NewEngine(t.Context(), cfg, "mario")
		require.NoError(t, err)
		assert.Equal(t, 3*time.Second, left)

		cancelled, cancel := context.WithCancel(t.Context())
		cancel()
		_, err = NewEngine(cancelled, cfg, "mario")
		assert.ErrorIs(t, err, context.Canceled)
	})
}

func TestNewEngine_PlayerNames(t *testing.T) {
	for want, players := range map[string][]string{
		"at least one player": {},
		"must not be empty":   {"mario", ""},
		"is taken":            {"mario", "mario"},
	} {
		_, err := NewEngine(ctx, DefaultConfig(), players...)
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
			engine, err := NewEngine(ctx, cfg, players...)
			require.NoError(t, err)

			for _, player := range players {
				want := "stage of " + player
				if infrastructure == Shared {
					want = "stage of "
				}
				result := engine.Trigger(ctx, Event{ID: player, Player: player})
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

		result := engine.Trigger(ctx, Event{ID: "1", Player: "mario"})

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

		result := engine.Trigger(ctx, Event{ID: "1", Player: "mario"})

		assert.Equal(t, 3*time.Second, result.Duration)
	})
}

func TestTrigger_Rejects(t *testing.T) {
	calls := 0
	engine := engineWith(t, nil, func(context.Context) Result { calls++; return Result{} })
	cancelled, cancel := context.WithCancel(ctx)
	cancel()

	tests := map[string]struct {
		ctx   context.Context
		event Event
	}{
		`unknown player "bowser"`: {ctx, Event{ID: "1", Player: "bowser"}},
		"event without an ID":     {ctx, Event{Player: "mario"}},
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
	engine.Trigger(ctx, Event{ID: "1", Player: "mario"})
	assert.Equal(t, 1, calls)
}

func TestTrigger_WithoutActions(t *testing.T) {
	engine, err := NewEngine(ctx, DefaultConfig(), "mario")
	require.NoError(t, err)

	result := engine.Trigger(ctx, Event{ID: "1", Player: "mario"})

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
				results := map[string]Result{"first": tt.first, "second": Succeeded("vol-1", "")}
				withProviders(t, map[string]Provider{"mock": simulated(func(context.Context, Env, ProviderConfig) (Stage, error) {
					return &fakeStage{actions: []string{"first", "second"}, execute: func(_ context.Context, action string) Result {
						order = append(order, action)
						return results[action]
					}}, nil
				})})
				engine, err := NewEngine(ctx, DefaultConfig(), "mario")
				require.NoError(t, err)

				result := engine.Trigger(ctx, Event{ID: "1", Player: "mario"})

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

	result := engine.Trigger(ctx, Event{ID: "1", Player: "mario"})

	assert.Equal(t, context.DeadlineExceeded.Error(), result.Message)
}

func TestTrigger_Limit(t *testing.T) {
	outcomes := []Result{
		Succeeded("i-1", ""),
		Failed("", "nothing there"), // doesn't count, nothing was touched
		Failed("i-2", "timeout"),    // counts, it may be gone anyway
		Succeeded("i-3", ""),
	}
	calls := 0
	engine := engineWith(t, func(c *Config) { c.Limit = 2 }, func(context.Context) Result {
		calls++
		return outcomes[calls-1]
	})
	trigger := func(id, player string) Result {
		return engine.Trigger(ctx, Event{ID: id, Player: player})
	}

	assert.Equal(t, "i-1", trigger("1", "mario").Target)
	assert.Equal(t, "nothing there", trigger("2", "luigi").Message)
	assert.Equal(t, "i-2", trigger("3", "luigi").Target)

	over := trigger("4", "mario")
	assert.False(t, over.Success)
	assert.Empty(t, over.Target)
	assert.Equal(t, "the match has reached its limit of 2 resources", over.Message)
	assert.Equal(t, over, trigger("4", "mario"))
	assert.Equal(t, "i-1", trigger("1", "mario").Target, "old results are still there")
	assert.Equal(t, 3, calls)
	status, err := engine.Status(ctx)
	require.NoError(t, err)
	assert.Equal(t, 2, status.Limit)
	assert.Equal(t, 2, status.Used)
	assert.True(t, status.LimitReached())
}

func TestStatus_LimitReached(t *testing.T) {
	tests := map[string]struct {
		limit, used int
		want        bool
	}{
		"no limit":  {0, 5, false},
		"some left": {3, 2, false},
		"used up":   {3, 3, true},
		"used more": {3, 4, true},
		"none used": {1, 0, false},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, tt.want, Status{Limit: tt.limit, Used: tt.used}.LimitReached())
		})
	}
}

func TestTrigger_NoLimitByDefault(t *testing.T) {
	engine := engineWith(t, nil, func(context.Context) Result { return Succeeded("i-1", "") })

	for i := range 100 {
		assert.True(t, engine.Trigger(ctx, Event{ID: fmt.Sprint(i), Player: "mario"}).Success)
	}
}

func TestTrigger_SameEventRunsOnce(t *testing.T) {
	for _, success := range []bool{true, false} {
		calls := 0
		engine := engineWith(t, nil, func(context.Context) Result {
			calls++
			return Result{Target: fmt.Sprint("i-", calls), Success: success}
		})

		first := engine.Trigger(ctx, Event{ID: "1", Player: "mario"})
		again := engine.Trigger(ctx, Event{ID: "1", Player: "mario"})
		other := engine.Trigger(ctx, Event{ID: "2", Player: "mario"})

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
			result := engine.Trigger(ctx, Event{ID: "1", Player: "mario"})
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
	go engine.Trigger(ctx, event)
	<-started
	defer close(release)

	ctx, cancel := context.WithTimeout(ctx, time.Millisecond)
	defer cancel()

	assert.Equal(t, context.DeadlineExceeded.Error(), engine.Trigger(ctx, event).Message)
}

// --- Status ---

func TestStatus(t *testing.T) {
	counts := map[string]Resources{
		"mario": {Total: 5, Remaining: 1},
		"luigi": {Total: 5, Remaining: 4},
		"":      {Total: 9, Remaining: 7}, // shared
	}
	// Two providers have resources, the third one has none.
	counting := simulated(func(_ context.Context, env Env, _ ProviderConfig) (Stage, error) {
		count := counts[env.Player]
		return &fakeStage{total: count.Total, remaining: func(context.Context) (int, error) { return count.Remaining, nil }}, nil
	})
	empty := simulated(nil)

	tests := map[Infrastructure]map[string]Resources{
		Separate: {"mario": {Total: 10, Remaining: 2}, "luigi": {Total: 10, Remaining: 8}},
		Shared:   {"mario": {Total: 18, Remaining: 14}, "luigi": {Total: 18, Remaining: 14}},
	}
	for infrastructure, want := range tests {
		t.Run(string(infrastructure), func(t *testing.T) {
			withProviders(t, map[string]Provider{"a": counting, "b": counting, "c": empty})
			cfg := DefaultConfig()
			cfg.Infrastructure = infrastructure
			cfg.Providers = map[string]ProviderConfig{"a": {Enabled: true}, "b": {Enabled: true}, "c": {Enabled: true}}
			engine, err := NewEngine(ctx, cfg, "mario", "luigi")
			require.NoError(t, err)

			status, err := engine.Status(ctx)

			require.NoError(t, err)
			assert.Equal(t, Status{Mode: Simulation, Infrastructure: infrastructure, Players: want}, status)
		})
	}
}

func TestStatus_CountsTheSharedStageOnce(t *testing.T) {
	calls := 0
	withProviders(t, map[string]Provider{"mock": simulated(func(context.Context, Env, ProviderConfig) (Stage, error) {
		return &fakeStage{total: 1, remaining: func(context.Context) (int, error) {
			calls++
			return 1, nil
		}}, nil
	})})
	cfg := DefaultConfig()
	cfg.Infrastructure = Shared
	engine, err := NewEngine(ctx, cfg, "mario", "luigi")
	require.NoError(t, err)

	_, err = engine.Status(ctx)

	require.NoError(t, err)
	assert.Equal(t, 1, calls, "cloud APIs are slow")
}

func TestStatus_NeverMoreThanAtTheStart(t *testing.T) {
	withProviders(t, map[string]Provider{"mock": simulated(func(context.Context, Env, ProviderConfig) (Stage, error) {
		return &fakeStage{total: 5, remaining: func(context.Context) (int, error) { return 7, nil }}, nil
	})})
	engine, err := NewEngine(ctx, DefaultConfig(), "mario")
	require.NoError(t, err)

	status, err := engine.Status(ctx)

	require.NoError(t, err)
	assert.Equal(t, Resources{Total: 5, Remaining: 5}, status.Players["mario"])
}

func TestStatus_ProviderError(t *testing.T) {
	broken := errors.New("denied")
	withProviders(t, map[string]Provider{"mock": simulated(func(context.Context, Env, ProviderConfig) (Stage, error) {
		return &fakeStage{total: 1, remaining: func(context.Context) (int, error) { return 0, broken }}, nil
	})})
	cfg := DefaultConfig()
	cfg.Providers = map[string]ProviderConfig{"mock": {Enabled: true}}
	engine, err := NewEngine(ctx, cfg, "mario")
	require.NoError(t, err)

	_, err = engine.Status(ctx)

	assert.ErrorIs(t, err, broken)
	assert.ErrorContains(t, err, "mario")
}

// --- Close ---

func TestClose_ClosesEveryStageOnce(t *testing.T) {
	for infrastructure, want := range map[Infrastructure]int{Separate: 4, Shared: 2} {
		t.Run(string(infrastructure), func(t *testing.T) {
			var opened []*fakeStage
			open := func(context.Context, Env, ProviderConfig) (Stage, error) {
				opened = append(opened, &fakeStage{})
				return opened[len(opened)-1], nil
			}
			withProviders(t, map[string]Provider{"a": simulated(open), "b": simulated(open)})
			cfg := DefaultConfig()
			cfg.Infrastructure = infrastructure
			engine, err := NewEngine(ctx, cfg, "mario", "luigi")
			require.NoError(t, err)

			assert.NoError(t, engine.Close())
			assert.NoError(t, engine.Close())

			require.Len(t, opened, want)
			for _, stage := range opened {
				assert.Equal(t, 1, stage.closed)
			}
		})
	}
}

func TestClose_ReportsEveryError(t *testing.T) {
	stuck, gone := errors.New("stuck"), errors.New("gone")
	failures := map[string]error{"mario": stuck, "luigi": gone}
	withProviders(t, map[string]Provider{"mock": simulated(func(_ context.Context, env Env, _ ProviderConfig) (Stage, error) {
		return &fakeStage{closeErr: failures[env.Player]}, nil
	})})
	engine, err := NewEngine(ctx, DefaultConfig(), "mario", "luigi")
	require.NoError(t, err)

	err = engine.Close()

	assert.ErrorIs(t, err, stuck)
	assert.ErrorIs(t, err, gone)
}

func TestEnv_Tags(t *testing.T) {
	own := Env{Player: "mario"}
	assert.Equal(t, []Tag{{"chaos-engine", "true"}, {"chaos-engine-player", "mario"}}, own.Tags())
	assert.Equal(t, "chaos-engine=true and chaos-engine-player=mario", own.Selector())

	shared := Env{}
	assert.Equal(t, []Tag{{"chaos-engine", "true"}}, shared.Tags())
	assert.Equal(t, "chaos-engine=true", shared.Selector())
}

func TestResources_Health(t *testing.T) {
	health, known := Resources{Total: 4, Remaining: 1}.Health()
	assert.True(t, known)
	assert.Equal(t, 0.25, health)

	_, known = Resources{}.Health()
	assert.False(t, known)
}

// --- Logging ---

// logTo makes the engine log to logger.
func logTo(logger *slog.Logger) func(*Config) {
	return func(cfg *Config) { cfg.Logger = logger }
}

func TestTrigger_LogsEveryEventOnce(t *testing.T) {
	logger, log := logtest.New()
	engine := engineWith(t, logTo(logger), func(context.Context) Result { return Succeeded("i-1", "Gone") })

	engine.Trigger(ctx, Event{ID: "1", Player: "mario"})
	engine.Trigger(ctx, Event{ID: "1", Player: "mario"})
	engine.Trigger(ctx, Event{ID: "2", Player: "peach"})

	lines := log.Find("chaos")
	require.Len(t, lines, 2, "a repeated event gets no second line")
	destroyed := lines[0].Attrs()
	delete(destroyed, "duration") // may be too short to show up
	assert.Equal(t, map[string]any{
		"mode": "simulation", "event": "1", "player": "mario",
		"provider": "mock", "action": "boom", "target": "i-1", "success": true, "message": "Gone",
	}, destroyed)
	assert.Equal(t, "INFO", lines[0]["level"])
	assert.Equal(t, map[string]any{
		"mode": "simulation", "event": "2", "player": "peach",
		"success": false, "message": `unknown player "peach"`,
	}, lines[1].Attrs())
	assert.Equal(t, "WARN", lines[1]["level"], "failures are warnings")
}

func TestTrigger_LogsActionsThatFoundNothing(t *testing.T) {
	logger, log := logtest.New()
	engine := engineWith(t, logTo(logger), func(context.Context) Result { return Failed("", "nothing left") })

	engine.Trigger(ctx, Event{ID: "1", Player: "mario"})

	tries := log.Find("nothing to hit, trying another action")
	require.Len(t, tries, 1)
	assert.Equal(t, "DEBUG", tries[0]["level"])
	assert.Equal(t, "boom", tries[0]["action"])
	assert.Equal(t, "nothing left", tries[0]["message"])
	assert.Len(t, log.Find("chaos"), 1)
}

func TestNewEngine_LogsTheStages(t *testing.T) {
	tests := map[Infrastructure][]map[string]any{
		Separate: {
			{"mode": "simulation", "provider": "mock", "resources": float64(1), "player": "mario"},
			{"mode": "simulation", "provider": "mock", "resources": float64(1), "player": "luigi"},
		},
		Shared: {{"mode": "simulation", "provider": "mock", "resources": float64(1)}},
	}
	for infrastructure, want := range tests {
		t.Run(string(infrastructure), func(t *testing.T) {
			logger, log := logtest.New()

			engineWith(t, func(cfg *Config) {
				cfg.Infrastructure = infrastructure
				cfg.Logger = logger
			}, nil)

			var got []map[string]any
			for _, line := range log.Find("stage opened") {
				assert.Equal(t, "DEBUG", line["level"])
				got = append(got, line.Attrs())
			}
			assert.Equal(t, want, got)
		})
	}
}

func TestNewEngine_LogsToTheDefaultLogger(t *testing.T) {
	logger, log := logtest.New()
	old := slog.Default()
	slog.SetDefault(logger)
	t.Cleanup(func() { slog.SetDefault(old) })
	engine := engineWith(t, nil, func(context.Context) Result { return Succeeded("i-1", "Gone") })

	engine.Trigger(ctx, Event{ID: "1", Player: "mario"})

	assert.Len(t, log.Find("chaos"), 1)
}

func TestResult_LogValue(t *testing.T) {
	logger, log := logtest.New()

	logger.Info("everything", "", Result{
		Provider: "aws", Action: "boom", Target: "i-1", Success: true, Message: "Gone",
		Duration: time.Second, Timestamp: time.Now(),
	})
	logger.Info("nothing", "", Result{})
	logger.Info("with a key", "result", Failed("", "nope"))

	lines := log.Lines()
	assert.Equal(t, map[string]any{
		"provider": "aws", "action": "boom", "target": "i-1", "success": true, "message": "Gone",
		"duration": float64(time.Second),
	}, lines[0].Attrs())
	assert.Equal(t, map[string]any{"success": false}, lines[1].Attrs())
	assert.Equal(t, map[string]any{"result": map[string]any{"success": false, "message": "nope"}}, lines[2].Attrs())
}
