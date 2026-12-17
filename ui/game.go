// Package ui draws a match with Ebiten and reads the keyboard.
package ui

import (
	"context"
	"fmt"
	"image/color"
	"log"
	"strings"

	"github.com/golang/freetype/truetype"
	"github.com/hajimehoshi/ebiten/v2"
	"github.com/hajimehoshi/ebiten/v2/ebitenutil"
	"github.com/hajimehoshi/ebiten/v2/examples/resources/fonts"
	"github.com/hajimehoshi/ebiten/v2/text"
	"github.com/splieth/chaos-pong/chaos"
	"github.com/splieth/chaos-pong/match"
	"github.com/splieth/chaos-pong/sim"
	"github.com/splieth/chaos-pong/sim/geom"
	"golang.org/x/image/font"
)

const (
	padding     = 50
	scoreHeight = 50

	screenWidth  = sim.FieldWidth + 2*padding
	screenHeight = sim.FieldHeight + 2*padding + scoreHeight
)

var (
	red    = color.RGBA{R: 255, A: 255}
	green  = color.RGBA{G: 255, A: 255}
	yellow = color.RGBA{R: 255, G: 200, A: 255}
)

// Game shows a match in a window. It implements ebiten.Game.
type Game struct {
	match *match.Match
	mode  chaos.Mode
	done  <-chan struct{}

	field, scoreboard Canvas
	ball, left, right *ebiten.Image
	font              font.Face
}

// New sets up the window for a match. Images are loaded from basePath. An empty
// mode is not displayed.
func New(basePath string, match *match.Match, mode chaos.Mode) (*Game, error) {
	ball, _, err := ebitenutil.NewImageFromFile(basePath + "/resources/ball.png")
	if err != nil {
		return nil, fmt.Errorf("loading ball image: %w", err)
	}
	tt, err := truetype.Parse(fonts.MPlus1pRegular_ttf)
	if err != nil {
		return nil, fmt.Errorf("loading font: %w", err)
	}

	scoreboard := NewCanvas(geom.Vector{X: padding, Y: padding + sim.FieldHeight + 10}, sim.FieldWidth, scoreHeight)
	scoreboard.Color = color.Black

	return &Game{
		match:      match,
		mode:       mode,
		field:      NewCanvas(geom.Vector{X: padding, Y: padding}, sim.FieldWidth, sim.FieldHeight),
		scoreboard: scoreboard,
		ball:       ball,
		left:       paddleImage(match.Game.Left, red),
		right:      paddleImage(match.Game.Right, green),
		font: truetype.NewFace(tt, &truetype.Options{
			Size:    24,
			DPI:     72,
			Hinting: font.HintingFull,
		}),
	}, nil
}

// Run opens the window and blocks until it is closed or ctx is done.
func (g *Game) Run(ctx context.Context) error {
	g.done = ctx.Done()
	ebiten.SetWindowSize(screenWidth, screenHeight)
	ebiten.SetWindowTitle("Chaos Pong!")
	return ebiten.RunGame(g)
}

// Update reads the keyboard and advances the match by one tick.
func (g *Game) Update() error {
	select {
	case <-g.done:
		return ebiten.Termination
	default:
	}
	if ebiten.IsKeyPressed(ebiten.KeyEscape) {
		return ebiten.Termination
	}
	for _, hit := range g.match.Step(readInput()) {
		log.Println(hit)
	}
	return nil
}

// Draw renders the match onto the screen.
func (g *Game) Draw(screen *ebiten.Image) {
	g.field.Fill()
	drawAt(g.field, g.ball, g.match.Game.Ball.Pos)
	drawAt(g.field, g.left, g.match.Game.Left.Pos)
	drawAt(g.field, g.right, g.match.Game.Right.Pos)
	g.field.Draw(screen)

	g.scoreboard.Fill()
	g.drawScore()
	g.drawMode()
	g.scoreboard.Draw(screen)
}

// Layout returns the logical screen size. Ebiten scales it to the window.
func (g *Game) Layout(_, _ int) (int, int) {
	return screenWidth, screenHeight
}

func (g *Game) drawScore() {
	score := fmt.Sprintf("%d:%d", g.match.Game.Score.Left, g.match.Game.Score.Right)
	x := int(g.scoreboard.Width)/2 - 2*len(score)
	text.Draw(g.scoreboard.Image, score, g.font, x, 25, color.White)
}

// drawMode shows the chaos mode at the left edge of the scoreboard.
func (g *Game) drawMode() {
	if g.mode == "" {
		return
	}
	text.Draw(g.scoreboard.Image, strings.ToUpper(string(g.mode)), g.font, 0, 25, modeColor(g.mode))
}

// modeColor gets redder the more damage a mode can do. Unknown modes count
// as dangerous.
func modeColor(mode chaos.Mode) color.Color {
	switch mode {
	case chaos.Simulation:
		return color.RGBA{G: 200, A: 255}
	case chaos.DryRun:
		return yellow
	default:
		return red
	}
}

func paddleImage(paddle sim.Paddle, clr color.Color) *ebiten.Image {
	image := ebiten.NewImage(int(paddle.Width), int(paddle.Height))
	image.Fill(clr)
	return image
}

func drawAt(canvas Canvas, image *ebiten.Image, pos geom.Vector) {
	opts := &ebiten.DrawImageOptions{}
	opts.GeoM.Translate(pos.X, pos.Y)
	canvas.Image.DrawImage(image, opts)
}
