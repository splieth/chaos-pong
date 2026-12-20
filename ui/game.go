// Package ui draws a match with Ebiten and reads the keyboard.
package ui

import (
	"context"
	"embed"
	"fmt"
	"image/color"
	_ "image/png" // format of the images

	"github.com/golang/freetype/truetype"
	"github.com/hajimehoshi/ebiten/v2"
	"github.com/hajimehoshi/ebiten/v2/ebitenutil"
	"github.com/hajimehoshi/ebiten/v2/examples/resources/fonts"
	"github.com/hajimehoshi/ebiten/v2/inpututil"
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

// Match is what the window shows. It can be played here or on a server.
type Match interface {
	// Step is called once per tick and returns the latest hits.
	Step(in sim.Input) []match.Hit
	View() match.View
	// Rematch asks for another match once this one is over.
	Rematch()
}

// Game shows a match in a window. It implements ebiten.Game.
type Game struct {
	match       Match
	done        <-chan struct{}
	flash       map[sim.Side]int // ticks left
	justPressed func(ebiten.Key) bool

	field, scoreboard Canvas
	ball, left, right *ebiten.Image
	font, big, body   font.Face
	panel             *panel // nil without chaos
}

// New sets up the window for a match. It only has a panel if the match already
// knows its chaos mode.
func New(match Match) (*Game, error) {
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
		match:       match,
		flash:       map[sim.Side]int{},
		justPressed: inpututil.IsKeyJustPressed,
		field:       NewCanvas(geom.Vector{X: padding, Y: padding}, sim.FieldWidth, sim.FieldHeight),
		scoreboard:  scoreboard,
		ball:        ball,
		left:        paddleImage(sideColor(sim.Left)),
		right:       paddleImage(sideColor(sim.Right)),
		font:        newFace(tt, 24),
		big:         newFace(tt, 40),
		body:        newFace(tt, 16),
	}
	if match.View().Status.Mode != "" {
		game.panel = newPanel(geom.Vector{X: screenWidth, Y: padding}, game.font, game.body)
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
	ebiten.SetTPS(sim.TicksPerSecond)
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

// Update reads the keyboard and advances the match by one tick. Space asks
// for a rematch once the match is over.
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
	for _, hit := range g.match.Step(readInput(ebiten.IsKeyPressed)) {
		g.startFlash(hit)
	}
	if g.justPressed(ebiten.KeySpace) && g.match.View().Over() {
		g.match.Rematch()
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
	if g.match.View().Status.Infrastructure == chaos.Shared {
		g.flash[sim.Left], g.flash[sim.Right] = flashTicks, flashTicks
	}
}

// Draw renders the match onto the screen.
func (g *Game) Draw(screen *ebiten.Image) {
	view := g.match.View()
	g.field.Fill()
	g.drawFlash(sim.Left, 0)
	g.drawFlash(sim.Right, sim.FieldWidth/2)
	drawAt(g.field, g.ball, view.Field.Ball)
	drawAt(g.field, g.left, view.Field.Left)
	drawAt(g.field, g.right, view.Field.Right)
	if view.Over() {
		g.drawReport(view)
	} else {
		g.drawNotice(view.Notice)
	}
	g.field.Draw(screen)

	g.scoreboard.Fill()
	g.drawScore(view.Field.Score)
	g.drawLevel(view.Field.Level)
	g.scoreboard.Draw(screen)

	if g.panel != nil {
		g.panel.draw(screen, view)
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

func (g *Game) drawScore(score sim.Score) {
	s := fmt.Sprintf("%d:%d", score.Left, score.Right)
	x := int(g.scoreboard.Width)/2 - 2*len(s)
	text.Draw(g.scoreboard.Image, s, g.font, x, 25, color.White)
}

// drawLevel shows the level on the right of the scoreboard.
func (g *Game) drawLevel(level int) {
	s := levelText(level)
	x := int(g.scoreboard.Width) - font.MeasureString(g.font, s).Ceil() - 10
	text.Draw(g.scoreboard.Image, s, g.font, x, 25, yellow)
}

// levelText is empty until the level has gone up, so without levels there is
// nothing to see.
func levelText(level int) string {
	if level <= 1 {
		return ""
	}
	return fmt.Sprintf("Level %d", level)
}

// drawNotice writes across the upper part of the field, above the waiting ball.
func (g *Game) drawNotice(notice string) {
	if notice == "" {
		return
	}
	x := (sim.FieldWidth - font.MeasureString(g.font, notice).Ceil()) / 2
	text.Draw(g.field.Image, notice, g.font, x, sim.FieldHeight/3, color.Black)
}

func paddleImage(clr color.Color) *ebiten.Image {
	image := ebiten.NewImage(sim.PaddleWidth, sim.PaddleHeight)
	image.Fill(clr)
	return image
}

func drawAt(canvas Canvas, image *ebiten.Image, pos geom.Vector) {
	opts := &ebiten.DrawImageOptions{}
	opts.GeoM.Translate(pos.X, pos.Y)
	canvas.Image.DrawImage(image, opts)
}
