package ui

import (
	"context"
	"fmt"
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
	"golang.org/x/image/font"
)

// played is a match on this computer that counts the requests for a rematch.
type played struct {
	*match.Match
	rematches int
}

func (p *played) Rematch() { p.rematches++ }

// quietMatch is a match without chaos.
func quietMatch(t *testing.T) *played {
	t.Helper()
	m, err := match.New(sim.New(1, sim.Levels{}), nil, match.InfrastructureRules, slog.New(slog.DiscardHandler))
	require.NoError(t, err)
	return &played{Match: m}
}

func mockMatch(t *testing.T, infrastructure chaos.Infrastructure) *played {
	t.Helper()
	cfg := chaos.DefaultConfig()
	cfg.Infrastructure = infrastructure
	engine, err := chaos.NewEngine(context.Background(), cfg, string(sim.Left), string(sim.Right))
	require.NoError(t, err)
	m, err := match.New(sim.New(1, sim.Levels{}), engine, match.InfrastructureRules, slog.New(slog.DiscardHandler))
	require.NoError(t, err)
	t.Cleanup(func() { m.Close() })
	return &played{Match: m}
}

// playUntilHits steps the match without any input until enough hits came in.
func playUntilHits(t *testing.T, m *played, hits int) {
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
			playUntilHits(t, m, visibleHits+2) // more than the panel can show, less than the match needs
			game.startFlash(m.Hits()[0])
			assert.NotPanics(t, func() { game.Draw(screen) })
			assert.LessOrEqual(t, game.panel.y, sim.FieldHeight, "everything has to fit")
		})
	}
}

// remoteMatch is still waiting for somebody to play with.
type remoteMatch struct{ hits []match.Hit }

func (m remoteMatch) Step(sim.Input) []match.Hit { return m.hits }
func (remoteMatch) Rematch()                     {}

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
	game := &Game{match: quietMatch(t), done: ctx.Done(), justPressed: func(ebiten.Key) bool { return false }}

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

// finished is a match that is over.
type finished struct {
	view      match.View
	rematches int
}

func (f *finished) Step(sim.Input) []match.Hit { return nil }
func (f *finished) View() match.View           { return f.view }
func (f *finished) Rematch()                   { f.rematches++ }

func overView(kinds int, notice string) match.View {
	view := match.View{
		Field:   sim.View{Score: sim.Score{Left: 3, Right: 7}},
		Status:  chaos.Status{Mode: chaos.Simulation, Infrastructure: chaos.Separate},
		Outcome: match.Outcome{Winner: sim.Right, Reason: "Left has no infrastructure left"},
		Notice:  notice,
	}
	for i := range kinds {
		view.Hits = append(view.Hits, match.Hit{Player: sim.Left, Result: chaos.Succeeded(fmt.Sprint("r-", i), fmt.Sprint("Destroyed kind ", i))})
	}
	return view
}

func TestUpdate_Rematch(t *testing.T) {
	tests := map[string]struct {
		over, space bool
		want        int
	}{
		"over":                  {true, true, 1},
		"over without a key":    {true, false, 0},
		"space during the game": {false, true, 0},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			m := &finished{view: overView(0, "")}
			if !tt.over {
				m.view.Outcome = match.Outcome{}
			}
			game, err := New(m)
			require.NoError(t, err)
			game.justPressed = func(key ebiten.Key) bool { return tt.space && key == ebiten.KeySpace }

			require.NoError(t, game.Update())

			assert.Equal(t, tt.want, m.rematches)
		})
	}
}

func TestDraw_Report(t *testing.T) {
	for _, notice := range []string{"", "Waiting for the other player"} {
		game, err := New(&finished{view: overView(reportKinds+3, notice)})
		require.NoError(t, err)

		assert.NotPanics(t, func() { game.Draw(ebiten.NewImage(game.Layout(0, 0))) })
	}
	assert.LessOrEqual(t, reportHeight(len(reportRows(overView(reportKinds+3, "")))), sim.FieldHeight, "it has to fit")
}

func TestReportRows(t *testing.T) {
	view := overView(0, "")
	terminated := chaos.Succeeded("i-1", "Terminated instance")
	view.Hits = []match.Hit{
		{Player: sim.Left, Result: terminated},
		{Player: sim.Right, Result: chaos.Succeeded("i-2", "Terminated instance")},
		{Player: sim.Right, Result: chaos.Succeeded("db-1", "Dropped database")},
		{Player: sim.Right, Result: chaos.Failed("", "nope")},
	}

	assert.Equal(t, []row{
		{label: "Points", left: 3, right: 7},
		{label: "Resources destroyed", left: 1, right: 2},
		{label: "Dropped database", right: 1, kind: true},
		{label: "Terminated instance", left: 1, right: 1, kind: true},
		{label: "Chaos failed", right: 1},
	}, reportRows(view))
	assert.Len(t, reportRows(overView(reportKinds+3, "")), reportKinds+3, "cut off")
}

func TestDraw_Level(t *testing.T) {
	for _, level := range []int{0, 1, 2, 10} {
		view := overView(0, "")
		view.Outcome = match.Outcome{}
		view.Field.Level = level
		game, err := New(&finished{view: view})
		require.NoError(t, err)

		assert.NotPanics(t, func() { game.Draw(ebiten.NewImage(game.Layout(0, 0))) })
	}
	game, err := New(quietMatch(t))
	require.NoError(t, err)
	width := font.MeasureString(game.font, levelText(99)).Ceil()
	assert.Less(t, width, sim.FieldWidth/2-100, "it stays clear of the score")
}

func TestLevelText(t *testing.T) {
	assert.Empty(t, levelText(0))
	assert.Empty(t, levelText(1), "nothing to see without levels")
	assert.Equal(t, "Level 2", levelText(2))
}
