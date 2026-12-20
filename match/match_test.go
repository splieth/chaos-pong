package match

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"testing"
	"testing/synctest"

	"github.com/splieth/chaos-pong/chaos"
	_ "github.com/splieth/chaos-pong/chaos/mock"
	"github.com/splieth/chaos-pong/logging/logtest"
	"github.com/splieth/chaos-pong/sim"
	"github.com/splieth/chaos-pong/sim/geom"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeChaos records all events and answers with trigger.
type fakeChaos struct {
	trigger func(ctx context.Context, event chaos.Event) chaos.Result
	status  func() (chaos.Status, error) // optional

	mu     sync.Mutex
	events []chaos.Event
	closed int
}

func (f *fakeChaos) Close() error {
	f.closed++
	return errors.New("the match doesn't care")
}

func (f *fakeChaos) Trigger(ctx context.Context, event chaos.Event) chaos.Result {
	f.mu.Lock()
	f.events = append(f.events, event)
	f.mu.Unlock()
	return f.trigger(ctx, event)
}

func (f *fakeChaos) Status(context.Context) (chaos.Status, error) {
	if f.status == nil {
		return chaos.Status{}, nil
	}
	return f.status()
}

var quiet = slog.New(slog.DiscardHandler)

func newMatch(t *testing.T, engine Chaos) *Match {
	t.Helper()
	m, err := New(sim.New(1, sim.Levels{}), engine, InfrastructureRules, quiet)
	require.NoError(t, err)
	return m
}

// destroy destroys a different resource for every event.
func destroy(_ context.Context, event chaos.Event) chaos.Result {
	return chaos.Succeeded("i-"+event.ID, "Terminated instance")
}

// hang blocks until the match is closed.
func hang(ctx context.Context, _ chaos.Event) chaos.Result {
	<-ctx.Done()
	return chaos.Failed("", ctx.Err().Error())
}

// missBall plays until side misses the ball and returns all hits on the way.
// It gives up once the match is over.
func missBall(m *Match, side sim.Side) []Hit {
	var hits []Hit
	for before := m.Game.Score; m.Game.Score == before && !m.View().Over(); {
		if side == sim.Left {
			m.Game.Ball.Pos, m.Game.Ball.Dir = geom.Vector{X: 1, Y: 300}, geom.Vector{X: -1}
		} else {
			m.Game.Ball.Pos, m.Game.Ball.Dir = geom.Vector{X: sim.FieldWidth - sim.BallSize - 1, Y: 300}, geom.Vector{X: 1}
		}
		hits = append(hits, m.Step(sim.Input{})...)
	}
	return hits
}

// missAndWait plays until side misses the ball and the chaos is over. The hit can
// arrive in the same tick as the miss or later, so it collects both.
func missAndWait(m *Match, side sim.Side) []Hit {
	hits := missBall(m, side)
	synctest.Wait()
	return append(hits, m.Step(sim.Input{})...)
}

func TestStep_OneEventPerMiss(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		engine := &fakeChaos{trigger: destroy}
		m := newMatch(t, engine)
		defer m.Close()

		m.Step(sim.Input{})
		synctest.Wait()
		assert.Empty(t, engine.events, "nobody missed yet")

		var hits []Hit
		for _, side := range []sim.Side{sim.Left, sim.Right, sim.Left} {
			hits = append(hits, missAndWait(m, side)...)
		}

		require.Len(t, engine.events, 3)
		require.Len(t, hits, 3)
		ids := map[string]bool{}
		for i, player := range []sim.Side{sim.Left, sim.Right, sim.Left} {
			assert.Equal(t, string(player), engine.events[i].Player)
			assert.Equal(t, player, hits[i].Player)
			assert.Equal(t, "i-"+engine.events[i].ID, hits[i].Result.Target)
			ids[engine.events[i].ID] = true
		}
		assert.Len(t, ids, 3, "every event needs its own ID")
		assert.Equal(t, 2, m.View().Damage(sim.Left))
		assert.Equal(t, 1, m.View().Damage(sim.Right))
	})
}

func TestStep_ReturnsFailures(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := newMatch(t, &fakeChaos{trigger: func(context.Context, chaos.Event) chaos.Result {
			return chaos.Failed("i-1", "access denied")
		}})
		defer m.Close()

		hits := missAndWait(m, sim.Left)

		require.Len(t, hits, 1)
		assert.False(t, hits[0].Result.Success)
		assert.Equal(t, "access denied", hits[0].Result.Message)
		assert.Zero(t, m.View().Damage(sim.Left))
	})
}

