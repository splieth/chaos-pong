package game

import (
	"image/color"
	"log"
	"strconv"
	"strings"

	"github.com/golang/freetype/truetype"
	"github.com/hajimehoshi/ebiten/v2"
	"github.com/hajimehoshi/ebiten/v2/ebitenutil"
	"github.com/hajimehoshi/ebiten/v2/examples/resources/fonts"
	"github.com/hajimehoshi/ebiten/v2/text"
	"github.com/splieth/chaos-pong/chaos"
	"github.com/splieth/chaos-pong/game/types"
	"golang.org/x/image/font"
)

const (
	canvasPadding     = 50.0
	scoreCanvasHeight = 50
	paddleWidth       = 25
	paddleHeight      = 150
	player1           = "player1"
	player2           = "player2"

	// serveDelay is the pause after a point in ticks, one second at 60 TPS.
	serveDelay = 60
)

// Game holds the complete state of a Chaos Pong match, including the ball,
// players, canvases, and scores. It implements the ebiten.Game interface.
type Game struct {
	screenWidth  int
	screenHeight int
	ball         *Ball
	ballCanvas   *types.Canvas
	scoreCanvas  *types.Canvas
	score        map[string]int
	scoreFont    font.Face
	started      bool
	player       *Player
	npc          *Player
	mode         chaos.Mode
	serveIn      int // ticks until the ball moves again
}

// NewGame creates a fully initialized game with the given screen dimensions.
// The ball is placed at the center of the play area and both players are
// positioned at their respective sides. An empty mode is not displayed.
func NewGame(screenWidth, screenHeight int, basePath string, mode chaos.Mode) Game {
	ballCanvas := createBallCanvas(screenWidth, screenHeight)
	scoreCanvas := createScoreCanvas(screenWidth, ballCanvas.Height+10+canvasPadding)

	ball := newBall(&ballCanvas, basePath)

	tt, _ := truetype.Parse(fonts.MPlus1pRegular_ttf)
	scoreFont := truetype.NewFace(tt, &truetype.Options{
		Size:    24,
		DPI:     72,
		Hinting: font.HintingFull,
	})

	leftPaddlePos := types.Vector{X: 0, Y: 0}
	rightPaddlePos := types.Vector{X: ballCanvas.Width - paddleWidth, Y: 0}

	leftColor := color.RGBA{R: 255, G: 0, B: 0, A: 255}
	rightColor := color.RGBA{R: 0, G: 255, B: 0, A: 255}

	player := NewPlayer("left", paddleWidth, paddleHeight, leftPaddlePos, leftColor, &ballCanvas)
	npc := NewPlayer("right", paddleWidth, paddleHeight, rightPaddlePos, rightColor, &ballCanvas)

	return Game{
		screenWidth:  screenWidth,
		screenHeight: screenHeight,
		ball:         &ball,
		ballCanvas:   &ballCanvas,
		scoreCanvas:  &scoreCanvas,
		player:       &player,
		npc:          &npc,
		score: map[string]int{
			player1: 0,
			player2: 0,
		},
		scoreFont: scoreFont,
		started:   true,
		mode:      mode,
	}
}

// createBallCanvas builds the main play area canvas, inset from the screen
// edges by canvasPadding on all sides.
func createBallCanvas(screenWidth, screenHeight int) types.Canvas {
	width := float64(screenWidth) - 2*canvasPadding
	height := float64(screenHeight) - 2*canvasPadding - scoreCanvasHeight
	return types.NewCanvas(types.Vector{X: canvasPadding, Y: canvasPadding}, width, height)
}

// createScoreCanvas builds the score display canvas below the play area.
func createScoreCanvas(screenWidth int, yCoordinate float64) types.Canvas {
	width := float64(screenWidth) - 2*canvasPadding
	canvas := types.NewCanvas(types.Vector{X: canvasPadding, Y: yCoordinate}, width, scoreCanvasHeight)
	canvas.Color = color.Black
	return canvas
}

// Update reads the input and advances the game by one tick.
func (g *Game) Update() error {
	handleExit()
	if !g.started {
		return nil
	}
	g.step(getPaddleMoves())
	return nil
}

// step moves the paddles and the ball and updates the score. The paddles
// keep moving while the ball waits for the serve.
func (g *Game) step(left, right types.Vector) {
	g.player.Move(left)
	g.npc.Move(right)
	if g.serveIn > 0 {
		g.serveIn--
		return
	}
	g.handleScores(g.moveBall())
}

// Draw renders the current game state onto the screen.
func (g *Game) Draw(screen *ebiten.Image) {
	g.ballCanvas.Fill()
	g.scoreCanvas.Fill()
	g.drawScores()
	g.drawMode()
	g.ball.Draw()
	g.player.Draw()
	g.npc.Draw()
	g.ballCanvas.Draw(screen)
	g.scoreCanvas.Draw(screen)
}

// Layout returns the logical screen dimensions for ebiten.
func (g *Game) Layout(outsideWidth, outsideHeight int) (int, int) {
	return g.screenWidth, g.screenHeight
}

// handleScores increments the appropriate player's score when the ball
// hits a side wall and resets the ball to center.
func (g *Game) handleScores(wall Wall) {
	switch wall {
	case RightWall:
		g.score[player1]++
		g.reset()
	case LeftWall:
		g.score[player2]++
		g.reset()
	}
}

// drawScores renders the current score text onto the score canvas.
func (g *Game) drawScores() {
	score := strconv.Itoa(g.score[player1]) + ":" + strconv.Itoa(g.score[player2])
	x := int(g.scoreCanvas.Width)/2 - 2*len(score)
	text.Draw(g.scoreCanvas.Image, score, g.scoreFont, x, 25, color.White)
}

// drawMode shows the chaos mode at the left edge of the score canvas.
func (g *Game) drawMode() {
	if g.mode == "" {
		return
	}
	text.Draw(g.scoreCanvas.Image, strings.ToUpper(string(g.mode)), g.scoreFont, 0, 25, modeColor(g.mode))
}

// modeColor gets redder the more damage a mode can do. Unknown modes count
// as dangerous.
func modeColor(mode chaos.Mode) color.Color {
	switch mode {
	case chaos.Simulation:
		return color.RGBA{R: 0, G: 200, B: 0, A: 255}
	case chaos.DryRun:
		return color.RGBA{R: 255, G: 200, B: 0, A: 255}
	default:
		return color.RGBA{R: 255, G: 0, B: 0, A: 255}
	}
}

// reset puts the ball back to the center at its initial speed, where it
// waits for the serve.
func (g *Game) reset() {
	g.serveIn = serveDelay
	g.ball.Pos = g.ballCanvas.Center
	g.ball.Velocity = InitialBallSpeed
}

// LoadImage loads an image file from disk and returns an ebiten image.
// Panics on failure since missing assets are unrecoverable.
func LoadImage(resourcesBasePath, path string) *ebiten.Image {
	image, _, err := ebitenutil.NewImageFromFile(resourcesBasePath + path)
	if err != nil {
		log.Fatal(err)
	}
	return image
}

// StartGame activates the game for the given side. Used by the multiplayer
// client after receiving the start signal from the server.
func (g *Game) StartGame(side string) {
	p := Player{side: side}
	g.player = &p
	g.started = true
}
