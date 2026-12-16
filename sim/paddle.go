package sim

import "github.com/splieth/chaos-pong/sim/geom"

const (
	paddleWidth  = 25
	paddleHeight = 150
	paddleSpeed  = 10
)

// Paddle is what a player deflects the ball with. Pos is its top left corner.
type Paddle struct {
	Pos           geom.Vector
	Width, Height float64
}

func newPaddle(x float64) Paddle {
	return Paddle{Pos: geom.Vector{X: x}, Width: paddleWidth, Height: paddleHeight}
}

// move shifts the paddle by one tick and keeps it on the field. Only the
// sign of m counts, so nobody can send a bigger move to get faster.
func (p *Paddle) move(m Move) {
	switch {
	case m < 0:
		p.Pos.Y -= paddleSpeed
	case m > 0:
		p.Pos.Y += paddleSpeed
	}
	p.Pos.Y = min(max(p.Pos.Y, 0), FieldHeight-p.Height)
}
