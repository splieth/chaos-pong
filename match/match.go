// Package match plays Pong with consequences: every missed ball hits the
// infrastructure of the player who missed it.
package match

import (
	"context"
	"fmt"
	"log"
	"time"

	"github.com/splieth/chaos-pong/chaos"
	"github.com/splieth/chaos-pong/sim"
)

// queueSize limits how many misses can wait for their chaos.
const queueSize = 16

// Chaos breaks things. It is implemented by chaos.Engine.
type Chaos interface {
	Trigger(ctx context.Context, event chaos.Event) chaos.Result
	Status(ctx context.Context) (chaos.Status, error)
	Close() error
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

// View is everything there is to show of a match, wherever it is played.
type View struct {
	Field  sim.View
	Status chaos.Status // the mode is empty without chaos
	Hits   []Hit        // oldest first
	Notice string       // tells the players why nothing happens
}

// Damage is the number of resources a player has destroyed by missing balls. A
// dry run counts as if it were real.
func (v View) Damage(player sim.Side) int {
	damage := 0
	for _, hit := range v.Hits {
		if hit.Player == player && hit.Result.Success && !hit.Repeated {
			damage++
		}
	}
	return damage
}

// Match is a game whose misses trigger chaos. The chaos runs in the
// background, so a slow cloud never holds up the game.
type Match struct {
	Game *sim.Game

	status    chaos.Status
	hits      []Hit // all of them, oldest first
	destroyed map[resource]bool
	misses    int

	engine  Chaos
	queue   chan miss // nil without chaos
	reports chan report
	cancel  context.CancelFunc
}

type miss struct {
	id     string
	player sim.Side
}

// report is what the worker sends back for each miss.
type report struct {
	hit    Hit
	status chaos.Status // after the hit
}

type resource struct {
	provider, target string
}

// New starts the chaos worker, Close stops it. Without engine, misses have no
// consequences. Every match needs a new game and a new engine. The match
// closes the engine when it is over, or right away if it can't start.
func New(game *sim.Game, engine Chaos) (*Match, error) {
	m := &Match{
		Game:      game,
		destroyed: map[resource]bool{},
	}
	if engine == nil {
		return m, nil
	}

	ctx, cancel := context.WithCancel(context.Background())
	status, err := engine.Status(ctx)
	if err != nil {
		cancel()
		_ = engine.Close()
		return nil, err
	}
	m.engine = engine
	m.status = status
	m.cancel = cancel
	m.queue = make(chan miss, queueSize)
	m.reports = make(chan report, queueSize)
	go work(ctx, engine, status, m.queue, m.reports)
	return m, nil
}

// work handles one miss after the other until the queue is closed.
func work(ctx context.Context, engine Chaos, status chaos.Status, queue <-chan miss, reports chan<- report) {
	defer close(reports)
	for miss := range queue {
		event := chaos.Event{ID: miss.id, Player: string(miss.player)}
		hit := Hit{Player: miss.player, Result: engine.Trigger(ctx, event)}

		if current, err := engine.Status(ctx); err == nil {
			status = current
		} else {
			status.Players = nil // better unknown than outdated
			if ctx.Err() == nil {
				log.Printf("reading the chaos status: %v", err)
			}
		}
		reports <- report{hit: hit, status: status}
	}
}

// Step advances the game by one tick and returns the hits that came in since
// the last one. It never waits for the chaos.
func (m *Match) Step(in sim.Input) []Hit {
	missed := m.Game.Step(in).Missed
	if m.queue == nil {
		return nil
	}

	seen := len(m.hits)
	if missed != "" {
		m.misses++
		select {
		case m.queue <- miss{id: fmt.Sprintf("miss-%d", m.misses), player: missed}:
		default:
			result := chaos.Failed("", "too much chaos at once")
			result.Timestamp = time.Now()
			m.record(Hit{Player: missed, Result: result})
		}
	}
	for {
		select {
		case report := <-m.reports:
			m.status = report.status
			m.record(report.hit)
		default:
			return m.hits[seen:]
		}
	}
}

// Status is the infrastructure after the latest hit. Its mode is empty in a
// match without chaos.
func (m *Match) Status() chaos.Status { return m.status }

// Hits returns all hits of the match, oldest first.
func (m *Match) Hits() []Hit { return m.hits }

// View returns the current state of the match.
func (m *Match) View() View {
	return View{Field: m.Game.View(), Status: m.status, Hits: m.hits}
}

// Close cancels the remaining chaos, waits for the worker, closes the engine
// and returns the hits that Step hasn't returned yet. After that, misses have
// no consequences.
func (m *Match) Close() []Hit {
	if m.queue == nil {
		return nil
	}
	m.cancel()
	close(m.queue)

	seen := len(m.hits)
	for report := range m.reports {
		m.status = report.status
		m.record(report.hit)
	}
	m.queue = nil
	if err := m.engine.Close(); err != nil {
		log.Printf("closing the chaos: %v", err)
	}
	return m.hits[seen:]
}

// record adds a hit to the match and checks if the resource was gone already.
func (m *Match) record(hit Hit) {
	if hit.Result.Success {
		target := resource{provider: hit.Result.Provider, target: hit.Result.Target}
		hit.Repeated = m.destroyed[target]
		m.destroyed[target] = true
	}
	m.hits = append(m.hits, hit)
}
