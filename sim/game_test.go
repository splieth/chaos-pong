package sim

import (
	"testing"

	"github.com/splieth/chaos-pong/sim/geom"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	leftFace  = PaddleWidth
	rightFace = FieldWidth - PaddleWidth - BallSize // ball position when it touches
)

// --- Walls ---

func TestBounceOffWall(t *testing.T) {
	const maxX, maxY = FieldWidth - BallSize, FieldHeight - BallSize
	tests := map[string]struct {
		pos, dir geom.Vector
		want     wall
		wantY    float64
		wantDir  geom.Vector
	}{
		"top":    {geom.Vector{X: 400, Y: -7}, geom.Vector{X: 1, Y: -1}, topWall, 0, geom.Vector{X: 1, Y: 1}},
		"bottom": {geom.Vector{X: 400, Y: maxY + 7}, geom.Vector{X: 1, Y: 1}, bottomWall, maxY, geom.Vector{X: 1, Y: -1}},
		"right":  {geom.Vector{X: maxX + 1, Y: 300}, geom.Vector{X: 1, Y: 1}, rightWall, 300, geom.Vector{X: -1, Y: 1}},
		"left":   {geom.Vector{X: -1, Y: 300}, geom.Vector{X: -1, Y: 1}, leftWall, 300, geom.Vector{X: 1, Y: 1}},
		"corner": {geom.Vector{X: -1, Y: -1}, geom.Vector{X: -1, Y: -1}, leftWall, -1, geom.Vector{X: 1, Y: -1}},
		"none":   {geom.Vector{X: 400, Y: 300}, geom.Vector{X: 1, Y: 1}, noWall, 300, geom.Vector{X: 1, Y: 1}},

		// Touching a wall is fine.
		"at top left":     {geom.Vector{}, geom.Vector{X: -1, Y: -1}, noWall, 0, geom.Vector{X: -1, Y: -1}},
		"at bottom right": {geom.Vector{X: maxX, Y: maxY}, geom.Vector{X: 1, Y: 1}, noWall, maxY, geom.Vector{X: 1, Y: 1}},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			g := New(1, Levels{})
			g.Ball.Pos, g.Ball.Dir = tt.pos, tt.dir

			assert.Equal(t, tt.want, g.bounceOffWall())
			assert.Equal(t, tt.wantY, g.Ball.Pos.Y)
			assert.Equal(t, tt.wantDir, g.Ball.Dir)
		})
	}
}

// --- Paddles ---

func TestMoveBall_PaddleHits(t *testing.T) {
	// Both paddles cover Y 100 to 250.
	const above, below = 100 - BallSize, 250
	left, right := geom.Vector{X: -1}, geom.Vector{X: 1}
	tests := map[string]struct {
		from  geom.Vector
		dir   geom.Vector
		speed float64
		hit   bool
	}{
		"left, center":               {geom.Vector{X: leftFace + 5, Y: 170}, left, 10, true},
		"left, bottom edge of ball":  {geom.Vector{X: leftFace + 5, Y: above + 1}, left, 10, true},
		"left, top edge of ball":     {geom.Vector{X: leftFace + 5, Y: below - 1}, left, 10, true},
		"left, only just there":      {geom.Vector{X: leftFace + 10, Y: 170}, left, 10, true},
		"left, touching from above":  {geom.Vector{X: leftFace + 5, Y: above}, left, 10, true},
		"left, touching from below":  {geom.Vector{X: leftFace + 5, Y: below}, left, 10, true},
		"left, just above":           {geom.Vector{X: leftFace + 5, Y: above - 1}, left, 10, false},
		"left, just below":           {geom.Vector{X: leftFace + 5, Y: below + 1}, left, 10, false},
		"left, not there yet":        {geom.Vector{X: leftFace + 25, Y: 170}, left, 10, false},
		"left, flying away":          {geom.Vector{X: leftFace - 5, Y: 170}, right, 10, false},
		"left, too fast to overlap":  {geom.Vector{X: leftFace + 75, Y: 170}, left, 200, true},
		"left, paddle moved onto it": {geom.Vector{X: leftFace - 15, Y: 170}, left, 5, true},

		"right, center":              {geom.Vector{X: rightFace - 5, Y: 170}, right, 10, true},
		"right, bottom edge of ball": {geom.Vector{X: rightFace - 5, Y: above + 1}, right, 10, true},
		"right, top edge of ball":    {geom.Vector{X: rightFace - 5, Y: below - 1}, right, 10, true},
		"right, only just there":     {geom.Vector{X: rightFace - 10, Y: 170}, right, 10, true},
		"right, touching from above": {geom.Vector{X: rightFace - 5, Y: above}, right, 10, true},
		"right, touching from below": {geom.Vector{X: rightFace - 5, Y: below}, right, 10, true},
		"right, just above":          {geom.Vector{X: rightFace - 5, Y: above - 1}, right, 10, false},
		"right, just below":          {geom.Vector{X: rightFace - 5, Y: below + 1}, right, 10, false},
		"right, flying away":         {geom.Vector{X: rightFace + 5, Y: 170}, left, 10, false},
		"right, too fast to overlap": {geom.Vector{X: rightFace - 75, Y: 170}, right, 200, true},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			g := New(1, Levels{})
			g.Left.Pos.Y, g.Right.Pos.Y = 100, 100
			g.Ball = Ball{Pos: tt.from, Dir: tt.dir, Speed: tt.speed}

			g.moveBall()

			assert.Equal(t, tt.hit, g.Ball.Dir.X*tt.dir.X < 0)
			if tt.hit {
				assert.Equal(t, tt.speed+1, g.Ball.Speed)
			} else {
				assert.Equal(t, tt.speed, g.Ball.Speed)
			}
		})
	}
}

