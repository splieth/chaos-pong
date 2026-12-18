package mock

import (
	"context"
	"fmt"
	"sync"
	"testing"

	"github.com/splieth/chaos-pong/chaos"
	"github.com/splieth/chaos-pong/chaos/chaostest"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var ctx = context.Background()

func remaining(t *testing.T, stage chaos.Stage) int {
	t.Helper()
	remaining, err := stage.Remaining(ctx)
	require.NoError(t, err)
	return remaining
}

func newEngine(t *testing.T, infrastructure chaos.Infrastructure) *chaos.Engine {
	t.Helper()
	cfg := chaos.DefaultConfig()
	cfg.Infrastructure = infrastructure
	engine, err := chaos.NewEngine(ctx, cfg, "mario", "luigi")
	require.NoError(t, err)
	return engine
}

func TestProvider_KeepsToTheRules(t *testing.T) {
	chaostest.TestInfo(t, provider{})
	chaostest.TestStage(t, func(t *testing.T) chaos.Stage {
		stage, err := provider{}.Open(ctx, chaos.Env{}, chaos.ProviderConfig{})
		require.NoError(t, err)
		return stage
	})
}

func TestNewStage_Resources(t *testing.T) {
	tests := map[string]struct {
		cfg     chaos.ProviderConfig
		total   int
		actions int
	}{
		"defaults":     {chaos.ProviderConfig{}, 10, 3},
		"configured":   {chaos.ProviderConfig{Options: map[string]string{"instances": "20", "databases": "0"}}, 23, 3},
		"maximum":      {chaos.ProviderConfig{Options: map[string]string{"instances": "1000"}}, 1005, 3},
		"some actions": {chaos.ProviderConfig{Actions: []string{"volume-destroy"}}, 3, 1},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			require.NoError(t, provider{}.Check(tt.cfg))
			stage, err := provider{}.Open(ctx, chaos.Env{}, tt.cfg)
			require.NoError(t, err)
			assert.Len(t, stage.Actions(), tt.actions)
			assert.Equal(t, tt.total, stage.Total())
			assert.Equal(t, tt.total, remaining(t, stage))
		})
	}
}

func TestConfig_InvalidOptions(t *testing.T) {
	for want, options := range map[string]map[string]string{
		`unknown option "instance" for provider mock`: {"instance": "5"},
		`instances must be a number from 0`:           {"instances": "many"},
		`volumes must be a number from 0`:             {"volumes": "-1"},
		`databases must be a number from 0 to 10`:     {"databases": "1001"},
	} {
		cfg := chaos.DefaultConfig()
		cfg.Providers = map[string]chaos.ProviderConfig{"mock": {Options: options}}
		assert.ErrorContains(t, cfg.Validate(), want)
	}
}

func TestExecute_DestroysEachResourceOnce(t *testing.T) {
	for _, kind := range kinds {
		t.Run(kind.action, func(t *testing.T) {
			stage, err := provider{}.Open(ctx, chaos.Env{}, chaos.ProviderConfig{Actions: []string{kind.action}})
			require.NoError(t, err)
			assert.Equal(t, []string{kind.action}, stage.Actions())

			seen := map[string]bool{}
			for left := kind.fallback - 1; left >= 0; left-- {
				result := stage.Execute(ctx, kind.action)
				assert.True(t, result.Success)
				assert.Equal(t, kind.done, result.Message)
				assert.Regexp(t, "^"+kind.idPrefix+"0[0-9a-f]{16}$", result.Target)
				assert.False(t, seen[result.Target])
				seen[result.Target] = true
				assert.Equal(t, left, remaining(t, stage))
			}

			assert.Equal(t, chaos.Failed("", "no "+kind.option+" left"), stage.Execute(ctx, kind.action))
		})
	}
}

// --- Together with the engine ---

func TestEngine_PlaysWithoutAnyConfig(t *testing.T) {
	engine := newEngine(t, chaos.Separate)

	for i := range 10 {
		result := engine.Trigger(ctx, chaos.Event{ID: fmt.Sprint(i), Player: "mario"})
		assert.True(t, result.Success, "every event hits something until all is gone")
		assert.Equal(t, "mock", result.Provider)
	}
	assert.False(t, engine.Trigger(ctx, chaos.Event{ID: "one too many", Player: "mario"}).Success)

	status, err := engine.Status(ctx)
	require.NoError(t, err)
	assert.Equal(t, map[string]chaos.Resources{
		"mario": {Total: 10, Remaining: 0},
		"luigi": {Total: 10, Remaining: 10},
	}, status.Players)
}

func TestEngine_NewMatchStartsFresh(t *testing.T) {
	newEngine(t, chaos.Separate).Trigger(ctx, chaos.Event{ID: "1", Player: "mario"})

	status, err := newEngine(t, chaos.Separate).Status(ctx)

	require.NoError(t, err)
	assert.Equal(t, chaos.Resources{Total: 10, Remaining: 10}, status.Players["mario"])
}

func TestEngine_SharedStageAtTheSameTime(t *testing.T) {
	engine := newEngine(t, chaos.Shared)

	var mu sync.Mutex
	targets := map[string]int{}
	var wg sync.WaitGroup
	for i := range 20 {
		player := []string{"mario", "luigi"}[i%2]
		wg.Go(func() {
			result := engine.Trigger(ctx, chaos.Event{ID: fmt.Sprint(i), Player: player})
			if result.Success {
				mu.Lock()
				defer mu.Unlock()
				targets[result.Target]++
			}
		})
	}
	wg.Wait()

	assert.Len(t, targets, 10, "20 events, but only 10 resources")
	for target, hits := range targets {
		assert.Equal(t, 1, hits, target)
	}
	status, err := engine.Status(ctx)
	require.NoError(t, err)
	assert.Zero(t, status.Players["mario"].Remaining)
	assert.Equal(t, status.Players["mario"], status.Players["luigi"])
}
