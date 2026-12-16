package ui

import (
	"os"

	"github.com/hajimehoshi/ebiten/v2"
	"github.com/splieth/chaos-pong/sim"
)

// readInput maps W/S to the left paddle and the arrow keys to the right one.
func readInput() sim.Input {
	return sim.Input{
		Left:  readMove(ebiten.KeyW, ebiten.KeyS),
		Right: readMove(ebiten.KeyUp, ebiten.KeyDown),
	}
}

func readMove(up, down ebiten.Key) sim.Move {
	switch {
	case ebiten.IsKeyPressed(up):
		return sim.Up
	case ebiten.IsKeyPressed(down):
		return sim.Down
	default:
		return sim.Stay
	}
}

// handleExit terminates the process when Escape is pressed.
func handleExit() {
	if ebiten.IsKeyPressed(ebiten.KeyEscape) {
		os.Exit(0)
	}
}
