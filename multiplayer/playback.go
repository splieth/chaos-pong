package multiplayer

import (
	"math"

	"github.com/splieth/chaos-pong/protocol"
	"github.com/splieth/chaos-pong/sim"
	"github.com/splieth/chaos-pong/sim/geom"
)

const (
	// jitter is how many ticks a state may be late before the game stutters.
	jitter = 2
	// maxDrift is how many ticks playback may be off before it skips ahead.
	maxDrift = 15
	// maxStates is how many states playback keeps if nobody is watching.
	maxStates = 120
)

// playback shows the states of the server a moment later. That way it usually
// knows the next state already and can move smoothly towards it.
type playback struct {
	states []protocol.State // oldest first, never empty after the first add
	now    float64          // the tick on screen
}

func (p *playback) add(state protocol.State) {
	if len(p.states) > 0 && state.Tick <= p.latest().Tick {
		return
	}
	p.states = append(p.states, state)
	if len(p.states) > maxStates {
		p.states = p.states[1:]
	}
}

func (p *playback) latest() protocol.State { return p.states[len(p.states)-1] }

// advance moves on by one tick, a bit faster or slower if it drifts away from
// the server.
func (p *playback) advance() {
	if len(p.states) < 2 {
		return
	}
	latest := float64(p.latest().Tick)
	interval := latest - float64(p.states[len(p.states)-2].Tick)
	target := latest - interval - jitter
	if drift := target - p.now; math.Abs(drift) > maxDrift+interval {
		p.now = target
	} else {
		p.now = min(p.now+1+0.05*drift, latest)
	}
	for len(p.states) > 2 && float64(p.states[1].Tick) <= p.now {
		p.states = p.states[1:]
	}
}

// catchUp shows the latest state right away. Nothing comes after it.
func (p *playback) catchUp() {
	if len(p.states) == 0 {
		return
	}
	p.states = p.states[len(p.states)-1:]
}

// view returns what is on screen. The ball doesn't fly back after a point, it
// just appears in the center.
func (p *playback) view() sim.View {
	if len(p.states) == 0 {
		return sim.New(0, sim.Levels{}).View()
	}
	from := p.states[0]
	to := from
	if len(p.states) > 1 {
		to = p.states[1]
	}
	if p.now >= float64(to.Tick) {
		from = to
	}

	progress := 0.0
	if to.Tick > from.Tick {
		progress = max(0, (p.now-float64(from.Tick))/float64(to.Tick-from.Tick))
	}
	view := sim.View{
		Ball:  geom.Vector(from.Ball),
		Left:  between(from.Left, to.Left, progress),
		Right: between(from.Right, to.Right, progress),
		Score: sim.Score(from.Score),
		Level: from.Level,
	}
	if from.Score == to.Score {
		view.Ball = between(from.Ball, to.Ball, progress)
	}
	return view
}

func between(a, b protocol.Point, progress float64) geom.Vector {
	return geom.Vector{X: a.X + (b.X-a.X)*progress, Y: a.Y + (b.Y-a.Y)*progress}
}
