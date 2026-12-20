package multiplayer

import (
	"testing"

	"github.com/splieth/chaos-pong/protocol"
	"github.com/splieth/chaos-pong/sim"
	"github.com/splieth/chaos-pong/sim/geom"
	"github.com/stretchr/testify/assert"
)

// at is a state in which everything moves by one per tick.
func at(tick uint64) protocol.State {
	pos := protocol.Point{X: float64(tick), Y: float64(tick)}
	return protocol.State{Tick: tick, Ball: pos, Left: pos, Right: pos}
}

func TestPlayback_IsSmooth(t *testing.T) {
	tests := map[string]struct {
		interval uint64
		late     func(tick uint64) uint64 // extra delay in ticks
	}{
		"60 per second":          {1, func(uint64) uint64 { return 0 }},
		"20 per second":          {3, func(uint64) uint64 { return 0 }},
		"10 per second":          {6, func(uint64) uint64 { return 0 }},
		"60 per second, shaky":   {1, func(tick uint64) uint64 { return tick % 3 }},
		"20 per second, shaky":   {3, func(tick uint64) uint64 { return tick / 3 % 3 }},
		"60 per second, hiccups": {1, func(tick uint64) uint64 { return map[bool]uint64{true: 2}[tick%50 == 0] }},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			arrivals := map[uint64][]protocol.State{}
			arrived := uint64(0)
			for tick := tt.interval; tick < 1000; tick += tt.interval {
				arrived = max(arrived, tick+tt.late(tick)) // TCP keeps the order
				arrivals[arrived] = append(arrivals[arrived], at(tick))
			}

			var p playback
			before := 0.0
			for now := range uint64(1000) {
				for _, state := range arrivals[now] {
					p.add(state)
				}
				p.advance()
				x := p.view().Ball.X
				if now > 100 {
					assert.InDelta(t, 1, x-before, 0.5, "tick %d", now)
					assert.Less(t, float64(now)-x, 15.0, "it has to stay close to the server")
				}
				before = x
			}
		})
	}
}

func TestPlayback_BetweenTwoStates(t *testing.T) {
	a, b := at(10), at(20)

	p := playback{states: []protocol.State{a, b}, now: 15}
	assert.Equal(t, geom.Vector{X: 15, Y: 15}, p.view().Ball)
	assert.Equal(t, geom.Vector{X: 15, Y: 15}, p.view().Left)

	b.Score.Right = 1
	p = playback{states: []protocol.State{a, b}, now: 19}
	assert.Equal(t, geom.Vector{X: 10, Y: 10}, p.view().Ball, "no flight back to the center")
	assert.Equal(t, geom.Vector{X: 19, Y: 19}, p.view().Right)
	assert.Equal(t, sim.Score{}, p.view().Score)

	p.now = 20
	assert.Equal(t, geom.Vector{X: 20, Y: 20}, p.view().Ball)
	assert.Equal(t, sim.Score{Right: 1}, p.view().Score)
}

func TestPlayback_Level(t *testing.T) {
	a, b := at(10), at(20)
	a.Level, b.Level = 1, 2

	p := playback{states: []protocol.State{a, b}, now: 15}
	assert.Equal(t, 1, p.view().Level)

	p.now = 20
	assert.Equal(t, 2, p.view().Level)
}

func TestPlayback_StopsAtTheLatestState(t *testing.T) {
	var p playback
	p.advance()
	assert.Equal(t, sim.New(0, sim.Levels{}).View(), p.view(), "nothing arrived yet")

	p.add(at(1))
	p.advance()
	assert.Equal(t, 1.0, p.view().Ball.X)

	p.add(at(2))
	for range 100 {
		p.advance()
	}
	assert.Equal(t, 2.0, p.view().Ball.X)
}

func TestPlayback_SkipsAhead(t *testing.T) {
	var p playback
	for tick := range uint64(10_000) {
		p.add(at(tick))
	}
	assert.LessOrEqual(t, len(p.states), maxStates)

	p.advance()

	assert.InDelta(t, 10_000, p.view().Ball.X, 10)
}

func TestPlayback_IgnoresOldStates(t *testing.T) {
	var p playback
	p.add(at(5))
	p.add(at(5))
	p.add(at(3))
	assert.Len(t, p.states, 1)
}

func TestPlayback_CatchUp(t *testing.T) {
	var p playback
	p.catchUp() // nothing to show yet
	assert.Equal(t, sim.New(0, sim.Levels{}).View(), p.view())

	for tick := uint64(1); tick <= 10; tick++ {
		p.add(at(tick))
		p.advance()
	}
	assert.Less(t, p.view().Ball.X, 10.0, "a moment late")

	p.catchUp()
	assert.Equal(t, geom.Vector{X: 10, Y: 10}, p.view().Ball)
	p.advance()
	assert.Equal(t, geom.Vector{X: 10, Y: 10}, p.view().Ball, "it stays there")
}
