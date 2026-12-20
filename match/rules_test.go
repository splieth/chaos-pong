package match

import (
	"context"
	"flag"
	"io"
	"testing"
	"testing/synctest"

	"github.com/splieth/chaos-pong/chaos"
	"github.com/splieth/chaos-pong/logging/logtest"
	"github.com/splieth/chaos-pong/sim"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// scripted reports statuses[n] after n events. Every event destroys another
// resource unless results says otherwise.
func scripted(statuses []chaos.Status, results ...chaos.Result) *fakeChaos {
	engine := &fakeChaos{}
	engine.trigger = func(ctx context.Context, event chaos.Event) chaos.Result {
		engine.mu.Lock()
		n := len(engine.events)
		engine.mu.Unlock()
		if n <= len(results) {
			return results[n-1]
		}
		return destroy(ctx, event)
	}
	engine.status = func() (chaos.Status, error) {
		engine.mu.Lock()
		defer engine.mu.Unlock()
		return statuses[min(len(engine.events), len(statuses)-1)], nil
	}
	return engine
}

// separate is a status with the remaining resources of each player out of
// total.
func separate(total, left, right int) chaos.Status {
	return chaos.Status{Mode: chaos.Simulation, Infrastructure: chaos.Separate, Players: map[string]chaos.Resources{
		string(sim.Left):  {Total: total, Remaining: left},
		string(sim.Right): {Total: total, Remaining: right},
	}}
}

func shared(total, remaining int) chaos.Status {
	stage := chaos.Resources{Total: total, Remaining: remaining}
	return chaos.Status{Mode: chaos.Simulation, Infrastructure: chaos.Shared, Players: map[string]chaos.Resources{
		string(sim.Left):  stage,
		string(sim.Right): stage,
	}}
}

func limited(status chaos.Status, limit, used int) chaos.Status {
	status.Limit, status.Used = limit, used
	return status
}

func TestJudge(t *testing.T) {
	failed := chaos.Failed("i-x", "timeout")
	tests := map[string]struct {
		statuses []chaos.Status // after each miss
		results  []chaos.Result
		misses   []sim.Side
		want     Outcome
	}{
		"own infrastructure gone": {
			statuses: []chaos.Status{separate(2, 2, 2), separate(2, 1, 2), separate(2, 1, 1), separate(2, 0, 1)},
			misses:   []sim.Side{sim.Left, sim.Right, sim.Left},
			want:     Outcome{Winner: sim.Right, Reason: "Left has no infrastructure left"},
		},
		"the other one is gone": {
			statuses: []chaos.Status{separate(2, 2, 2), separate(2, 1, 0)},
			misses:   []sim.Side{sim.Left},
			want:     Outcome{Winner: sim.Left, Reason: "Right has no infrastructure left"},
		},
		"dry run": {
			statuses: []chaos.Status{separate(1, 1, 1)}, // nothing really goes away
			misses:   []sim.Side{sim.Right},
			want:     Outcome{Winner: sim.Left, Reason: "Right has no infrastructure left"},
		},
		"stage down": {
			statuses: []chaos.Status{shared(3, 3)},
			misses:   []sim.Side{sim.Left, sim.Right, sim.Right},
			want:     Outcome{Winner: sim.Left, Reason: "The stage is down, right destroyed more of it"},
		},
		"stage down by the one who destroyed less": {
			statuses: []chaos.Status{shared(3, 3)},
			misses:   []sim.Side{sim.Right, sim.Right, sim.Left},
			want:     Outcome{Winner: sim.Left, Reason: "The stage is down, right destroyed more of it"},
		},
		"stage down on a tie": {
			statuses: []chaos.Status{shared(2, 2)},
			misses:   []sim.Side{sim.Right, sim.Left},
			want:     Outcome{Winner: sim.Right, Reason: "The stage is down, left destroyed the last of it"},
		},
		"limit with separate infrastructure": {
			statuses: []chaos.Status{limited(separate(4, 4, 4), 3, 0), limited(separate(4, 3, 4), 3, 1),
				limited(separate(4, 2, 4), 3, 2), limited(separate(4, 2, 3), 3, 3)},
			misses: []sim.Side{sim.Left, sim.Left, sim.Right},
			want:   Outcome{Winner: sim.Right, Reason: "The limit is reached, left lost more"},
		},
		"limit with separate infrastructure on a tie": {
			statuses: []chaos.Status{limited(separate(4, 4, 4), 2, 0), limited(separate(4, 3, 4), 2, 1),
				limited(separate(4, 3, 3), 2, 2)},
			misses: []sim.Side{sim.Left, sim.Right},
			want:   Outcome{Winner: sim.Left, Reason: "The limit is reached, right used it up"},
		},
		"limit used up by a failure": {
			statuses: []chaos.Status{limited(separate(4, 4, 4), 2, 0), limited(separate(4, 3, 4), 2, 1),
				limited(separate(4, 3, 4), 2, 2)},
			results: []chaos.Result{chaos.Succeeded("i-1", ""), failed},
			misses:  []sim.Side{sim.Left, sim.Right},
			want:    Outcome{Winner: sim.Right, Reason: "The limit is reached, left lost more"},
		},
		"limit with unknown health": {
			statuses: []chaos.Status{limited(separate(0, 0, 0), 1, 0), limited(separate(0, 0, 0), 1, 1)},
			misses:   []sim.Side{sim.Left},
			want:     Outcome{Winner: sim.Right, Reason: "The limit is reached, left used it up"},
		},
		"limit on a shared stage": {
			statuses: []chaos.Status{limited(shared(5, 5), 3, 0), limited(shared(5, 4), 3, 1),
				limited(shared(5, 3), 3, 2), limited(shared(5, 2), 3, 3)},
			misses: []sim.Side{sim.Right, sim.Left, sim.Left},
			want:   Outcome{Winner: sim.Right, Reason: "The limit is reached, left destroyed more"},
		},
		"limit on a shared stage on a tie": {
			statuses: []chaos.Status{limited(shared(5, 5), 2, 0), limited(shared(5, 4), 2, 1), limited(shared(5, 3), 2, 2)},
			misses:   []sim.Side{sim.Right, sim.Left},
			want:     Outcome{Winner: sim.Right, Reason: "The limit is reached, left destroyed the last"},
		},
		"repeated hits do no damage": {
			statuses: []chaos.Status{shared(2, 2)},
			results:  []chaos.Result{chaos.Succeeded("i-1", ""), chaos.Succeeded("i-1", ""), chaos.Succeeded("i-2", "")},
			misses:   []sim.Side{sim.Left, sim.Left, sim.Right},
			want:     Outcome{Winner: sim.Left, Reason: "The stage is down, right destroyed the last of it"},
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				m := newMatch(t, scripted(tt.statuses, tt.results...))
				defer m.Close()

				for i, side := range tt.misses {
					assert.False(t, m.View().Over(), "over after %d misses", i)
					missAndWait(m, side)
				}

				assert.Equal(t, tt.want, m.Outcome())
				assert.Equal(t, tt.want, m.View().Outcome)
			})
		})
	}
}

