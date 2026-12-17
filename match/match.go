// Package match plays Pong with consequences: every missed ball hits the
// infrastructure of the player who missed it.
package match

import (
	"context"
	"fmt"
	"time"

	"github.com/splieth/chaos-pong/chaos"
	"github.com/splieth/chaos-pong/sim"
)

// queueSize limits how many misses can wait for their chaos.
const queueSize = 16

// Chaos breaks things. It is implemented by chaos.Engine.
type Chaos interface {
	Trigger(ctx context.Context, event chaos.Event) chaos.Result
}

// Hit is what a missed ball did to the infrastructure.
type Hit struct {
	Player sim.Side
	Result chaos.Result
	// Repeated means that an earlier hit already destroyed this resource. A
	// cloud may keep listing it for a while. It doesn't count as damage again.
	Repeated bool
}

func (h Hit) String() string {
	result := h.Result
	if !result.Success {
		if result.Target == "" {
			return fmt.Sprintf("%s missed, but chaos failed: %s", h.Player, result.Message)
		}
		return fmt.Sprintf("%s missed, but chaos failed on %s: %s", h.Player, result.Target, result.Message)
	}
	text := fmt.Sprintf("%s missed: %s %s", h.Player, result.Message, result.Target)
	if h.Repeated {
		text += " (again)"
	}
	return text
}

// Match is a game whose misses trigger chaos. The chaos runs in the
// background, so a slow cloud never holds up the game.
type Match struct {
	Game *sim.Game

	damage    map[sim.Side]int
	destroyed map[resource]bool
	misses    int

	queue  chan miss // nil without chaos
	hits   chan Hit
	cancel context.CancelFunc
}

type miss struct {
	id     string
	player sim.Side
}

type resource struct {
	provider, target string
}

// New starts the chaos worker, Close stops it. Without engine, misses have no
// consequences.
func New(game *sim.Game, engine Chaos) *Match {
	m := &Match{
		Game:      game,
		damage:    map[sim.Side]int{},
		destroyed: map[resource]bool{},
	}
	if engine == nil {
		return m
	}

	ctx, cancel := context.WithCancel(context.Background())
	m.cancel = cancel
	m.queue = make(chan miss, queueSize)
	m.hits = make(chan Hit, queueSize)
	go work(ctx, engine, m.queue, m.hits)
	return m
}

// work handles one miss after the other until the queue is closed.
func work(ctx context.Context, engine Chaos, queue <-chan miss, hits chan<- Hit) {
	defer close(hits)
	for miss := range queue {
		event := chaos.Event{ID: miss.id, Player: string(miss.player)}
		hits <- Hit{Player: miss.player, Result: engine.Trigger(ctx, event)}
	}
}

// Step advances the game by one tick and returns the hits that came in since
// the last one. It never waits for the chaos.
func (m *Match) Step(in sim.Input) []Hit {
	missed := m.Game.Step(in).Missed
	if m.queue == nil {
		return nil
	}

	var hits []Hit
	if missed != "" {
		m.misses++
		select {
		case m.queue <- miss{id: fmt.Sprintf("miss-%d", m.misses), player: missed}:
		default:
			result := chaos.Failed("", "too much chaos at once")
			result.Timestamp = time.Now()
			hits = append(hits, Hit{Player: missed, Result: result})
		}
	}
	for {
		select {
		case hit := <-m.hits:
			hits = append(hits, m.count(hit))
		default:
			return hits
		}
	}
}

// Damage is the number of resources a player has destroyed by missing balls. A
// dry run counts as if it were real.
func (m *Match) Damage(player sim.Side) int { return m.damage[player] }

// Close cancels the remaining chaos, waits for the worker and returns the hits
// that Step hasn't returned yet. After that, misses have no consequences.
func (m *Match) Close() []Hit {
	if m.queue == nil {
		return nil
	}
	m.cancel()
	close(m.queue)

	var hits []Hit
	for hit := range m.hits {
		hits = append(hits, m.count(hit))
	}
	m.queue = nil
	return hits
}

// count adds the hit to the damage unless the resource was gone already.
func (m *Match) count(hit Hit) Hit {
	if !hit.Result.Success {
		return hit
	}
	target := resource{provider: hit.Result.Provider, target: hit.Result.Target}
	if m.destroyed[target] {
		hit.Repeated = true
		return hit
	}
	m.destroyed[target] = true
	m.damage[hit.Player]++
	return hit
}