func TestMoveBall_DiagonalMissIsAPoint(t *testing.T) {
	// The straight line ends level with the paddle, but passes above it.
	g := New(1, Levels{})
	g.Left.Pos.Y = 200
	g.Ball = Ball{Pos: geom.Vector{X: 125, Y: 0}, Dir: geom.Vector{X: -1, Y: 1}, Speed: 300}

	assert.Equal(t, leftWall, g.moveBall())
}

func TestMoveBall_FastBallBouncesOffTheWallIntoThePaddle(t *testing.T) {
	g := New(1, Levels{})
	g.Ball = Ball{Pos: geom.Vector{X: 125, Y: 50}, Dir: geom.Vector{X: -1, Y: -1}, Speed: 150}

	assert.Equal(t, noWall, g.moveBall())
	assert.Positive(t, g.Ball.Dir.X)
}

func TestStep_FullHeightPaddlesNeverMiss(t *testing.T) {
	for _, speed := range []float64{10, 26, 100, 1000} {
		for seed := range uint64(5) {
			g := New(seed, Levels{})
			g.Left.Height, g.Right.Height = FieldHeight, FieldHeight
			g.Ball.Speed = speed

			for range 500 {
				g.Step(Input{})
			}

			assert.Equal(t, Score{}, g.Score, "speed %v, seed %d", speed, seed)
		}
	}
}

// --- Points and serve ---

func TestNew(t *testing.T) {
	g := New(1, Levels{})

	assert.Equal(t, View{
		Ball:  geom.Vector{X: 590, Y: 285},
		Left:  geom.Vector{X: 0, Y: 0},
		Right: geom.Vector{X: 1155, Y: 0},
		Level: 1,
	}, g.View())
}

func TestStep_MissGivesTheOtherSideAPoint(t *testing.T) {
	tests := map[Side]struct {
		ball Ball
		want Score
	}{
		Left:  {Ball{Pos: geom.Vector{X: 5, Y: 400}, Dir: geom.Vector{X: -1}, Speed: 20}, Score{Right: 1}},
		Right: {Ball{Pos: geom.Vector{X: FieldWidth - BallSize - 5, Y: 400}, Dir: geom.Vector{X: 1}, Speed: 20}, Score{Left: 1}},
	}
	for side, tt := range tests {
		t.Run(string(side), func(t *testing.T) {
			g := New(1, Levels{})
			g.Ball = tt.ball

			assert.Equal(t, Events{Missed: side}, g.Step(Input{}))
			assert.Equal(t, tt.want, g.Score)
			assert.Equal(t, center, g.Ball.Pos)
			assert.EqualValues(t, initialBallSpeed, g.Ball.Speed)

			// The ball waits and nothing counts twice, but the paddles move.
			for range serveDelay {
				assert.Equal(t, Events{}, g.Step(Input{Left: Down}))
			}
			assert.Equal(t, center, g.Ball.Pos)
			assert.Positive(t, g.Left.Pos.Y)
			assert.Equal(t, tt.want, g.Score)

			// The serve goes to the player who got the point.
			g.Step(Input{})
			assert.NotEqual(t, center, g.Ball.Pos)
			assert.Equal(t, side == Left, g.Ball.Pos.X > center.X)
		})
	}
}

func TestStep_NoEventsWhileTheBallIsInPlay(t *testing.T) {
	assert.Equal(t, Events{}, New(1, Levels{}).Step(Input{}))
}

func TestStep_MovesEachPaddleOnItsOwn(t *testing.T) {
	g := New(1, Levels{})
	g.Left.Pos.Y, g.Right.Pos.Y = 100, 100

	g.Step(Input{Left: Up, Right: Down})

	assert.Equal(t, 90.0, g.Left.Pos.Y)
	assert.Equal(t, 110.0, g.Right.Pos.Y)
}

// --- Whole matches ---

// follow moves a paddle towards the ball.
func follow(p Paddle, b Ball) Move {
	if b.Pos.Y < p.Pos.Y+p.Height/2 {
		return Up
	}
	return Down
}

// play runs a match in which both paddles follow the ball, so there are
// plenty of random bounces.
func play(seed uint64) *Game {
	g := New(seed, Levels{})
	for range 3000 {
		g.Step(Input{Left: follow(g.Left, g.Ball), Right: follow(g.Right, g.Ball)})
	}
	return g
}

func TestStep_EveryMissIsOnePoint(t *testing.T) {
	for _, levels := range []Levels{{}, DefaultLevels, {Max: 10, Points: 1}} {
		everyMissIsOnePoint(t, levels)
	}
}

func everyMissIsOnePoint(t *testing.T, levels Levels) {
	for seed := range uint64(20) {
		g := New(seed, levels)
		var want Score
		for tick := range 5000 {
			// Only the right player does anything, so both of them score.
			switch g.Step(Input{Right: follow(g.Right, g.Ball)}).Missed {
			case Left:
				want.Right++
			case Right:
				want.Left++
			}

			pos := g.Ball.Pos
			onField := pos.X >= 0 && pos.X <= FieldWidth-BallSize && pos.Y >= 0 && pos.Y <= FieldHeight-BallSize
			require.True(t, onField, "%v, seed %d, tick %d: ball at %v", levels, seed, tick, pos)
			require.Equal(t, want, g.Score, "%v, seed %d, tick %d", levels, seed, tick)
		}
		assert.Positive(t, want.Right, "%v, seed %d", levels, seed)
	}
}

func TestStep_SameSeedSameMatch(t *testing.T) {
	assert.Equal(t, play(42), play(42))
	assert.NotEqual(t, play(42).Ball, play(43).Ball)
}

func TestSide_Other(t *testing.T) {
	assert.Equal(t, Right, Left.Other())
	assert.Equal(t, Left, Right.Other())
}
