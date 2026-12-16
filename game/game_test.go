package game

import (
	"image/color"
	"testing"

	"github.com/hajimehoshi/ebiten/v2"
	"github.com/splieth/chaos-pong/chaos"
	"github.com/splieth/chaos-pong/game/types"
	"github.com/stretchr/testify/assert"
)

// newTestGame creates a minimal game for testing without loading assets from disk.
func newTestGame() *Game {
	ballCanvas := types.NewCanvas(types.Vector{X: 0, Y: 0}, 800, 600)
	scoreCanvas := types.NewCanvas(types.Vector{X: 0, Y: 600}, 800, 50)
	scoreCanvas.Color = color.Black

	ballImage := ebiten.NewImage(10, 10)
	ball := Ball{
		Radius:   5,
		Diameter: 10,
		Object: types.Object{
			Pos:      ballCanvas.Center,
			Dir:      types.Vector{X: 1, Y: 1},
			Image:    ballImage,
			Canvas:   &ballCanvas,
			Velocity: InitialBallSpeed,
		},
	}

	leftPos := types.Vector{X: 0, Y: 0}
	rightPos := types.Vector{X: ballCanvas.Width - paddleWidth, Y: 0}

	player := NewPlayer("left", paddleWidth, paddleHeight, leftPos, color.RGBA{R: 255, A: 255}, &ballCanvas)
	npc := NewPlayer("right", paddleWidth, paddleHeight, rightPos, color.RGBA{G: 255, A: 255}, &ballCanvas)

	return &Game{
		screenWidth:  800,
		screenHeight: 650,
		ball:         &ball,
		ballCanvas:   &ballCanvas,
		scoreCanvas:  &scoreCanvas,
		player:       &player,
		npc:          &npc,
		score: map[string]int{
			player1: 0,
			player2: 0,
		},
		started: true,
	}
}

// --- Wall collision tests ---

func TestHandleBallCanvasCollision_TopWall(t *testing.T) {
	// given
	g := newTestGame()
	g.ball.Pos = types.Vector{X: 400, Y: -1}
	g.ball.Dir = types.Vector{X: 1, Y: -1}

	// when
	wall := g.handleBallCanvasCollision()

	// then
	assert.Equal(t, TopWall, wall)
	assert.True(t, g.ball.Dir.Y > 0)
}

func TestHandleBallCanvasCollision_BottomWall(t *testing.T) {
	// given
	g := newTestGame()
	g.ball.Pos = types.Vector{X: 400, Y: 600}
	g.ball.Dir = types.Vector{X: 1, Y: 1}

	// when
	wall := g.handleBallCanvasCollision()

	// then
	assert.Equal(t, BottomWall, wall)
	assert.True(t, g.ball.Dir.Y < 0)
}

func TestHandleBallCanvasCollision_RightWall(t *testing.T) {
	// given
	g := newTestGame()
	g.ball.Pos = types.Vector{X: 800, Y: 300}
	g.ball.Dir = types.Vector{X: 1, Y: 1}

	// when
	wall := g.handleBallCanvasCollision()

	// then
	assert.Equal(t, RightWall, wall)
	assert.True(t, g.ball.Dir.X < 0)
}

func TestHandleBallCanvasCollision_LeftWall(t *testing.T) {
	// given
	g := newTestGame()
	g.ball.Pos = types.Vector{X: -1, Y: 300}
	g.ball.Dir = types.Vector{X: -1, Y: 1}

	// when
	wall := g.handleBallCanvasCollision()

	// then
	assert.Equal(t, LeftWall, wall)
	assert.True(t, g.ball.Dir.X > 0)
}

func TestHandleBallCanvasCollision_NoWall(t *testing.T) {
	// given
	g := newTestGame()
	g.ball.Pos = types.Vector{X: 400, Y: 300}
	g.ball.Dir = types.Vector{X: 1, Y: 1}

	// when
	wall := g.handleBallCanvasCollision()

	// then
	assert.Equal(t, NoWall, wall)
}