func TestStep_DoesNotWaitForSlowChaos(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := newMatch(t, &fakeChaos{trigger: hang})
		defer m.Close()

		missBall(m, sim.Left)
		synctest.Wait() // the worker is busy now
		for range queueSize {
			assert.Empty(t, missBall(m, sim.Right))
		}
		hits := missBall(m, sim.Left)

		require.Len(t, hits, 1, "the queue is full")
		assert.Equal(t, sim.Left, hits[0].Player)
		assert.False(t, hits[0].Result.Success)
		assert.Equal(t, "too much chaos at once", hits[0].Result.Message)
		assert.False(t, hits[0].Result.Timestamp.IsZero())
		assert.Equal(t, sim.Score{Left: queueSize, Right: 2}, m.Game.Score)
	})
}

func TestDamage_CountsEachResourceOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := newMatch(t, &fakeChaos{trigger: func(context.Context, chaos.Event) chaos.Result {
			return chaos.Succeeded("i-1", "Terminated instance")
		}})
		defer m.Close()

		first := missAndWait(m, sim.Left)
		second := missAndWait(m, sim.Right)

		require.Len(t, first, 1)
		require.Len(t, second, 1)
		assert.False(t, first[0].Repeated)
		assert.True(t, second[0].Repeated)
		assert.Equal(t, 1, m.View().Damage(sim.Left))
		assert.Zero(t, m.View().Damage(sim.Right))
	})
}

func TestStatus_FollowsTheHits(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		remaining, failing := 3, false
		engine := &fakeChaos{trigger: destroy, status: func() (chaos.Status, error) {
			if failing {
				return chaos.Status{}, errors.New("no permission")
			}
			return chaos.Status{Mode: chaos.Live, Players: map[string]chaos.Resources{
				"left": {Total: 3, Remaining: remaining},
			}}, nil
		}}
		m := newMatch(t, engine)
		defer m.Close()
		assert.Equal(t, 3, m.Status().Players["left"].Remaining)

		remaining = 2
		missAndWait(m, sim.Left)
		assert.Equal(t, 2, m.Status().Players["left"].Remaining)

		failing = true
		missAndWait(m, sim.Left)
		assert.Equal(t, chaos.Live, m.Status().Mode)
		_, known := m.Status().Players["left"].Health()
		assert.False(t, known, "better unknown than outdated")
	})
}

func TestStatus_IsUpToDateAfterClose(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		remaining := 3
		m := newMatch(t, &fakeChaos{trigger: destroy, status: func() (chaos.Status, error) {
			return chaos.Status{Players: map[string]chaos.Resources{"left": {Total: 3, Remaining: remaining}}}, nil
		}})

		remaining = 2
		missBall(m, sim.Left)
		m.Close()

		assert.Equal(t, 2, m.Status().Players["left"].Remaining)
	})
}

func TestNew_StatusFails(t *testing.T) {
	engine := &fakeChaos{status: func() (chaos.Status, error) {
		return chaos.Status{}, errors.New("no permission")
	}}

	_, err := New(sim.New(1, sim.Levels{}), engine, InfrastructureRules, quiet)

	assert.ErrorContains(t, err, "no permission")
	assert.Equal(t, 1, engine.closed)
}

func TestHits_StartEmptyForEveryMatch(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		first := newMatch(t, &fakeChaos{trigger: destroy})
		missAndWait(first, sim.Left)
		missBall(first, sim.Right)
		first.Close()

		require.Len(t, first.Hits(), 2, "hits from Close count too")
		assert.Equal(t, sim.Left, first.Hits()[0].Player)
		assert.Equal(t, sim.Right, first.Hits()[1].Player)

		second := newMatch(t, &fakeChaos{trigger: destroy})
		defer second.Close()
		assert.Empty(t, second.Hits())
		assert.Zero(t, second.View().Damage(sim.Left))
	})
}

func TestClose(t *testing.T) {
	// synctest fails if the worker is still around at the end.
	synctest.Test(t, func(t *testing.T) {
		engine := &fakeChaos{trigger: hang}
		m := newMatch(t, engine)
		missBall(m, sim.Left)
		missBall(m, sim.Right)

		hits := m.Close()

		require.Len(t, hits, 2, "no miss gets lost")
		for _, hit := range hits {
			assert.Equal(t, context.Canceled.Error(), hit.Result.Message)
		}
		assert.Empty(t, m.Close())
		assert.Empty(t, missBall(m, sim.Left))
		assert.Len(t, engine.events, 2)
		assert.Equal(t, 1, engine.closed)
	})
}

func TestMatch_WithoutChaos(t *testing.T) {
	m := newMatch(t, nil)

	assert.Empty(t, missBall(m, sim.Left))
	assert.Equal(t, 1, m.Game.Score.Right)
	assert.Empty(t, m.Close())
}