func TestJudge_GoesOn(t *testing.T) {
	tests := map[string]struct {
		rules    Rules
		statuses []chaos.Status
	}{
		"classic rules":     {ClassicRules, []chaos.Status{separate(1, 1, 1)}},
		"unknown health":    {InfrastructureRules, []chaos.Status{separate(0, 0, 0)}},
		"unknown resources": {InfrastructureRules, []chaos.Status{{Mode: chaos.Simulation}}},
		"limit not reached": {InfrastructureRules, []chaos.Status{limited(separate(9, 9, 9), 3, 0)}},
		"limit of nothing":  {InfrastructureRules, []chaos.Status{limited(separate(9, 9, 9), 0, 0)}},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				m, err := New(sim.New(1, sim.Levels{}), scripted(tt.statuses), tt.rules, quiet)
				require.NoError(t, err)
				defer m.Close()

				missAndWait(m, sim.Left)
				missAndWait(m, sim.Right)

				assert.False(t, m.View().Over())
			})
		})
	}
}

func TestStep_StandsStillOnceOver(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		gate := make(chan struct{}) // lets one action through at a time
		engine := scripted([]chaos.Status{separate(1, 1, 1)})
		destroying := engine.trigger
		engine.trigger = func(ctx context.Context, event chaos.Event) chaos.Result {
			<-gate
			return destroying(ctx, event)
		}
		m := newMatch(t, engine)
		defer m.Close()

		missBall(m, sim.Left)
		missBall(m, sim.Right)
		gate <- struct{}{}
		synctest.Wait()
		m.Step(sim.Input{})
		require.True(t, m.View().Over())
		field := m.Game.View()

		for range sim.TicksPerSecond {
			m.Step(sim.Input{Left: sim.Down, Right: sim.Down})
		}
		assert.Equal(t, field, m.Game.View(), "nothing moves")

		gate <- struct{}{}
		synctest.Wait()
		late := m.Step(sim.Input{})
		require.Len(t, late, 1, "the chaos of earlier misses still comes in")
		assert.Equal(t, sim.Right, late[0].Player)
		assert.Equal(t, Outcome{Winner: sim.Right, Reason: "Left has no infrastructure left"}, m.Outcome(), "it stays decided")
		assert.Zero(t, m.Status().Players[string(sim.Right)].Remaining)
	})
}

