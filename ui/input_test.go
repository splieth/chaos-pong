package ui

import (
	"slices"
	"testing"

	"github.com/hajimehoshi/ebiten/v2"
	"github.com/splieth/chaos-pong/sim"
	"github.com/stretchr/testify/assert"
)

func TestReadInput(t *testing.T) {
	tests := map[string]struct {
		keys []ebiten.Key
		want sim.Input
	}{
		"nothing":    {nil, sim.Input{}},
		"left up":    {[]ebiten.Key{ebiten.KeyW}, sim.Input{Left: sim.Up}},
		"left down":  {[]ebiten.Key{ebiten.KeyS}, sim.Input{Left: sim.Down}},
		"right up":   {[]ebiten.Key{ebiten.KeyUp}, sim.Input{Right: sim.Up}},
		"right down": {[]ebiten.Key{ebiten.KeyDown}, sim.Input{Right: sim.Down}},
		"both":       {[]ebiten.Key{ebiten.KeyS, ebiten.KeyUp}, sim.Input{Left: sim.Down, Right: sim.Up}},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			pressed := func(key ebiten.Key) bool { return slices.Contains(tt.keys, key) }
			assert.Equal(t, tt.want, readInput(pressed))
		})
	}
}
