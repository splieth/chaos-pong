package ui

import (
	"fmt"
	"image/color"
	"slices"
	"strings"

	"github.com/hajimehoshi/ebiten/v2"
	"github.com/hajimehoshi/ebiten/v2/text"
	"github.com/hajimehoshi/ebiten/v2/vector"
	"github.com/splieth/chaos-pong/chaos"
	"github.com/splieth/chaos-pong/match"
	"github.com/splieth/chaos-pong/sim"
	"github.com/splieth/chaos-pong/sim/geom"
	"golang.org/x/image/font"
	"golang.org/x/image/math/fixed"
)

const (
	panelWidth  = 380
	panelMargin = 16
	lineHeight  = 22
	barHeight   = 14

	visibleHits = 6
)

var (
	darkGray   = color.RGBA{R: 30, G: 30, B: 30, A: 255}
	gray       = color.RGBA{R: 150, G: 150, B: 150, A: 255}
	mutedGreen = color.RGBA{G: 200, A: 255}
)

// panel shows the chaos next to the field. It has no state of its own, so a new
// match starts with an empty one.
type panel struct {
	canvas      Canvas
	title, body font.Face
	y           int // where the next line goes
}

func newPanel(pos geom.Vector, title, body font.Face) *panel {
	canvas := NewCanvas(pos, panelWidth, sim.FieldHeight)
	canvas.Color = darkGray
	return &panel{canvas: canvas, title: title, body: body}
}

func (p *panel) draw(screen *ebiten.Image, view match.View) {
	p.canvas.Fill()
	p.y = panelMargin

	mode := view.Status.Mode
	p.y += lineHeight / 2
	p.line(p.title, modeColor(mode), strings.ToUpper(string(mode)))
	p.y += lineHeight / 2

	for _, g := range gauges(view) {
		p.line(p.body, g.color, g.name)
		if health, known := g.resources.Health(); known {
			p.bar(health)
		}
		for _, text := range g.text {
			p.line(p.body, color.White, text)
		}
		p.y += lineHeight / 2
	}

	hits := view.Hits
	for _, hit := range slices.Backward(hits[max(0, len(hits)-visibleHits):]) {
		what, detail := describe(hit)
		clr := color.Color(color.White)
		if !hit.Result.Success {
			clr = yellow
		}
		name := sideName(hit.Player) + "  "
		text.Draw(p.canvas.Image, name, p.body, panelMargin, p.y+lineHeight-6, sideColor(hit.Player))
		p.lineAt(panelMargin+font.MeasureString(p.body, name).Ceil(), p.body, clr, what)
		p.line(p.body, gray, detail)
		p.y += 4
	}
	p.canvas.Draw(screen)
}

// line writes one line and moves on to the next.
func (p *panel) line(face font.Face, clr color.Color, s string) {
	p.lineAt(panelMargin, face, clr, s)
}

func (p *panel) lineAt(x int, face font.Face, clr color.Color, s string) {
	p.y += lineHeight
	text.Draw(p.canvas.Image, shorten(face, s, panelWidth-panelMargin-x), face, x, p.y-6, clr)
}

func (p *panel) bar(health float64) {
	const width = panelWidth - 2*panelMargin
	y := float32(p.y + 4)
	vector.FillRect(p.canvas.Image, panelMargin, y, width, barHeight, color.Black, false)
	vector.FillRect(p.canvas.Image, panelMargin, y, float32(width*health), barHeight, healthColor(health), false)
	p.y += barHeight + 8
}

// gauge is the health of one player, or of the stage both of them share.
type gauge struct {
	name      string
	color     color.Color
	resources chaos.Resources
	text      []string
}

func gauges(view match.View) []gauge {
	status := view.Status
	if status.Infrastructure == chaos.Shared {
		resources := status.Players[string(sim.Left)]
		return []gauge{{
			name:      "SHARED STAGE",
			color:     color.White,
			resources: resources,
			text: []string{
				healthText(resources),
				fmt.Sprintf("Left hit %d, right hit %d", view.Damage(sim.Left), view.Damage(sim.Right)),
			},
		}}
	}

	var all []gauge
	for _, side := range []sim.Side{sim.Left, sim.Right} {
		resources := status.Players[string(side)]
		health := healthText(resources)
		if _, known := resources.Health(); !known {
			health += fmt.Sprintf(", %d hit", view.Damage(side))
		}
		all = append(all, gauge{
			name:      sideName(side),
			color:     sideColor(side),
			resources: resources,
			text:      []string{health},
		})
	}
	return all
}

func healthText(resources chaos.Resources) string {
	health, known := resources.Health()
	if !known {
		return "Health unknown"
	}
	return fmt.Sprintf("%.0f%%, %d of %d remaining", 100*health, resources.Remaining, resources.Total)
}

// describe returns what happened and the resource or reason behind it.
func describe(hit match.Hit) (what, detail string) {
	result := hit.Result
	switch {
	case !result.Success && result.Target == "":
		return "Chaos failed", result.Message
	case !result.Success:
		return "Chaos failed", result.Target + ": " + result.Message
	case hit.Repeated:
		return result.Message + " (again)", result.Target
	default:
		return result.Message, result.Target
	}
}

// shorten puts s on a single line and cuts it off at width.
func shorten(face font.Face, s string, width int) string {
	const dots = "..."
	s = strings.Join(strings.Fields(s), " ")
	limit := fixed.I(width)
	limitWithDots := limit - font.MeasureString(face, dots)

	var used fixed.Int26_6
	cut := 0 // how much of s fits together with the dots
	for i, r := range s {
		if used <= limitWithDots {
			cut = i
		}
		advance, _ := face.GlyphAdvance(r)
		used += advance
		if used > limit {
			return s[:cut] + dots
		}
	}
	return s
}

func sideName(side sim.Side) string { return strings.ToUpper(string(side)) }

func sideColor(side sim.Side) color.Color {
	if side == sim.Left {
		return red
	}
	return green
}

func healthColor(health float64) color.Color {
	switch {
	case health > 0.5:
		return mutedGreen
	case health > 0.2:
		return yellow
	default:
		return red
	}
}

// modeColor gets redder the more damage a mode can do. Unknown modes count
// as dangerous.
func modeColor(mode chaos.Mode) color.Color {
	switch mode {
	case chaos.Simulation:
		return mutedGreen
	case chaos.DryRun:
		return yellow
	default:
		return red
	}
}
