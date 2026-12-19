// Package chaostest holds the tests that every chaos provider has to pass.
// Cloud providers run them against a fake of their API.
package chaostest

import (
	"context"
	"slices"
	"sync"
	"testing"

	"github.com/splieth/chaos-pong/chaos"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var ctx = context.Background()

// TestInfo checks what a provider says about itself.
func TestInfo(t *testing.T, provider chaos.Provider) {
	info := provider.Info()

	assert.NotEmpty(t, info.Actions)
	assert.Len(t, unique(info.Actions), len(info.Actions), "action names have to be unique")
	assert.Len(t, unique(info.Options), len(info.Options), "option names have to be unique")
	assert.Subset(t, info.Options, info.Required, "required options are options too")
	assert.Equal(t, info, provider.Info())
	assert.NoError(t, provider.Check(chaos.ProviderConfig{}), "missing options are the engine's business")
}

// TestStage plays on a stage until nothing is left. open has to return a
// fresh one with something to destroy on every call.
func TestStage(t *testing.T, open func(t *testing.T) chaos.Stage) {
	t.Run("starts complete", func(t *testing.T) {
		stage := open(t)

		assert.NotEmpty(t, stage.Actions())
		assert.Len(t, unique(stage.Actions()), len(stage.Actions()))
		assert.Positive(t, stage.Total())
		assert.Equal(t, stage.Total(), remaining(t, stage))
		assert.NoError(t, stage.Close())
	})

	t.Run("every hit costs one resource", func(t *testing.T) {
		stage := open(t)
		defer stage.Close()

		destroyed := drain(t, stage)

		assert.Len(t, destroyed, stage.Total())
		assert.Zero(t, remaining(t, stage))
	})

	t.Run("hits at the same time", func(t *testing.T) {
		stage := open(t)
		defer stage.Close()
		actions := stage.Actions()

		var mu sync.Mutex
		var destroyed []string
		var wg sync.WaitGroup
		for i := range stage.Total() {
			wg.Go(func() {
				result := stage.Execute(ctx, actions[i%len(actions)])
				if result.Success {
					mu.Lock()
					defer mu.Unlock()
					destroyed = append(destroyed, result.Target)
				}
			})
		}
		wg.Wait()

		assert.Equal(t, stage.Total()-len(unique(destroyed)), remaining(t, stage))
	})

	t.Run("an unknown action hits nothing", func(t *testing.T) {
		stage := open(t)
		defer stage.Close()

		result := stage.Execute(ctx, "no such action")

		assert.False(t, result.Success)
		assert.Empty(t, result.Target)
		assert.NotEmpty(t, result.Message)
		assert.Equal(t, stage.Total(), remaining(t, stage))
	})
}

// Cloud is a cloud API that is faked or simulated for the tests.
type Cloud interface {
	// Add creates one resource for every action of the provider. It returns
	// the names their actions report as targets.
	Add(tags map[string]string) []string
	// Alive returns the targets from Add that are still there.
	Alive() []string
	// Open is what the provider makes of the cloud.
	Open(env chaos.Env) (chaos.Stage, error)
}

// TestCloud checks that a provider only touches the resources that carry the
// tags of its player. newCloud has to return an empty cloud on every call.
func TestCloud(t *testing.T, newCloud func(t *testing.T) Cloud) {
	mario, luigi := chaos.Env{Player: "mario"}, chaos.Env{Player: "luigi"}

	t.Run("a player only hits their own", func(t *testing.T) {
		cloud, people := populate(newCloud(t))

		stage := open(t, cloud, mario)
		assert.ElementsMatch(t, people.all(), cloud.Alive(), "opening a stage must not change anything")
		destroyed := drain(t, stage)

		assert.ElementsMatch(t, people.mario, destroyed)
		assert.ElementsMatch(t, without(people.all(), people.mario), cloud.Alive())
		assert.Equal(t, len(people.luigi), open(t, cloud, luigi).Total())
	})

	t.Run("a shared stage is everything with the stage tag", func(t *testing.T) {
		cloud, people := populate(newCloud(t))

		destroyed := drain(t, open(t, cloud, chaos.Env{}))

		assert.ElementsMatch(t, people.tagged(), destroyed)
		assert.ElementsMatch(t, people.strangers, cloud.Alive())
	})

	t.Run("a dry run leaves everything alone", func(t *testing.T) {
		cloud, people := populate(newCloud(t))
		stage := open(t, cloud, chaos.Env{Player: "mario", DryRun: true})

		for range 3 {
			for _, action := range stage.Actions() {
				result := stage.Execute(ctx, action)
				assert.True(t, result.Success, result.Message)
				assert.Contains(t, people.mario, result.Target)
			}
		}

		assert.ElementsMatch(t, people.all(), cloud.Alive())
		assert.Equal(t, stage.Total(), remaining(t, stage))
	})

	t.Run("a player without resources hits nothing", func(t *testing.T) {
		cloud, people := populate(newCloud(t))
		stage := open(t, cloud, chaos.Env{Player: "peach"})

		assert.Zero(t, stage.Total())
		for _, action := range stage.Actions() {
			result := stage.Execute(ctx, action)
			assert.False(t, result.Success)
			assert.Empty(t, result.Target)
			assert.NotEmpty(t, result.Message)
		}
		assert.ElementsMatch(t, people.all(), cloud.Alive())
	})

	t.Run("closing leaves everything alone", func(t *testing.T) {
		cloud, people := populate(newCloud(t))
		stage, err := cloud.Open(mario)
		require.NoError(t, err)

		assert.NoError(t, stage.Close())
		assert.ElementsMatch(t, people.all(), cloud.Alive())
	})

	TestStage(t, func(t *testing.T) chaos.Stage {
		cloud, _ := populate(newCloud(t))
		return open(t, cloud, mario)
	})
}

// population is what lives in the cloud of a test, by owner.
type population struct {
	mario, luigi []string
	unowned      []string // on the stage, but nobody's
	strangers    []string // not on the stage
}

func populate(cloud Cloud) (Cloud, population) {
	tags := func(stage, player string) map[string]string {
		tags := map[string]string{}
		if stage != "" {
			tags[chaos.StageTag] = stage
		}
		if player != "" {
			tags[chaos.PlayerTag] = player
		}
		return tags
	}
	add := func(stage, player string, times int) []string {
		var names []string
		for range times {
			names = append(names, cloud.Add(tags(stage, player))...)
		}
		return names
	}
	return cloud, population{
		mario:     add("true", "mario", 2),
		luigi:     add("true", "luigi", 1),
		unowned:   add("true", "", 1),
		strangers: slices.Concat(add("", "", 1), add("", "mario", 1), add("false", "mario", 1)),
	}
}

func (p population) tagged() []string {
	return slices.Concat(p.mario, p.luigi, p.unowned)
}

func (p population) all() []string {
	return slices.Concat(p.tagged(), p.strangers)
}

func without(names, gone []string) []string {
	return slices.DeleteFunc(slices.Clone(names), func(name string) bool { return slices.Contains(gone, name) })
}

func unique(names []string) []string {
	names = slices.Clone(names)
	slices.Sort(names)
	return slices.Compact(names)
}

// open closes the stage again when the test is over.
func open(t *testing.T, cloud Cloud, env chaos.Env) chaos.Stage {
	t.Helper()
	stage, err := cloud.Open(env)
	require.NoError(t, err)
	t.Cleanup(func() { _ = stage.Close() })
	return stage
}

func remaining(t *testing.T, stage chaos.Stage) int {
	t.Helper()
	remaining, err := stage.Remaining(ctx)
	require.NoError(t, err)
	return remaining
}

// drain runs the actions in turns until none of them finds anything. It
// returns what they destroyed.
func drain(t *testing.T, stage chaos.Stage) []string {
	t.Helper()
	var destroyed []string
	for hit := true; hit; {
		hit = false
		for _, action := range stage.Actions() {
			result := stage.Execute(ctx, action)
			if !result.Success {
				require.Empty(t, result.Target, "%s failed: %s", action, result.Message)
				require.NotEmpty(t, result.Message)
				continue
			}
			require.NotEmpty(t, result.Target)
			require.NotContains(t, destroyed, result.Target, "destroyed twice")
			destroyed = append(destroyed, result.Target)
			require.Equal(t, stage.Total()-len(destroyed), remaining(t, stage))
			hit = true
		}
	}
	return destroyed
}
