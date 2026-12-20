package sim

// maxStride is how far the ball moves between two collision checks. It has
// to stay below the paddle width, or the ball could skip a paddle.
const maxStride = 10

type wall int

const (
	noWall wall = iota
	topWall
	rightWall
	bottomWall
	leftWall
)

// moveBall advances the ball by one tick in small strides and handles every
// collision on the way. It returns the side wall if the ball got that far.
func (g *Game) moveBall() wall {
	for distance := g.Ball.Speed; distance > 0; distance -= maxStride {
		g.Ball.move(min(distance, maxStride))
		if hit := g.bounceOffWall(); hit == leftWall || hit == rightWall {
			return hit
		}
		g.bounceOffPaddle()
	}
	return noWall
}

// bounceOffWall returns the wall the ball has hit, or noWall. Side walls come
// first, they decide points.
func (g *Game) bounceOffWall() wall {
	const maxX, maxY = FieldWidth - BallSize, FieldHeight - BallSize

	switch {
	case g.Ball.Pos.X > maxX:
		g.Ball.Dir.InvertX()
		return rightWall
	case g.Ball.Pos.X < 0:
		g.Ball.Dir.InvertX()
		return leftWall
	case g.Ball.Pos.Y < 0:
		g.Ball.Pos.Y = 0
		g.Ball.Dir.InvertY()
		return topWall
	case g.Ball.Pos.Y > maxY:
		g.Ball.Pos.Y = maxY
		g.Ball.Dir.InvertY()
		return bottomWall
	}
	return noWall
}

// bounceOffPaddle handles the paddle the ball is heading for. The new angle
// is slightly random and the ball gets faster, more so at a higher level.
func (g *Game) bounceOffPaddle() {
	paddle := g.Left
	reached := g.Ball.Pos.X <= paddle.Pos.X+paddle.Width
	if g.Ball.Dir.X > 0 {
		paddle = g.Right
		reached = g.Ball.Pos.X+BallSize >= paddle.Pos.X
	}

	if !reached ||
		g.Ball.Pos.Y+BallSize < paddle.Pos.Y ||
		g.Ball.Pos.Y > paddle.Pos.Y+paddle.Height {
		return
	}
	g.Ball.Dir.InvertX()
	g.Ball.Dir.Randomize(g.rng)
	g.Ball.Speed += hitSpeed(g.Level())
}
