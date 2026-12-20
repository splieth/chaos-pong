package match

import (
	"flag"
	"fmt"
	"strings"

	"github.com/splieth/chaos-pong/chaos"
	"github.com/splieth/chaos-pong/sim"
)

// Rules decide when a match is over.
type Rules string

const (
	// InfrastructureRules end the match once there is nothing left to lose.
	InfrastructureRules Rules = "infrastructure"
	// ClassicRules end the match at ClassicPoints. The chaos still runs.
	ClassicRules Rules = "classic"
)

// ClassicPoints win a match under ClassicRules.
const ClassicPoints = 11

// Set makes Rules a flag.Value.
func (r *Rules) Set(s string) error {
	switch rules := Rules(s); rules {
	case InfrastructureRules, ClassicRules:
		*r = rules
		return nil
	}
	return fmt.Errorf("unknown rules %q, use infrastructure or classic", s)
}

func (r *Rules) String() string {
	if r == nil {
		return ""
	}
	return string(*r)
}

// RulesFlag adds -rules to flags.
func RulesFlag(flags *flag.FlagSet) *Rules {
	rules := InfrastructureRules
	flags.Var(&rules, "rules", fmt.Sprintf("infrastructure: you lose when your infrastructure is gone, classic: first to %d points", ClassicPoints))
	return &rules
}

// Outcome is how a match ended. The winner is empty while it goes on.
type Outcome struct {
	Winner sim.Side
	Reason string
}

// countPoints ends the match under ClassicRules.
func (m *Match) countPoints() {
	if m.rules != ClassicRules {
		return
	}
	for _, side := range []sim.Side{sim.Left, sim.Right} {
		if points(m.Game.Score, side) >= ClassicPoints {
			m.end(side, fmt.Sprintf("%s has %d points", title(side), ClassicPoints))
			return
		}
	}
}

// judge ends the match under InfrastructureRules once a hit leaves nothing to
// lose. Ties go against the player of the hit.
func (m *Match) judge(hit Hit) {
	if m.rules != InfrastructureRules || m.outcome.Winner != "" || m.status.Players == nil {
		return
	}
	players := m.status.Players
	gone := func(side sim.Side) bool {
		health, known := players[string(side)].Health()
		return known && health == 0
	}
	view := m.View()
	destroyed := func(side sim.Side) float64 { return float64(view.Damage(side)) }
	lost := func(side sim.Side) float64 {
		health, _ := players[string(side)].Health()
		return 1 - health
	}

	limit := m.status.LimitReached()
	if m.status.Infrastructure == chaos.Shared {
		switch {
		case gone(hit.Player):
			loser, more := blame(hit.Player, destroyed)
			m.end(loser.Other(), "The stage is down, "+string(loser)+" destroyed "+pick(more, "more of it", "the last of it"))
		case limit:
			loser, more := blame(hit.Player, destroyed)
			m.end(loser.Other(), "The limit is reached, "+string(loser)+" destroyed "+pick(more, "more", "the last"))
		}
		return
	}
	switch {
	case gone(hit.Player):
		m.end(hit.Player.Other(), title(hit.Player)+" has no infrastructure left")
	case gone(hit.Player.Other()):
		m.end(hit.Player, title(hit.Player.Other())+" has no infrastructure left")
	case limit:
		loser, more := blame(hit.Player, lost)
		m.end(loser.Other(), "The limit is reached, "+string(loser)+" "+pick(more, "lost more", "used it up"))
	}
}

// blame returns the player with the higher score, or last on a tie. more is
// false on a tie.
func blame(last sim.Side, score func(sim.Side) float64) (loser sim.Side, more bool) {
	other := last.Other()
	switch {
	case score(last) > score(other):
		return last, true
	case score(other) > score(last):
		return other, true
	}
	return last, false
}

func pick(more bool, yes, no string) string {
	if more {
		return yes
	}
	return no
}

func (m *Match) end(winner sim.Side, reason string) {
	m.outcome = Outcome{Winner: winner, Reason: reason}
	score := m.Game.Score
	m.logger.Info("match won", "winner", string(winner), "reason", reason,
		"score", fmt.Sprintf("%d:%d", score.Left, score.Right))
}

func points(score sim.Score, side sim.Side) int {
	if side == sim.Left {
		return score.Left
	}
	return score.Right
}

func title(side sim.Side) string {
	s := string(side)
	return strings.ToUpper(s[:1]) + s[1:]
}
