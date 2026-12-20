package sim

import (
	"bytes"
	"flag"
	"io"
	"log/slog"
	"testing"

	"github.com/splieth/chaos-pong/sim/geom"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLevels_Level(t *testing.T) {
	tests := map[string]struct {
		levels Levels
		points int
		want   int
	}{
		"no levels":         {Levels{}, 50, 1},
		"no highest level":  {Levels{Points: 4}, 50, 1},
		"only one":          {Levels{Max: 1, Points: 4}, 50, 1},
		"no points":         {Levels{Max: 3}, 50, 1},
		"start":             {Levels{Max: 3, Points: 4}, 0, 1},
		"just before":       {Levels{Max: 3, Points: 4}, 3, 1},
		"second":            {Levels{Max: 3, Points: 4}, 4, 2},
		"still second":      {Levels{Max: 3, Points: 4}, 7, 2},
		"highest":           {Levels{Max: 3, Points: 4}, 8, 3},
		"never above":       {Levels{Max: 3, Points: 4}, 1000, 3},
		"one point a level": {Levels{Max: 10, Points: 1}, 5, 6},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, tt.want, tt.levels.level(tt.points))
		})
	}
}

func TestGame_Level(t *testing.T) {
	g := New(1, Levels{Max: 3, Points: 2})
	assert.Equal(t, 1, g.Level())

	g.Score = Score{Left: 1, Right: 1}
	assert.Equal(t, 2, g.Level())
	assert.Equal(t, 2, g.View().Level)
}

func TestStep_TheServeGetsFasterWithTheLevel(t *testing.T) {
	tests := map[string]struct {
		before Score
		want   float64
	}{
		"same level":   {Score{}, initialBallSpeed},
		"next level":   {Score{Left: 1}, initialBallSpeed + levelServeSpeed},
		"highest":      {Score{Left: 3}, initialBallSpeed + 2*levelServeSpeed},
		"stays at top": {Score{Left: 9}, initialBallSpeed + 2*levelServeSpeed},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			g := New(1, Levels{Max: 3, Points: 2})
			g.Score = tt.before
			g.Ball = Ball{Pos: geom.Vector{X: 5, Y: 400}, Dir: geom.Vector{X: -1}, Speed: 20}

			require.Equal(t, Events{Missed: Left}, g.Step(Input{}))
			assert.Equal(t, tt.want, g.Ball.Speed)
		})
	}
}

func TestMoveBall_PaddleHitsAddMoreAtHigherLevels(t *testing.T) {
	for level, want := range map[int]float64{1: 1, 2: 1.5, 3: 2} {
		g := New(1, Levels{Max: 3, Points: 1})
		g.Score = Score{Right: level - 1}
		g.Left.Pos.Y = 100
		g.Ball = Ball{Pos: geom.Vector{X: leftFace + 5, Y: 170}, Dir: geom.Vector{X: -1}, Speed: 10}

		g.moveBall()

		assert.Equal(t, 10+want, g.Ball.Speed, "level %d", level)
	}
}

func TestLevelFlags(t *testing.T) {
	tests := map[string]struct {
		args    []string
		want    Levels
		wantErr string
	}{
		"defaults":      {nil, DefaultLevels, ""},
		"both":          {[]string{"-levels", "5", "-level-points", "2"}, Levels{Max: 5, Points: 2}, ""},
		"off":           {[]string{"-levels", "1"}, Levels{Max: 1, Points: DefaultLevels.Points}, ""},
		"zero":          {[]string{"-levels", "0"}, Levels{}, `want a whole number above 0, got "0"`},
		"negative":      {[]string{"-level-points", "-2"}, Levels{}, `want a whole number above 0, got "-2"`},
		"not a number":  {[]string{"-level-points", "many"}, Levels{}, `want a whole number above 0, got "many"`},
		"not the whole": {[]string{"-levels", "2.5"}, Levels{}, `want a whole number above 0, got "2.5"`},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			flags := flag.NewFlagSet("test", flag.ContinueOnError)
			flags.SetOutput(io.Discard)
			levels := LevelFlags(flags)

			err := flags.Parse(tt.args)

			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, *levels)
		})
	}
}

func TestLevelFlags_KeepTheDefaultsAlone(t *testing.T) {
	flags := flag.NewFlagSet("test", flag.ContinueOnError)
	levels := LevelFlags(flags)
	require.NoError(t, flags.Parse([]string{"-levels", "7"}))

	assert.Equal(t, 7, levels.Max)
	assert.Equal(t, Levels{Max: 3, Points: 4}, DefaultLevels)
}

func TestLevels_LogValue(t *testing.T) {
	var out bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&out, &slog.HandlerOptions{
		ReplaceAttr: func(_ []string, a slog.Attr) slog.Attr {
			if a.Key == slog.TimeKey {
				return slog.Attr{}
			}
			return a
		},
	}))

	logger.Info("start", "levels", Levels{Max: 3, Points: 4})

	assert.Equal(t, "level=INFO msg=start levels.max=3 levels.points=4\n", out.String())
}
