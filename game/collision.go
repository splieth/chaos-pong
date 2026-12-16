package game

// maxStride is how far the ball moves between two collision checks. It has
// to stay below the paddle width, or the ball could skip a paddle.
const maxStride = 10

// Wall represents which wall the ball has collided with.
type Wall int

const (
	TopWall Wall = iota
	RightWall
	BottomWall
	LeftWall
	NoWall
)

// moveBall advances the ball by one tick in small strides and handles every
// collision on the way. It returns the side wall if the ball got that far.
func (g *Game) moveBall() Wall {
	for distance := g.ball.Velocity; distance > 0; distance -= maxStride {
		g.ball.Move(min(distance, maxStride))
		if wall := g.handleBallCanvasCollision(); wall == LeftWall || wall == RightWall {
			return wall
		}
		g.handleBallPaddleCollision()
	}
	return NoWall
}

// handleBallCanvasCollision bounces the ball off the wall it has hit and
// returns that wall, or NoWall. Side walls come first, they decide points.
func (g *Game) handleBallCanvasCollision() Wall {
	bounds := g.ball.Canvas.Image.Bounds()
	maxX := float64(bounds.Dx() - g.ball.Diameter)
	maxY := float64(bounds.Dy() - g.ball.Diameter)

	switch {
	case g.ball.Pos.X > maxX:
		g.ball.Dir.InvertX()
		return RightWall
	case g.ball.Pos.X < 0:
		g.ball.Dir.InvertX()
		return LeftWall
	case g.ball.Pos.Y < 0:
		g.ball.Pos.Y = 0
		g.ball.Dir.InvertY()
		return TopWall
	case g.ball.Pos.Y > maxY:
		g.ball.Pos.Y = maxY
		g.ball.Dir.InvertY()
		return BottomWall
	}
	return NoWall
}

// handleBallPaddleCollision bounces the ball off the paddle it is heading
// for. The new angle is slightly random and the ball gets faster.
func (g *Game) handleBallPaddleCollision() {
	diameter := float64(g.ball.Diameter)

	paddle := g.player.paddle
	reached := g.ball.Pos.X <= paddle.Pos.X+paddle.Width
	if g.ball.Dir.X > 0 {
		paddle = g.npc.paddle
		reached = g.ball.Pos.X+diameter >= paddle.Pos.X
	}

	if !reached ||
		g.ball.Pos.Y+diameter < paddle.Pos.Y ||
		g.ball.Pos.Y > paddle.Pos.Y+paddle.Height {
		return
	}
	g.ball.Dir.InvertX()
	g.ball.Dir.Randomize()
	g.ball.Velocity++
}
