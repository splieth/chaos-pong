package ui

import (
	"fmt"
	"image/color"
	"maps"
	"slices"

	"github.com/hajimehoshi/ebiten/v2/text"
	"github.com/hajimehoshi/ebiten/v2/vector"
	"github.com/splieth/chaos-pong/match"
	"github.com/splieth/chaos-pong/sim"
	"golang.org/x/image/font"
)

const (
	reportWidth  = 620
	reportMargin = 30
	reportKinds  = 5  // more kinds of resources don't fit
	kindIndent   = 20 // kinds are part of the destroyed resources

	// x of the two columns, from the left of the report
	leftColumn  = 400
	rightColumn = 510
)

// row is a line of the damage report, with a value for each player.
type row struct {
	label       string
	left, right int
	kind        bool // of resource
}

// reportRows compares what both players did.
func reportRows(view match.View) []row {
	left, right := view.Tally(sim.Left), view.Tally(sim.Right)
	rows := []row{
		{label: "Points", left: view.Field.Score.Left, right: view.Field.Score.Right},
		{label: "Resources destroyed", left: left.Destroyed, right: right.Destroyed},
	}
	both := maps.Clone(left.Kinds)
	maps.Copy(both, right.Kinds)
	kinds := slices.Sorted(maps.Keys(both))
	for _, kind := range kinds[:min(len(kinds), reportKinds)] {
		rows = append(rows, row{label: kind, left: left.Kinds[kind], right: right.Kinds[kind], kind: true})
	}
	return append(rows, row{label: "Chaos failed", left: left.Failed, right: right.Failed})
}

// reportHeight is the space for the winner, the reason, the column headers,
// the rows and the hint.
func reportHeight(rows int) int {
	return 2*reportMargin + 40 + 30 + 20 + (rows+1)*lineHeight + 20 + lineHeight
}

// drawReport covers the field with the winner and what both players
// destroyed. The notice takes the place of the hint at the bottom.
func (g *Game) drawReport(view match.View) {
	rows := reportRows(view)
	height := reportHeight(len(rows))
	x := float32(sim.FieldWidth-reportWidth) / 2
	y := float32(sim.FieldHeight-height) / 2
	vector.FillRect(g.field.Image, x, y, reportWidth, float32(height), darkGray, false)

	image := g.field.Image
	left := int(x) + reportMargin
	top := int(y) + reportMargin + 40
	winner := view.Outcome.Winner
	text.Draw(image, sideName(winner)+" WINS", g.big, left, top, sideColor(winner))
	top += 30
	text.Draw(image, shorten(g.body, view.Outcome.Reason, reportWidth-2*reportMargin), g.body, left, top, color.White)
	top += 20 + lineHeight

	column := func(offset int, s string, face font.Face, clr color.Color) {
		text.Draw(image, s, face, int(x)+offset, top, clr)
	}
	column(leftColumn, sideName(sim.Left), g.body, sideColor(sim.Left))
	column(rightColumn, sideName(sim.Right), g.body, sideColor(sim.Right))
	for _, r := range rows {
		top += lineHeight
		indent := 0
		if r.kind {
			indent = kindIndent
		}
		column(reportMargin+indent, shorten(g.body, r.label, leftColumn-2*reportMargin-indent), g.body, gray)
		column(leftColumn, fmt.Sprint(r.left), g.body, color.White)
		column(rightColumn, fmt.Sprint(r.right), g.body, color.White)
	}

	top += 20 + lineHeight
	hint := "Press Space for a rematch"
	if view.Notice != "" {
		hint = view.Notice
	}
	text.Draw(image, shorten(g.body, hint, reportWidth-2*reportMargin), g.body, left, top, yellow)
}