// --- Score tests ---

func TestHandleScores_RightWallScoresPlayer1(t *testing.T) {
	// given
	g := newTestGame()

	// when
	g.handleScores(RightWall)

	// then
	assert.Equal(t, 1, g.score[player1])
	assert.Equal(t, 0, g.score[player2])
}

func TestHandleScores_LeftWallScoresPlayer2(t *testing.T) {
	// given
	g := newTestGame()

	// when
	g.handleScores(LeftWall)

	// then
	assert.Equal(t, 0, g.score[player1])
	assert.Equal(t, 1, g.score[player2])
}

func TestHandleScores_TopWallNoScore(t *testing.T) {
	// given
	g := newTestGame()

	// when
	g.handleScores(TopWall)

	// then
	assert.Equal(t, 0, g.score[player1])
	assert.Equal(t, 0, g.score[player2])
}

func TestHandleScores_NoWallNoScore(t *testing.T) {
	// given
	g := newTestGame()

	// when
	g.handleScores(NoWall)

	// then
	assert.Equal(t, 0, g.score[player1])
	assert.Equal(t, 0, g.score[player2])
}

func TestHandleBallCanvasCollision_KeepsBallInside(t *testing.T) {
	for wall, y := range map[Wall]struct{ from, want float64 }{
		TopWall:    {-7, 0},
		BottomWall: {597, 590},
	} {
		g := newTestGame()
		g.ball.Pos = types.Vector{X: 400, Y: y.from}

		assert.Equal(t, wall, g.handleBallCanvasCollision())
		assert.Equal(t, y.want, g.ball.Pos.Y)
	}
}

func TestHandleBallCanvasCollision_SideWallWinsInTheCorner(t *testing.T) {
	g := newTestGame()
	g.ball.Pos = types.Vector{X: -1, Y: -1}
	g.ball.Dir = types.Vector{X: -1, Y: -1}

	assert.Equal(t, LeftWall, g.handleBallCanvasCollision())
}

// --- Paddle collision tests ---

// The paddles are 25x150 at Y 100, their faces are at X 25 and 775.
// The ball is 10x10, its position is the top left corner.
func TestMoveBall_PaddleHits(t *testing.T) {
	left, right := types.Vector{X: -1}, types.Vector{X: 1}
	tests := map[string]struct {
		from     types.Vector
		dir      types.Vector
		velocity float64
		hit      bool
	}{
		"left, center":               {types.Vector{X: 30, Y: 170}, left, 10, true},
		"left, bottom edge of ball":  {types.Vector{X: 30, Y: 91}, left, 10, true},
		"left, top edge of ball":     {types.Vector{X: 30, Y: 249}, left, 10, true},
		"left, just above":           {types.Vector{X: 30, Y: 89}, left, 10, false},
		"left, just below":           {types.Vector{X: 30, Y: 251}, left, 10, false},
		"left, not there yet":        {types.Vector{X: 50, Y: 170}, left, 10, false},
		"left, flying away":          {types.Vector{X: 20, Y: 170}, right, 10, false},
		"left, too fast to overlap":  {types.Vector{X: 100, Y: 170}, left, 200, true},
		"left, paddle moved onto it": {types.Vector{X: 10, Y: 170}, left, 5, true},

		"right, center":              {types.Vector{X: 760, Y: 170}, right, 10, true},
		"right, bottom edge of ball": {types.Vector{X: 760, Y: 91}, right, 10, true},
		"right, top edge of ball":    {types.Vector{X: 760, Y: 249}, right, 10, true},
		"right, just above":          {types.Vector{X: 760, Y: 89}, right, 10, false},
		"right, just below":          {types.Vector{X: 760, Y: 251}, right, 10, false},
		"right, flying away":         {types.Vector{X: 770, Y: 170}, left, 10, false},
		"right, too fast to overlap": {types.Vector{X: 700, Y: 170}, right, 200, true},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			g := newTestGame()
			g.player.paddle.Pos.Y = 100
			g.npc.paddle.Pos.Y = 100
			g.ball.Pos, g.ball.Dir, g.ball.Velocity = tt.from, tt.dir, tt.velocity

			g.moveBall()

			turned := g.ball.Dir.X*tt.dir.X < 0
			assert.Equal(t, tt.hit, turned)
			if tt.hit {
				assert.Equal(t, tt.velocity+1, g.ball.Velocity)
			} else {
				assert.Equal(t, tt.velocity, g.ball.Velocity)
			}
		})
	}
}

