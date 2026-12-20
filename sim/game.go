// Package sim is the game itself: ball, paddles, collisions and score. It
// knows nothing about windows, keyboards or chaos, so it also runs on a server.
package sim

import (
	"math/rand/v2"

	"github.com/splieth/chaos-pong/sim/geom"
)

// Size of the playing field. The origin is the top left corner.
const (
	FieldWidth  = 1180
	FieldHeight = 570
)

// TicksPerSecond is how often Step has to be called. All speeds depend on it.
const TicksPerSecond = 60

// serveDelay is the pause after a point in ticks.
const serveDelay = TicksPerSecond

// Side is one end of the field and the player defending it.
type Side string

const (
	Left  Side = "left"
	Right Side = "right"
)

// Other returns the opponent.
func (s Side) Other() Side {
	if s == Left {
		return Right
	}
	return Left
}

// Move is what a player wants to do with their paddle.
type Move int

const (
	Up   Move = -1
	Stay Move = 0
	Down Move = 1
)

// Input holds the moves of both players for one tick.
type Input struct {
	Left, Right Move
}

// Events is what happened during one tick.
type Events struct {
	Missed Side // the player who let the ball through, empty if nobody did
}

// Score counts the points of each player.
type Score struct {
	Left, Right int
}

// Game is the complete state of a match.
type Game struct {
	Ball        Ball
	Left, Right Paddle
	Score       Score

	serveIn int // ticks until the ball moves again
	levels  Levels
	rng     *rand.Rand
}

// New starts a match. On the same CPU architecture, the same seed and the same
// inputs always lead to the same match.
func New(seed uint64, levels Levels) *Game {
	return &Game{
		Ball:   newBall(),
		Left:   newPaddle(0),
		Right:  newPaddle(FieldWidth - PaddleWidth),
		rng:    rand.New(rand.NewPCG(seed, 0)),
		levels: levels,
	}
}

// View is what there is to see. All positions are top left corners.
type View struct {
	Ball, Left, Right geom.Vector
	Score             Score
	Level             int
}

// View returns the current positions, the score and the level.
func (g *Game) View() View {
	return View{Ball: g.Ball.Pos, Left: g.Left.Pos, Right: g.Right.Pos, Score: g.Score, Level: g.Level()}
}

// Level starts at 1 and goes up with the points of both players.
func (g *Game) Level() int {
	return g.levels.level(g.Score.Left + g.Score.Right)
}

// Step advances the match by one tick. The paddles keep moving while the
// ball waits for the serve.
func (g *Game) Step(in Input) Events {
	g.Left.move(in.Left)
	g.Right.move(in.Right)
	if g.serveIn > 0 {
		g.serveIn--
		return Events{}
	}

	switch g.moveBall() {
	case leftWall:
		g.Score.Right++
		g.serve()
		return Events{Missed: Left}
	case rightWall:
		g.Score.Left++
		g.serve()
		return Events{Missed: Right}
	}
	return Events{}
}

// serve puts the ball back to the center at the speed of the level, where it
// waits for a moment.
func (g *Game) serve() {
	g.serveIn = serveDelay
	g.Ball.Pos = center
	g.Ball.Speed = serveSpeed(g.Level())
}

var center = geom.Vector{X: FieldWidth / 2, Y: FieldHeight / 2}
