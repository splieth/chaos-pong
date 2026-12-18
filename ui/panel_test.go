package ui

import (
	"image/color"
	"testing"

	"github.com/golang/freetype/truetype"
	"github.com/hajimehoshi/ebiten/v2/examples/resources/fonts"
	"github.com/splieth/chaos-pong/chaos"
	"github.com/splieth/chaos-pong/match"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/image/font"
)

func TestGauges(t *testing.T) {
	separate := gauges(mockMatch(t, chaos.Separate).View())
	require.Len(t, separate, 2)
	assert.Equal(t, "LEFT", separate[0].name)
	assert.Equal(t, "RIGHT", separate[1].name)
	assert.Equal(t, []string{"100%, 10 of 10 remaining"}, separate[0].text)

	assert.Equal(t, red, separate[0].color)
	assert.Equal(t, green, separate[1].color)

	shared := gauges(mockMatch(t, chaos.Shared).View())
	require.Len(t, shared, 1, "one stage, one health bar")
	assert.Equal(t, []string{"100%, 10 of 10 remaining", "Left hit 0, right hit 0"}, shared[0].text)

	unknown := gauges(quietMatch(t).View())
	assert.Equal(t, []string{"Health unknown, 0 hit"}, unknown[0].text)

	assert.Equal(t, "25%, 1 of 4 remaining", healthText(chaos.Resources{Total: 4, Remaining: 1}))
}

func TestDescribe(t *testing.T) {
	destroyed := chaos.Succeeded("i-1", "Terminated instance")
	tests := map[string]struct {
		hit          match.Hit
		what, detail string
	}{
		"destroyed":     {match.Hit{Result: destroyed}, "Terminated instance", "i-1"},
		"repeated":      {match.Hit{Result: destroyed, Repeated: true}, "Terminated instance (again)", "i-1"},
		"failed":        {match.Hit{Result: chaos.Failed("i-1", "access denied")}, "Chaos failed", "i-1: access denied"},
		"nothing found": {match.Hit{Result: chaos.Failed("", "no volumes left")}, "Chaos failed", "no volumes left"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			what, detail := describe(tt.hit)
			assert.Equal(t, tt.what, what)
			assert.Equal(t, tt.detail, detail)
		})
	}
}

func TestShorten(t *testing.T) {
	tt, err := truetype.Parse(fonts.MPlus1pRegular_ttf)
	require.NoError(t, err)
	face := newFace(tt, 16)
	const long = "UnauthorizedOperation: You are not authorized to perform this operation.\n\tstatus code: 403"

	assert.Equal(t, "i-1", shorten(face, "i-1", 200))
	assert.Equal(t, "one line", shorten(face, "one\n\tline", 200))

	short := shorten(face, long, 200)
	assert.Regexp(t, `^Unauthorized.*\.\.\.$`, short)
	width := font.MeasureString(face, short).Ceil()
	assert.LessOrEqual(t, width, 200)
	assert.Greater(t, width, 170, "no need to waste space")
}

func TestHealthColor(t *testing.T) {
	for health, want := range map[float64]color.Color{
		1: mutedGreen, 0.6: mutedGreen, 0.5: yellow, 0.3: yellow, 0.2: red, 0: red,
	} {
		assert.Equal(t, want, healthColor(health), "health %v", health)
	}
}

func TestModeColor_UnknownModeLooksLikeLive(t *testing.T) {
	assert.Equal(t, modeColor(chaos.Live), modeColor("yolo"))
	assert.NotEqual(t, modeColor(chaos.Live), modeColor(chaos.Simulation))
	assert.NotEqual(t, modeColor(chaos.Live), modeColor(chaos.DryRun))
}