func TestMoveBall_DiagonalMissIsAPoint(t *testing.T) {
	// The straight line ends level with the paddle, but passes above it.
	g := newTestGame()
	g.player.paddle.Pos.Y = 200
	g.ball.Pos = types.Vector{X: 125, Y: 0}
	g.ball.Dir = types.Vector{X: -1, Y: 1}
	g.ball.Velocity = 300

	assert.Equal(t, LeftWall, g.moveBall())
}

func TestMoveBall_FastBallBouncesOffTheWallIntoThePaddle(t *testing.T) {
	g := newTestGame()
	g.player.paddle.Pos.Y = 0
	g.ball.Pos = types.Vector{X: 125, Y: 50}
	g.ball.Dir = types.Vector{X: -1, Y: -1}
	g.ball.Velocity = 150

	assert.Equal(t, NoWall, g.moveBall())
	assert.Positive(t, g.ball.Dir.X)
}

func TestStep_FullHeightPaddlesNeverMiss(t *testing.T) {
	for _, velocity := range []float64{10, 26, 100, 1000} {
		g := newTestGame()
		g.player.paddle.Height = g.ballCanvas.Height
		g.npc.paddle.Height = g.ballCanvas.Height
		g.ball.Velocity = velocity

		for range 500 {
			g.step(types.Vector{}, types.Vector{})
		}

		assert.Equal(t, map[string]int{player1: 0, player2: 0}, g.score, "velocity %v", velocity)
	}
}

// --- Serve tests ---

func TestStep_WaitsForServeAfterPoint(t *testing.T) {
	// given
	g := newTestGame()
	g.player.paddle.Pos.Y = 400
	g.ball.Pos = types.Vector{X: 5, Y: 100}
	g.ball.Dir = types.Vector{X: -1}
	g.ball.Velocity = 20

	// when
	g.step(types.Vector{}, types.Vector{})

	// then
	assert.Equal(t, 1, g.score[player2])
	assert.Equal(t, g.ballCanvas.Center, g.ball.Pos)
	assert.EqualValues(t, InitialBallSpeed, g.ball.Velocity)

	// The ball waits while the paddles can move.
	for range serveDelay {
		g.step(down, types.Vector{})
	}
	assert.Equal(t, g.ballCanvas.Center, g.ball.Pos)
	assert.Greater(t, g.player.paddle.Pos.Y, 400.0)
	assert.Equal(t, 1, g.score[player2])

	g.step(types.Vector{}, types.Vector{})
	assert.NotEqual(t, g.ballCanvas.Center, g.ball.Pos)
}

// --- Layout test ---

func TestLayout(t *testing.T) {
	// given
	g := newTestGame()

	// when
	w, h := g.Layout(1920, 1080)

	// then
	assert.Equal(t, 800, w)
	assert.Equal(t, 650, h)
}

// --- StartGame test ---

func TestStartGame(t *testing.T) {
	// given
	g := newTestGame()
	g.started = false

	// when
	g.StartGame("left")

	// then
	assert.True(t, g.started)
	assert.Equal(t, "left", g.player.side)
}

func TestModeColor_UnknownModeLooksLikeLive(t *testing.T) {
	assert.Equal(t, modeColor(chaos.Live), modeColor("yolo"))
	assert.NotEqual(t, modeColor(chaos.Live), modeColor(chaos.Simulation))
	assert.NotEqual(t, modeColor(chaos.Live), modeColor(chaos.DryRun))
}
