package sim

import "github.com/splieth/chaos-pong/sim/geom"

// BallSize is the width and height of the ball.
const BallSize = 26

// initialBallSpeed is the speed at the first serve. Every paddle hit adds one,
// higher levels add more.
const initialBallSpeed = 10

// Ball is a square as far as collisions are concerned. Pos is its top left
// corner.
type Ball struct {
	Pos, Dir geom.Vector
	Speed    float64 // distance per tick
}

func newBall() Ball {
	return Ball{Pos: center, Dir: geom.Vector{X: 1, Y: 1}, Speed: initialBallSpeed}
}

// move advances the ball by distance along its direction.
func (b *Ball) move(distance float64) {
	b.Dir.Normalize()
	offset := b.Dir
	offset.Multiply(distance)
	b.Pos.Add(offset)
}
