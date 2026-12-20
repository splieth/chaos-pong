package sim

import (
	"flag"
	"fmt"
	"log/slog"
	"strconv"
)

// Levels make a match harder the longer it goes. Every Points points the level
// goes up by one, until it reaches Max. The zero value means no levels.
type Levels struct {
	Max    int // the highest level, 1 means no levels
	Points int // points per level
}

// LogValue writes the levels as max=3 points=4.
func (l Levels) LogValue() slog.Value {
	return slog.GroupValue(slog.Int("max", l.Max), slog.Int("points", l.Points))
}

// DefaultLevels are what the flags start with.
var DefaultLevels = Levels{Max: 3, Points: 4}

// How much faster the ball gets per level above 1.
const (
	levelServeSpeed = 2   // at the serve
	levelHitSpeed   = 0.5 // with every paddle hit, on top of the 1 it always gets
)

// level returns the level after the given number of points. It starts at 1.
func (l Levels) level(points int) int {
	if l.Max <= 1 || l.Points <= 0 {
		return 1
	}
	return min(l.Max, 1+points/l.Points)
}

func serveSpeed(level int) float64 {
	return initialBallSpeed + levelServeSpeed*float64(level-1)
}

func hitSpeed(level int) float64 {
	return 1 + levelHitSpeed*float64(level-1)
}

// LevelFlags adds -levels and -level-points to flags.
func LevelFlags(flags *flag.FlagSet) *Levels {
	levels := DefaultLevels
	flags.Func("levels", fmt.Sprintf("highest level, each one makes the ball faster and the chaos worse, 1 turns levels off (default %d)", levels.Max), positive(&levels.Max))
	flags.Func("level-points", fmt.Sprintf("points per level (default %d)", levels.Points), positive(&levels.Points))
	return &levels
}

func positive(n *int) func(string) error {
	return func(s string) error {
		v, err := strconv.Atoi(s)
		if err != nil || v < 1 {
			return fmt.Errorf("want a whole number above 0, got %q", s)
		}
		*n = v
		return nil
	}
}