func TestMatch_SharedStageWithRealEngine(t *testing.T) {
	cfg := chaos.DefaultConfig()
	cfg.Infrastructure = chaos.Shared
	engine, err := chaos.NewEngine(context.Background(), cfg, string(sim.Left), string(sim.Right))
	require.NoError(t, err)
	before, err := engine.Status(context.Background())
	require.NoError(t, err)
	total := before.Players[string(sim.Left)].Total

	synctest.Test(t, func(t *testing.T) {
		m := newMatch(t, engine)
		defer m.Close()

		for !m.View().Over() {
			missAndWait(m, sim.Left)
			missAndWait(m, sim.Right)
		}

		assert.Equal(t, total/2, m.View().Damage(sim.Left))
		assert.Equal(t, total/2, m.View().Damage(sim.Right))
		assert.Zero(t, m.Status().Players[string(sim.Left)].Remaining)
		assert.Equal(t, Outcome{Winner: sim.Left, Reason: "The stage is down, right destroyed the last of it"}, m.Outcome())
	})
}

func TestStep_LogsWhatTheEngineNeverSees(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		logger, log := logtest.New()
		m, err := New(sim.New(1, sim.Levels{}), &fakeChaos{trigger: hang}, InfrastructureRules, logger)
		require.NoError(t, err)
		defer m.Close()

		missBall(m, sim.Left)
		synctest.Wait() // the worker is busy now
		for range queueSize {
			missBall(m, sim.Right)
		}
		assert.Empty(t, log.Lines(), "the engine logs those")
		missBall(m, sim.Left)

		lines := log.Find("chaos")
		require.Len(t, lines, 1)
		assert.Equal(t, "WARN", lines[0]["level"])
		assert.Equal(t, map[string]any{
			"event": fmt.Sprintf("miss-%d", queueSize+2), "player": "left",
			"success": false, "message": "too much chaos at once",
		}, lines[0].Attrs())
	})
}

func TestMatch_LogsTroubleWithTheChaos(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		logger, log := logtest.New()
		broken := false
		m, err := New(sim.New(1, sim.Levels{}), &fakeChaos{trigger: destroy, status: func() (chaos.Status, error) {
			if broken {
				return chaos.Status{}, errors.New("no permission")
			}
			return chaos.Status{}, nil
		}}, InfrastructureRules, logger)
		require.NoError(t, err)

		broken = true
		missAndWait(m, sim.Left)
		m.Close()

		lines := log.Lines()
		require.Len(t, lines, 2)
		assert.Equal(t, "WARN", lines[0]["level"])
		assert.Equal(t, "can't read the chaos status", lines[0]["msg"])
		assert.Equal(t, "no permission", lines[0]["err"])
		assert.Equal(t, "WARN", lines[1]["level"])
		assert.Equal(t, "can't close the chaos", lines[1]["msg"])
		assert.Equal(t, "the match doesn't care", lines[1]["err"])
	})
}

func TestClose_CancelledStatusIsNoTrouble(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		logger, log := logtest.New()
		engine := &fakeChaos{trigger: hang}
		m, err := New(sim.New(1, sim.Levels{}), engine, InfrastructureRules, logger)
		require.NoError(t, err)
		engine.status = func() (chaos.Status, error) { return chaos.Status{}, context.Canceled }

		missBall(m, sim.Left)
		synctest.Wait()
		m.Close()

		assert.Empty(t, log.Find("can't read the chaos status"))
	})
}

func TestHit_LogValue(t *testing.T) {
	logger, log := logtest.New()
	destroyed := chaos.Succeeded("i-1", "Terminated instance")
	destroyed.Provider = "mock"

	logger.Info("hit", "", Hit{Player: sim.Left, Result: destroyed})
	logger.Info("hit", "", Hit{Player: sim.Right, Result: destroyed, Repeated: true})

	lines := log.Lines()
	want := map[string]any{"player": "left", "provider": "mock", "target": "i-1", "success": true, "message": "Terminated instance"}
	assert.Equal(t, want, lines[0].Attrs())
	want["player"], want["repeated"] = "right", true
	assert.Equal(t, want, lines[1].Attrs())
}

func TestView_Tally(t *testing.T) {
	terminated := chaos.Succeeded("i-1", "Terminated instance")
	view := View{Hits: []Hit{
		{Player: sim.Left, Result: terminated},
		{Player: sim.Left, Result: chaos.Succeeded("i-2", "Terminated instance")},
		{Player: sim.Left, Result: chaos.Succeeded("vol-1", "Destroyed volume")},
		{Player: sim.Left, Result: terminated, Repeated: true},
		{Player: sim.Left, Result: chaos.Failed("", "too much chaos at once")},
		{Player: sim.Right, Result: chaos.Failed("i-3", "timeout")},
	}}

	assert.Equal(t, Tally{Destroyed: 3, Failed: 1, Kinds: map[string]int{"Terminated instance": 2, "Destroyed volume": 1}}, view.Tally(sim.Left))
	assert.Equal(t, Tally{Failed: 1, Kinds: map[string]int{}}, view.Tally(sim.Right))
	assert.Equal(t, 3, view.Damage(sim.Left), "the same as the tally")
}