func TestCountPoints(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m, err := New(sim.New(1, sim.Levels{}), scripted([]chaos.Status{separate(1, 1, 1)}), ClassicRules, quiet)
		require.NoError(t, err)
		defer m.Close()

		for range ClassicPoints - 1 {
			missBall(m, sim.Left)
			missBall(m, sim.Right)
		}
		require.False(t, m.View().Over(), "10:10 isn't over")
		missBall(m, sim.Left)

		assert.Equal(t, Outcome{Winner: sim.Right, Reason: "Right has 11 points"}, m.Outcome())
		assert.Equal(t, sim.Score{Left: 10, Right: 11}, m.Game.Score)
	})
}

func TestCountPoints_WithoutChaos(t *testing.T) {
	m, err := New(sim.New(1, sim.Levels{}), nil, ClassicRules, quiet)
	require.NoError(t, err)

	for range ClassicPoints {
		missBall(m, sim.Right)
	}

	assert.Equal(t, Outcome{Winner: sim.Left, Reason: "Left has 11 points"}, m.Outcome())
}

func TestEnd_LogsTheWinner(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		logger, log := logtest.New()
		m, err := New(sim.New(1, sim.Levels{}), scripted([]chaos.Status{separate(1, 1, 1)}), InfrastructureRules, logger)
		require.NoError(t, err)
		defer m.Close()

		missAndWait(m, sim.Left)

		lines := log.Find("match won")
		require.Len(t, lines, 1)
		assert.Equal(t, "INFO", lines[0]["level"])
		assert.Equal(t, "right", lines[0]["winner"])
		assert.Equal(t, "Left has no infrastructure left", lines[0]["reason"])
		assert.Equal(t, "0:1", lines[0]["score"])
	})
}

func TestStatus_TakesOffWhatIsDestroyed(t *testing.T) {
	tests := map[string]struct {
		statuses []chaos.Status
		results  []chaos.Result
		want     chaos.Status
	}{
		"dry run": {
			statuses: []chaos.Status{separate(5, 5, 5)},
			want:     separate(5, 4, 5),
		},
		"the cloud knows better": {
			statuses: []chaos.Status{separate(5, 5, 5), separate(5, 2, 5)},
			want:     separate(5, 2, 5),
		},
		"failures and repeats": {
			statuses: []chaos.Status{separate(5, 5, 5)},
			results:  []chaos.Result{chaos.Failed("i-1", "nope"), chaos.Succeeded("i-2", ""), chaos.Succeeded("i-2", "")},
			want:     separate(5, 4, 5),
		},
		"shared stage": {
			statuses: []chaos.Status{shared(5, 5)},
			want:     shared(5, 4),
		},
		"never below zero": {
			statuses: []chaos.Status{separate(1, 1, 1), separate(1, 0, 1), separate(1, 0, 1), separate(0, 0, 0)},
			want:     separate(0, 0, 0),
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				misses := max(1, len(tt.results), len(tt.statuses)-1)
				m, err := New(sim.New(1, sim.Levels{}), scripted(tt.statuses, tt.results...), ClassicRules, quiet)
				require.NoError(t, err)
				defer m.Close()
				original := tt.statuses[len(tt.statuses)-1].Players[string(sim.Left)]

				for range misses {
					missAndWait(m, sim.Left)
				}

				assert.Equal(t, tt.want, m.Status())
				assert.Equal(t, original, tt.statuses[len(tt.statuses)-1].Players[string(sim.Left)], "the engine's map stays as it is")
			})
		})
	}
}

func TestRules_Set(t *testing.T) {
	var rules Rules
	require.NoError(t, rules.Set("classic"))
	assert.Equal(t, ClassicRules, rules)
	require.NoError(t, rules.Set("infrastructure"))
	assert.Equal(t, InfrastructureRules, rules)

	err := rules.Set("chess")
	assert.EqualError(t, err, `unknown rules "chess", use infrastructure or classic`)
	assert.Equal(t, InfrastructureRules, rules, "unchanged")
}

func TestRulesFlag(t *testing.T) {
	tests := map[string]struct {
		args []string
		want Rules
	}{
		"default": {nil, InfrastructureRules},
		"classic": {[]string{"-rules", "classic"}, ClassicRules},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			flags := flag.NewFlagSet("test", flag.ContinueOnError)
			rules := RulesFlag(flags)

			require.NoError(t, flags.Parse(tt.args))

			assert.Equal(t, tt.want, *rules)
			assert.Equal(t, string(tt.want), flags.Lookup("rules").Value.String())
		})
	}

	flags := flag.NewFlagSet("test", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	RulesFlag(flags)
	assert.ErrorContains(t, flags.Parse([]string{"-rules", "golf"}), `unknown rules "golf"`)
	assert.Empty(t, (*Rules)(nil).String(), "the flag package asks the zero value")
}
