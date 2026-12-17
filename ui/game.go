// Package ui draws a match with Ebiten and reads the keyboard.
package ui

import (
	"context"
	"embed"
	"fmt"
	"image/color"
	_ "image/png" // format of the images
	"log"

	"github.com/golang/freetype/truetype"
	"github.com/hajimehoshi/ebiten/v2"
	"github.com/hajimehoshi/ebiten/v2/ebitenutil"
	"github.com/hajimehoshi/ebiten/v2/examples/resources/fonts"
	"github.com/hajimehoshi/ebiten/v2/text"
	"github.com/hajimehoshi/ebiten/v2/vector"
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

	flashTicks = 45 // how long a hit lights up the field
)

var (
	red    = color.RGBA{R: 255, A: 255}
	green  = color.RGBA{G: 255, A: 255}
	yellow = color.RGBA{R: 255, G: 200, A: 255}
)

//go:embed resources/ball.png
var images embed.FS

// Game shows a match in a window. It implements ebiten.Game.
type Game struct {
	match *match.Match
	done  <-chan struct{}
	flash map[sim.Side]int // ticks left

	field, scoreboard Canvas
	ball, left, right *ebiten.Image
	font              font.Face
	panel             *panel // nil without chaos
}

// New sets up the window for a match.
func New(match *match.Match) (*Game, error) {
	ball, _, err := ebitenutil.NewImageFromFileSystem(images, "resources/ball.png")
	if err != nil {
		return nil, fmt.Errorf("loading ball image: %w", err)
	}
	tt, err := truetype.Parse(fonts.MPlus1pRegular_ttf)
	if err != nil {
		return nil, fmt.Errorf("loading font: %w", err)
	}

	scoreboard := NewCanvas(geom.Vector{X: padding, Y: padding + sim.FieldHeight + 10}, sim.FieldWidth, scoreHeight)
	scoreboard.Color = color.Black

	game := &Game{
		match:      match,
		flash:      map[sim.Side]int{},
		field:      NewCanvas(geom.Vector{X: padding, Y: padding}, sim.FieldWidth, sim.FieldHeight),
		scoreboard: scoreboard,
		ball:       ball,
		left:       paddleImage(match.Game.Left, sideColor(sim.Left)),
		right:      paddleImage(match.Game.Right, sideColor(sim.Right)),
		font:       newFace(tt, 24),
	}
	if match.Status().Mode != "" {
		game.panel = newPanel(geom.Vector{X: screenWidth, Y: padding}, game.font, newFace(tt, 16))
	}
	return game, nil
}

func newFace(tt *truetype.Font, size float64) font.Face {
	return truetype.NewFace(tt, &truetype.Options{Size: size, DPI: 72, Hinting: font.HintingFull})
}

// Run opens the window and blocks until it is closed or ctx is done.
func (g *Game) Run(ctx context.Context) error {
	g.done = ctx.Done()
	width, height := g.Layout(0, 0)
	if monitor := ebiten.Monitor(); monitor != nil {
		monitorWidth, monitorHeight := monitor.Size()
		width, height = fitWindow(width, height, monitorWidth, monitorHeight)
	}
	ebiten.SetWindowSize(width, height)
	ebiten.SetWindowResizingMode(ebiten.WindowResizingModeEnabled)
	ebiten.SetWindowTitle("Chaos Pong!")
	return ebiten.RunGame(g)
}

// fitWindow shrinks a window that would cover more than 90% of the monitor. It
// keeps the aspect ratio.
func fitWindow(width, height, monitorWidth, monitorHeight int) (int, int) {
	scale := min(1, 0.9*float64(monitorWidth)/float64(width), 0.9*float64(monitorHeight)/float64(height))
	if scale <= 0 {
		return width, height
	}
	return int(float64(width) * scale), int(float64(height) * scale)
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
	for side := range g.flash {
		g.flash[side] = max(0, g.flash[side]-1)
	}
	for _, hit := range g.match.Step(readInput()) {
		log.Println(hit)
		g.startFlash(hit)
	}
	return nil
}

// startFlash lights up the side that lost a resource. A shared stage belongs to
// both sides.
func (g *Game) startFlash(hit match.Hit) {
	if !hit.Result.Success || hit.Repeated {
		return
	}
	g.flash[hit.Player] = flashTicks
	if g.match.Status().Infrastructure == chaos.Shared {
		g.flash[sim.Left], g.flash[sim.Right] = flashTicks, flashTicks
	}
}

// Draw renders the match onto the screen.
func (g *Game) Draw(screen *ebiten.Image) {
	g.field.Fill()
	g.drawFlash(sim.Left, 0)
	g.drawFlash(sim.Right, sim.FieldWidth/2)
	drawAt(g.field, g.ball, g.match.Game.Ball.Pos)
	drawAt(g.field, g.left, g.match.Game.Left.Pos)
	drawAt(g.field, g.right, g.match.Game.Right.Pos)
	g.field.Draw(screen)

	g.scoreboard.Fill()
	g.drawScore()
	g.scoreboard.Draw(screen)

	if g.panel != nil {
		g.panel.draw(screen, g.match)
	}
}

// Layout returns the logical screen size. Ebiten scales it to the window.
func (g *Game) Layout(_, _ int) (int, int) {
	if g.panel == nil {
		return screenWidth, screenHeight
	}
	return screenWidth + panelWidth + padding, screenHeight
}

// drawFlash fades out over time. It sits behind the ball, so the game stays
// playable.
func (g *Game) drawFlash(side sim.Side, x float32) {
	if g.flash[side] == 0 {
		return
	}
	clr := color.NRGBA{R: 255, G: 60, A: uint8(160 * g.flash[side] / flashTicks)}
	vector.FillRect(g.field.Image, x, 0, sim.FieldWidth/2, sim.FieldHeight, clr, false)
}

func (g *Game) drawScore() {
	score := fmt.Sprintf("%d:%d", g.match.Game.Score.Left, g.match.Game.Score.Right)
	x := int(g.scoreboard.Width)/2 - 2*len(score)
	text.Draw(g.scoreboard.Image, score, g.font, x, 25, color.White)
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
