// Package match plays Pong with consequences: every missed ball hits the
// infrastructure of the player who missed it, once per level.
package match

import (
	"context"
	"fmt"
	"log/slog"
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

// LogValue adds the player to the fields of the result.
func (h Hit) LogValue() slog.Value {
	attrs := []slog.Attr{slog.String("player", string(h.Player)), slog.Any("", h.Result)}
	if h.Repeated {
		attrs = append(attrs, slog.Bool("repeated", true))
	}
	return slog.GroupValue(attrs...)
}

// destroys reports whether the hit took out a resource. A dry run counts as if
// it were real.
func (h Hit) destroys() bool { return h.Result.Success && !h.Repeated }

// View is everything there is to show of a match, wherever it is played.
type View struct {
	Field   sim.View
	Status  chaos.Status // the mode is empty without chaos
	Hits    []Hit        // oldest first
	Notice  string       // tells the players why nothing happens
	Outcome Outcome
}

// Over reports whether the match has a winner.
func (v View) Over() bool { return v.Outcome.Winner != "" }

// Damage is the number of resources a player has destroyed by missing balls.
func (v View) Damage(player sim.Side) int {
	damage := 0
	for _, hit := range v.Hits {
		if hit.Player == player && hit.destroys() {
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
	rules     Rules
	outcome   Outcome

	engine  Chaos
	logger  *slog.Logger
	queue   chan miss // nil without chaos
	reports chan report
	cancel  context.CancelFunc
}

type miss struct {
	id      string
	player  sim.Side
	actions int // the level at the miss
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
//
// The engine logs its results itself. The logger is for the winner and for
// what goes wrong around the engine.
func New(game *sim.Game, engine Chaos, rules Rules, logger *slog.Logger) (*Match, error) {
	m := &Match{
		Game:      game,
		destroyed: map[resource]bool{},
		rules:     rules,
		logger:    logger,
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
	go m.work(ctx, status, m.queue, m.reports)
	return m, nil
}

// work handles one miss after the other until the queue is closed. A failed
// action ends the chaos of its miss, the next ones would most likely fail too.
func (m *Match) work(ctx context.Context, status chaos.Status, queue <-chan miss, reports chan<- report) {
	defer close(reports)
	for miss := range queue {
		for n := range miss.actions {
			event := chaos.Event{ID: miss.id, Player: string(miss.player)}
			if n > 0 {
				event.ID = fmt.Sprintf("%s-%d", miss.id, n+1)
			}
			hit := Hit{Player: miss.player, Result: m.engine.Trigger(ctx, event)}

			if current, err := m.engine.Status(ctx); err == nil {
				status = current
			} else {
				status.Players = nil // better unknown than outdated
				if ctx.Err() == nil {
					m.logger.Warn("can't read the chaos status", "err", err)
				}
			}
			reports <- report{hit: hit, status: status}
			if !hit.Result.Success {
				break
			}
		}
	}
}

// Step advances the game by one tick and returns the hits that came in since
// the last one. It never waits for the chaos. Once the match is over, the game
// stands still, but the chaos of earlier misses still comes in.
func (m *Match) Step(in sim.Input) []Hit {
	var missed sim.Side
	level := m.Game.Level() // the point may raise it
	if m.outcome.Winner == "" {
		missed = m.Game.Step(in).Missed
		m.countPoints()
	}
	if m.queue == nil {
		return nil
	}

	seen := len(m.hits)
	if missed != "" {
		m.misses++
		id := fmt.Sprintf("miss-%d", m.misses)
		select {
		case m.queue <- miss{id: id, player: missed, actions: level}:
		default:
			result := chaos.Failed("", "too much chaos at once")
			result.Timestamp = time.Now()
			hit := Hit{Player: missed, Result: result}
			// The engine never sees this one.
			m.logger.LogAttrs(context.Background(), slog.LevelWarn, "chaos", slog.String("event", id), slog.Any("", hit))
			m.record(hit)
		}
	}
	for {
		select {
		case report := <-m.reports:
			m.update(report)
		default:
			return m.hits[seen:]
		}
	}
}

// Status is the infrastructure after the latest hit. Its mode is empty in a
// match without chaos. Destroyed resources count as gone, even in a dry run.
func (m *Match) Status() chaos.Status { return m.status }

// Outcome says who won. The winner is empty while the match goes on.
func (m *Match) Outcome() Outcome { return m.outcome }

// Hits returns all hits of the match, oldest first.
func (m *Match) Hits() []Hit { return m.hits }

// View returns the current state of the match.
func (m *Match) View() View {
	return View{Field: m.Game.View(), Status: m.status, Hits: m.hits, Outcome: m.outcome}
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
		m.update(report)
	}
	m.queue = nil
	if err := m.engine.Close(); err != nil {
		m.logger.Warn("can't close the chaos", "err", err)
	}
	return m.hits[seen:]
}

func (m *Match) update(report report) {
	m.record(report.hit)
	m.status = m.counted(report.status)
	m.judge(report.hit)
}

// counted takes the destroyed resources off the status. A dry run leaves them
// alone and a cloud may list them for a while.
func (m *Match) counted(status chaos.Status) chaos.Status {
	if status.Players == nil {
		return status
	}
	shared := status.Infrastructure == chaos.Shared
	players := make(map[string]chaos.Resources, len(status.Players))
	for player, resources := range status.Players {
		destroyed := 0
		for _, hit := range m.hits {
			if hit.destroys() && (shared || string(hit.Player) == player) {
				destroyed++
			}
		}
		resources.Remaining = max(0, min(resources.Remaining, resources.Total-destroyed))
		players[player] = resources
	}
	status.Players = players
	return status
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

// Tally is what a player's misses did to the infrastructure.
type Tally struct {
	Destroyed int
	Failed    int            // actions that didn't work or never ran
	Kinds     map[string]int // destroyed resources by the message of their action
}

// Tally counts the hits of one player.
func (v View) Tally(player sim.Side) Tally {
	tally := Tally{Kinds: map[string]int{}}
	for _, hit := range v.Hits {
		switch {
		case hit.Player != player:
		case hit.destroys():
			tally.Destroyed++
			tally.Kinds[hit.Result.Message]++
		case !hit.Result.Success:
			tally.Failed++
		}
	}
	return tally
}
