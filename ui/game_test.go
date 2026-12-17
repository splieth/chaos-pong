package ui

import (
	"context"
	"testing"

	"github.com/hajimehoshi/ebiten/v2"
	"github.com/splieth/chaos-pong/chaos"
	"github.com/splieth/chaos-pong/match"
	"github.com/splieth/chaos-pong/sim"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNew(t *testing.T) {
	game, err := New("..", match.New(sim.New(1), nil), chaos.Simulation)

	require.NoError(t, err)
	assert.Equal(t, sim.BallSize, game.ball.Bounds().Dx(), "sprite and collisions have to agree")
	assert.Equal(t, sim.BallSize, game.ball.Bounds().Dy())
	assert.NotPanics(t, func() { game.Draw(ebiten.NewImage(screenWidth, screenHeight)) })
}

func TestNew_MissingImage(t *testing.T) {
	_, err := New(t.TempDir(), match.New(sim.New(1), nil), chaos.Simulation)
	assert.ErrorContains(t, err, "loading ball image")
}

func TestUpdate_StopsWhenDone(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	game := &Game{match: match.New(sim.New(1), nil), done: ctx.Done()}

	assert.NoError(t, game.Update())
	cancel()
	assert.ErrorIs(t, game.Update(), ebiten.Termination)
}

func TestLayout_IgnoresWindowSize(t *testing.T) {
	w, h := (&Game{}).Layout(1920, 1080)
	assert.Equal(t, 1280, w)
	assert.Equal(t, 720, h)
}

func TestModeColor_UnknownModeLooksLikeLive(t *testing.T) {
	assert.Equal(t, modeColor(chaos.Live), modeColor("yolo"))
	assert.NotEqual(t, modeColor(chaos.Live), modeColor(chaos.Simulation))
	assert.NotEqual(t, modeColor(chaos.Live), modeColor(chaos.DryRun))
}
