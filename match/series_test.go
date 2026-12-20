package match

import (
	"errors"
	"testing"
	"testing/synctest"

	"github.com/splieth/chaos-pong/chaos"
	"github.com/splieth/chaos-pong/logging/logtest"
	"github.com/splieth/chaos-pong/sim"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeRound is a match that is over once it has a winner.
type fakeRound struct {
	name    string
	outcome Outcome
	steps   int
	closed  int
	late    []Hit // returned by Close
}

func (r *fakeRound) Step(sim.Input) []Hit {
	r.steps++
	return []Hit{{Player: sim.Left, Result: chaos.Succeeded(r.name, "")}}
}

func (r *fakeRound) View() View {
	return View{Notice: r.name, Outcome: r.outcome}
}

func (r *fakeRound) Close() []Hit {
	r.closed++
	late := r.late
	r.late = nil
	return late
}

// rounds starts the given rounds one after the other. A nil round fails to
// start.
func rounds(all ...*fakeRound) (start func() (Round, error), calls *int) {
	calls = new(int)
	return func() (Round, error) {
		next := all[*calls]
		*calls++
		if next == nil {
			return nil, errors.New("no cloud today")
		}
		return next, nil
	}, calls
}

var won = Outcome{Winner: sim.Left, Reason: "Right has no infrastructure left"}

func targets(hits []Hit) []string {
	var all []string
	for _, hit := range hits {
		all = append(all, hit.Result.Target)
	}
	return all
}

func TestNewSeries(t *testing.T) {
	first := &fakeRound{name: "first"}
	start, calls := rounds(first)

	series, err := NewSeries(start, quiet)

	require.NoError(t, err)
	assert.Equal(t, 1, *calls)
	assert.Equal(t, []string{"first"}, targets(series.Step(sim.Input{})))
	assert.Equal(t, "first", series.View().Notice)
}

func TestNewSeries_CannotStart(t *testing.T) {
	start, _ := rounds(nil)

	_, err := NewSeries(start, quiet)

	assert.EqualError(t, err, "no cloud today")
}

func TestRematch_OnlyOnceOver(t *testing.T) {
	first := &fakeRound{name: "first"}
	start, calls := rounds(first, &fakeRound{name: "second"})
	series, err := NewSeries(start, quiet)
	require.NoError(t, err)

	series.Rematch()

	assert.Equal(t, 1, *calls)
	assert.Zero(t, first.closed)
	assert.Equal(t, []string{"first"}, targets(series.Step(sim.Input{})))
}

func TestRematch(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		first := &fakeRound{name: "first", outcome: won, late: []Hit{{Result: chaos.Succeeded("late", "")}}}
		second := &fakeRound{name: "second"}
		start, calls := rounds(first, second)
		series, err := NewSeries(start, quiet)
		require.NoError(t, err)

		series.Rematch()
		series.Rematch() // already starting

		assert.Equal(t, 1, first.closed)
		assert.Equal(t, "Starting the next match", series.View().Notice)
		assert.Equal(t, won, series.View().Outcome, "the last match stays on screen")
		synctest.Wait()
		assert.Equal(t, 2, *calls)

		assert.Equal(t, []string{"late", "second"}, targets(series.Step(sim.Input{})))
		assert.Equal(t, "second", series.View().Notice)
		assert.Zero(t, first.steps, "the last match doesn't play on")
	})
}

func TestRematch_WaitsForTheNextMatch(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		first := &fakeRound{name: "first", outcome: won, late: []Hit{{Result: chaos.Succeeded("late", "")}}}
		release := make(chan struct{})
		series, err := NewSeries(func() (Round, error) {
			if first.closed == 0 {
				return first, nil
			}
			<-release
			return &fakeRound{name: "second"}, nil
		}, quiet)
		require.NoError(t, err)

		series.Rematch()
		synctest.Wait()

		assert.Equal(t, []string{"late"}, targets(series.Step(sim.Input{})))
		assert.Empty(t, series.Step(sim.Input{}), "nothing to play yet")
		assert.Zero(t, first.steps)
		close(release)
		synctest.Wait()
		assert.Equal(t, []string{"second"}, targets(series.Step(sim.Input{})))
	})
}

func TestRematch_NextMatchCannotStart(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		logger, log := logtest.New()
		first := &fakeRound{name: "first", outcome: won}
		start, calls := rounds(first, nil, &fakeRound{name: "third"})
		series, err := NewSeries(start, logger)
		require.NoError(t, err)

		series.Rematch()
		synctest.Wait()
		series.Step(sim.Input{})

		assert.Equal(t, "The next match can't start, try again", series.View().Notice)
		assert.Equal(t, won, series.View().Outcome)
		lines := log.Find("the next match can't start")
		require.Len(t, lines, 1)
		assert.Equal(t, "ERROR", lines[0]["level"])
		assert.Equal(t, "no cloud today", lines[0]["err"])

		series.Rematch()
		synctest.Wait()
		assert.Equal(t, 3, *calls)
		assert.Equal(t, []string{"third"}, targets(series.Step(sim.Input{})))
		assert.Equal(t, "third", series.View().Notice)
	})
}

func TestSeries_Close(t *testing.T) {
	first := &fakeRound{name: "first", late: []Hit{{Result: chaos.Succeeded("late", "")}}}
	start, _ := rounds(first)
	series, err := NewSeries(start, quiet)
	require.NoError(t, err)

	assert.Equal(t, []string{"late"}, targets(series.Close()))
	assert.Equal(t, 1, first.closed)
}

func TestSeries_CloseWhileStarting(t *testing.T) {
	tests := map[string]*fakeRound{
		"started":         {name: "second"},
		"failed to start": nil,
	}
	for name, second := range tests {
		t.Run(name, func(t *testing.T) {
			first := &fakeRound{name: "first", outcome: won, late: []Hit{{Result: chaos.Succeeded("late", "")}}}
			start, _ := rounds(first, second)
			series, err := NewSeries(start, quiet)
			require.NoError(t, err)

			series.Rematch()
			hits := series.Close()

			assert.Equal(t, []string{"late"}, targets(hits), "Step never returned it")
			if second != nil {
				assert.Equal(t, 1, second.closed)
			} else {
				assert.Equal(t, 2, first.closed, "closing twice does no harm")
			}
		})
	}
}

func TestSeries_RealMatches(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		series, err := NewSeries(func() (Round, error) {
			return New(sim.New(1, sim.Levels{}), scripted([]chaos.Status{separate(1, 1, 1)}), InfrastructureRules, quiet)
		}, quiet)
		require.NoError(t, err)
		defer series.Close()
		first := series.current.(*Match)

		missAndWait(first, sim.Left)
		series.Rematch()
		synctest.Wait()
		series.Step(sim.Input{})

		assert.False(t, series.View().Over())
		assert.NotSame(t, first, series.current)
		assert.Nil(t, first.queue, "the last match is closed")
	})
}
