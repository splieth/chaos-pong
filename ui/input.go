package ui

import (
	"github.com/hajimehoshi/ebiten/v2"
	"github.com/splieth/chaos-pong/sim"
)

// readInput maps W/S to the left paddle and the arrow keys to the right one.
func readInput(pressed func(ebiten.Key) bool) sim.Input {
	return sim.Input{
		Left:  readMove(pressed, ebiten.KeyW, ebiten.KeyS),
		Right: readMove(pressed, ebiten.KeyUp, ebiten.KeyDown),
	}
}

func readMove(pressed func(ebiten.Key) bool, up, down ebiten.Key) sim.Move {
	switch {
	case pressed(up):
		return sim.Up
	case pressed(down):
		return sim.Down
	default:
		return sim.Stay
	}
}
