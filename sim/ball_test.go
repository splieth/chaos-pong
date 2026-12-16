package sim

import (
	"math"
	"testing"

	"github.com/splieth/chaos-pong/sim/geom"
	"github.com/stretchr/testify/assert"
)

func TestBallMove(t *testing.T) {
	diagonal := 10 / math.Sqrt(2)
	tests := map[string]struct {
		dir      geom.Vector
		distance float64
		want     geom.Vector
	}{
		"straight":       {geom.Vector{X: 1}, 10, geom.Vector{X: 110, Y: 100}},
		"diagonal":       {geom.Vector{X: 1, Y: 1}, 10, geom.Vector{X: 100 + diagonal, Y: 100 + diagonal}},
		"long direction": {geom.Vector{X: 3, Y: 4}, 5, geom.Vector{X: 103, Y: 104}},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			ball := Ball{Pos: geom.Vector{X: 100, Y: 100}, Dir: tt.dir}

			ball.move(tt.distance)

			assert.InDelta(t, tt.want.X, ball.Pos.X, 1e-10)
			assert.InDelta(t, tt.want.Y, ball.Pos.Y, 1e-10)
			assert.InDelta(t, 1, ball.Dir.Norm(), 1e-10)
		})
	}
}
