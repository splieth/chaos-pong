package match

import (
	"context"
	"testing"
	"testing/synctest"

	"github.com/splieth/chaos-pong/chaos"
	"github.com/splieth/chaos-pong/sim"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func levelMatch(t *testing.T, engine Chaos, levels sim.Levels) *Match {
	t.Helper()
	m, err := New(sim.New(1, levels), engine, InfrastructureRules, quiet)
	require.NoError(t, err)
	return m
}

func eventIDs(engine *fakeChaos) []string {
	engine.mu.Lock()
	defer engine.mu.Unlock()
	var ids []string
	for _, event := range engine.events {
		ids = append(ids, event.ID)
	}
	return ids
}

func TestStep_OneActionPerLevel(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		engine := &fakeChaos{trigger: destroy}
		m := levelMatch(t, engine, sim.Levels{Max: 3, Points: 1})
		defer m.Close()

		// The level at the miss counts, the point it gives raises it.
		var hits []Hit
		for _, side := range []sim.Side{sim.Left, sim.Right, sim.Left, sim.Right} {
			hits = append(hits, missAndWait(m, side)...)
		}

		assert.Equal(t, []string{
			"miss-1",
			"miss-2", "miss-2-2",
			"miss-3", "miss-3-2", "miss-3-3",
			"miss-4", "miss-4-2", "miss-4-3",
		}, eventIDs(engine))
		require.Len(t, hits, 9)
		assert.Equal(t, sim.Right, hits[2].Player)
		assert.Equal(t, 4, m.View().Damage(sim.Left))
		assert.Equal(t, 5, m.View().Damage(sim.Right))
		assert.Equal(t, 3, m.View().Field.Level)
	})
}

func TestStep_AFailureEndsTheChaosOfAMiss(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		engine := &fakeChaos{trigger: func(ctx context.Context, event chaos.Event) chaos.Result {
			if event.ID == "miss-2-2" {
				return chaos.Failed("", "access denied")
			}
			return destroy(ctx, event)
		}}
		m := levelMatch(t, engine, sim.Levels{Max: 3, Points: 1})
		defer m.Close()

		missAndWait(m, sim.Left)
		hits := missAndWait(m, sim.Left)

		assert.Equal(t, []string{"miss-1", "miss-2", "miss-2-2"}, eventIDs(engine))
		require.Len(t, hits, 2)
		assert.False(t, hits[1].Result.Success)

		// The next miss starts over.
		missAndWait(m, sim.Left)
		assert.Len(t, eventIDs(engine), 6)
	})
}

func TestStep_LevelsWithoutChaos(t *testing.T) {
	m := levelMatch(t, nil, sim.Levels{Max: 3, Points: 1})

	assert.Empty(t, missBall(m, sim.Left))
	assert.Equal(t, 2, m.View().Field.Level)
}

// The limit and the mode come from the chaos config. No level changes them.
func TestMatch_LevelsKeepToTheConfig(t *testing.T) {
	cfg := chaos.DefaultConfig()
	cfg.Limit = 4
	engine, err := chaos.NewEngine(context.Background(), cfg, string(sim.Left), string(sim.Right))
	require.NoError(t, err)

	synctest.Test(t, func(t *testing.T) {
		m := levelMatch(t, engine, sim.Levels{Max: 5, Points: 1})
		defer m.Close()

		for _, side := range []sim.Side{sim.Left, sim.Right, sim.Left} {
			missAndWait(m, side)
		}

		view := m.View()
		assert.Equal(t, 4, view.Damage(sim.Left)+view.Damage(sim.Right))
		assert.Equal(t, 4, view.Status.Used)
		assert.Equal(t, chaos.Simulation, view.Status.Mode)
		assert.Len(t, view.Hits, 5, "the third miss stops at the limit")
		assert.Equal(t, "The limit is reached, left used it up", view.Outcome.Reason)
	})
}
