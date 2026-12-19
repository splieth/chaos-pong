package ui

import (
	"context"
	"log/slog"
	"testing"
	"time"

	"github.com/hajimehoshi/ebiten/v2"
	"github.com/splieth/chaos-pong/chaos"
	_ "github.com/splieth/chaos-pong/chaos/mock"
	"github.com/splieth/chaos-pong/match"
	"github.com/splieth/chaos-pong/sim"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// quietMatch is a match without chaos.
func quietMatch(t *testing.T) *match.Match {
	t.Helper()
	m, err := match.New(sim.New(1), nil, slog.New(slog.DiscardHandler))
	require.NoError(t, err)
	return m
}

func mockMatch(t *testing.T, infrastructure chaos.Infrastructure) *match.Match {
	t.Helper()
	cfg := chaos.DefaultConfig()
	cfg.Infrastructure = infrastructure
	engine, err := chaos.NewEngine(context.Background(), cfg, string(sim.Left), string(sim.Right))
	require.NoError(t, err)
	m, err := match.New(sim.New(1), engine, slog.New(slog.DiscardHandler))
	require.NoError(t, err)
	t.Cleanup(func() { m.Close() })
	return m
}

// playUntilHits steps the match without any input until enough hits came in.
func playUntilHits(t *testing.T, m *match.Match, hits int) {
	t.Helper()
	require.Eventually(t, func() bool {
		for range 1000 {
			m.Step(sim.Input{})
		}
		return len(m.Hits()) >= hits
	}, 5*time.Second, time.Millisecond)
}

func TestNew(t *testing.T) {
	game, err := New(quietMatch(t))

	require.NoError(t, err)
	assert.Equal(t, sim.BallSize, game.ball.Bounds().Dx(), "sprite and collisions have to agree")
	assert.Equal(t, sim.BallSize, game.ball.Bounds().Dy())
	assert.Nil(t, game.panel, "no chaos, no panel")
	assert.NotPanics(t, func() { game.Draw(ebiten.NewImage(game.Layout(0, 0))) })
}

func TestDraw_WithPanel(t *testing.T) {
	for _, infrastructure := range []chaos.Infrastructure{chaos.Separate, chaos.Shared} {
		t.Run(string(infrastructure), func(t *testing.T) {
			m := mockMatch(t, infrastructure)
			game, err := New(m)
			require.NoError(t, err)
			require.NotNil(t, game.panel)
			screen := ebiten.NewImage(game.Layout(0, 0))

			assert.NotPanics(t, func() { game.Draw(screen) })
			playUntilHits(t, m, 12) // more than the panel can show
			game.startFlash(m.Hits()[0])
			assert.NotPanics(t, func() { game.Draw(screen) })
			assert.LessOrEqual(t, game.panel.y, sim.FieldHeight, "everything has to fit")
		})
	}
}

// remoteMatch is still waiting for somebody to play with.
type remoteMatch struct{ hits []match.Hit }

func (m remoteMatch) Step(sim.Input) []match.Hit { return m.hits }

func (remoteMatch) View() match.View {
	return match.View{Status: chaos.Status{Mode: chaos.DryRun}, Notice: "Waiting for another player"}
}

func TestDraw_BeforeTheMatch(t *testing.T) {
	game, err := New(remoteMatch{})

	require.NoError(t, err)
	assert.NotNil(t, game.panel, "the mode is known already")
	assert.NotPanics(t, func() { game.Draw(ebiten.NewImage(game.Layout(0, 0))) })
}

func TestUpdate_StopsWhenDone(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	game := &Game{match: quietMatch(t), done: ctx.Done()}

	assert.NoError(t, game.Update())
	cancel()
	assert.ErrorIs(t, game.Update(), ebiten.Termination)
}

func TestUpdate_HitsLightUpTheField(t *testing.T) {
	hit := match.Hit{Player: sim.Right, Result: chaos.Succeeded("i-1", "Terminated instance")}
	game, err := New(remoteMatch{hits: []match.Hit{hit}})
	require.NoError(t, err)

	require.NoError(t, game.Update())

	assert.Positive(t, game.flash[sim.Right])
	assert.Zero(t, game.flash[sim.Left])
}

func TestFlash(t *testing.T) {
	destroyed := chaos.Succeeded("i-1", "Terminated instance")
	tests := map[string]struct {
		infrastructure chaos.Infrastructure
		hit            match.Hit
		left, right    bool
	}{
		"own resources": {chaos.Separate, match.Hit{Player: sim.Left, Result: destroyed}, true, false},
		"shared stage":  {chaos.Shared, match.Hit{Player: sim.Left, Result: destroyed}, true, true},
		"repeated":      {chaos.Shared, match.Hit{Player: sim.Left, Result: destroyed, Repeated: true}, false, false},
		"failed":        {chaos.Separate, match.Hit{Player: sim.Left, Result: chaos.Failed("", "nope")}, false, false},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			game, err := New(mockMatch(t, tt.infrastructure))
			require.NoError(t, err)

			game.startFlash(tt.hit)

			assert.Equal(t, tt.left, game.flash[sim.Left] > 0)
			assert.Equal(t, tt.right, game.flash[sim.Right] > 0)
			for range flashTicks {
				require.NoError(t, game.Update())
			}
			assert.Zero(t, game.flash[sim.Left]+game.flash[sim.Right], "it has to fade out")
		})
	}
}

func TestLayout_IgnoresWindowSize(t *testing.T) {
	w, h := (&Game{}).Layout(1920, 1080)
	assert.Equal(t, 1280, w)
	assert.Equal(t, 720, h)

	w, h = (&Game{panel: &panel{}}).Layout(1920, 1080)
	assert.Equal(t, 1710, w)
	assert.Equal(t, 720, h)
}

func TestFitWindow(t *testing.T) {
	tests := map[string]struct {
		monitorWidth, monitorHeight int
		wantWidth, wantHeight       int
	}{
		"big enough": {2560, 1440, 1700, 700},
		"too narrow": {1700, 1440, 1530, 630},
		"too low":    {2560, 700, 1530, 630},
		"no size":    {0, 0, 1700, 700},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			w, h := fitWindow(1700, 700, tt.monitorWidth, tt.monitorHeight)
			assert.Equal(t, tt.wantWidth, w)
			assert.Equal(t, tt.wantHeight, h)
		})
	}
}
