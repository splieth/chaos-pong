package sim

import (
	"testing"

	"github.com/splieth/chaos-pong/sim/geom"
	"github.com/stretchr/testify/assert"
)

func TestPaddleMove(t *testing.T) {
	const lowest = FieldHeight - paddleHeight
	tests := map[string]struct {
		from float64
		move Move
		want float64
	}{
		"up":               {100, Up, 90},
		"down":             {100, Down, 110},
		"stay":             {100, Stay, 100},
		"stops at top":     {3, Up, 0},
		"stops at bottom":  {lowest - 3, Down, lowest},
		"no cheating up":   {100, -50, 90},
		"no cheating down": {100, 50, 110},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			paddle := newPaddle(7)
			paddle.Pos.Y = tt.from

			paddle.move(tt.move)

			assert.Equal(t, geom.Vector{X: 7, Y: tt.want}, paddle.Pos)
		})
	}
}
