// Package multiplayer plays a match over the network. The server runs the game
// and the chaos, the clients send their moves and show the result.
package multiplayer

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"net/http"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	"github.com/splieth/chaos-pong/chaos"
	"github.com/splieth/chaos-pong/logging"
	"github.com/splieth/chaos-pong/match"
	"github.com/splieth/chaos-pong/metrics"
	"github.com/splieth/chaos-pong/protocol"
	"github.com/splieth/chaos-pong/sim"
)

const (
	// maxMessageSize is plenty for anything a client has to say, in bytes.
	maxMessageSize = 1024
	// registerTimeout is how long a new client has to say what it wants.
	registerTimeout = 10 * time.Second
)

var upgrader = websocket.Upgrader{}

// Server lets two players at a time play against each other. Every request is
// one player, from joining to leaving.
type Server struct {
	ctx      context.Context
	cfg      *chaos.Config
	logger   *slog.Logger
	metrics  *metrics.Metrics
	newMatch func(logger *slog.Logger) (*match.Match, error)
	tickRate int
	running  sync.WaitGroup // requests and matches

	mu      sync.Mutex
	players map[sim.Side]*player
	stop    context.CancelFunc // ends the current match, nil if there is none
}

type player struct {
	id     string // of the connection, the side alone gets reused
	conn   *protocol.Conn
	logger *slog.Logger
	side   sim.Side
	move   sim.Move // guarded by Server.mu
	again  bool     // wants a rematch, guarded by Server.mu
}

// NewServer checks the config and whether the chaos can reach its resources.
// The server runs until ctx is done. The rules decide when a match is over.
// tickRate is how often it updates the players per second, the speed of the
// game stays the same.
//
// Every log line about a player has the ID of their connection, every line
// about a match the ID of that match. The server counts its players and
// matches in stats.
func NewServer(ctx context.Context, cfg *chaos.Config, rules match.Rules, levels sim.Levels, tickRate int, logger *slog.Logger, stats *metrics.Metrics) (*Server, error) {
	if tickRate <= 0 || sim.TicksPerSecond%tickRate != 0 {
		return nil, fmt.Errorf("tick rate %d has to divide %d", tickRate, sim.TicksPerSecond)
	}
	newEngine := func(logger *slog.Logger) (*chaos.Engine, error) {
		own := *cfg
		own.Logger = logger
		return chaos.NewEngine(ctx, &own, string(sim.Left), string(sim.Right))
	}
	engine, err := newEngine(logger)
	if err != nil {
		return nil, err
	}
	_ = engine.Close() // every match gets its own
	stats.Connected(0)
	return &Server{
		ctx:      ctx,
		cfg:      cfg,
		logger:   logger,
		metrics:  stats,
		tickRate: tickRate,
		players:  map[sim.Side]*player{},
		newMatch: func(logger *slog.Logger) (*match.Match, error) {
			engine, err := newEngine(logger)
			if err != nil {
				return nil, err
			}
			return match.New(sim.New(rand.Uint64(), levels), engine, rules, logger)
		},
	}, nil
}

// Wait blocks until everybody is gone and the chaos is over. Call it once the
// context of the server is done.
func (s *Server) Wait() {
	s.mu.Lock() // nobody gets past enter from here on
	s.mu.Unlock()
	s.running.Wait()
}

func (s *Server) enter() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ctx.Err() != nil {
		return false
	}
	s.running.Add(1)
	return true
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !s.enter() {
		http.Error(w, "the server is shutting down", http.StatusServiceUnavailable)
		return
	}
	defer s.running.Done()

	id := logging.ID()
	logger := s.logger.With("conn", id)
	ws, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		logger.Warn("can't upgrade to a WebSocket", "remote", r.RemoteAddr, "err", err)
		return
	}
	logger.Info("connected", "remote", r.RemoteAddr)
	ws.SetReadLimit(maxMessageSize)
	conn := protocol.NewConn(ws, logger)
	stop := context.AfterFunc(s.ctx, func() { conn.Close("the server is shutting down") })
	defer stop()

	if err := waitForRegister(conn); err != nil {
		logger.Warn("didn't register", "err", err)
		conn.Close(refusal(err))
		return
	}
	p, ok := s.join(id, conn, logger)
	if !ok {
		logger.Info("turned away, both sides are taken")
		conn.Close("both sides are taken")
		return
	}
	err = s.listen(p)
	p.logger.Info("disconnected", "err", err)
	s.leave(p)
	conn.Close(refusal(err))
}

var errNotRegistered = errors.New("register first")

// waitForRegister expects the client to register right away.
func waitForRegister(conn *protocol.Conn) error {
	timeout := time.AfterFunc(registerTimeout, func() { conn.Close(errNotRegistered.Error()) })
	defer timeout.Stop()

	message, err := conn.Read()
	if err != nil {
		return err
	}
	if _, ok := message.(protocol.Register); !ok {
		return errNotRegistered
	}
	return nil
}

// refusal is what the client gets to hear about err. It is empty if the
// connection just broke.
func refusal(err error) string {
	if errors.Is(err, protocol.ErrVersion) || errors.Is(err, errNotRegistered) {
		return err.Error()
	}
	return ""
}

// join gives the player a free side.
func (s *Server) join(id string, conn *protocol.Conn, logger *slog.Logger) (p *player, ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	p = &player{id: id, conn: conn}
	switch {
	case s.players[sim.Left] == nil:
		p.side = sim.Left
	case s.players[sim.Right] == nil:
		p.side = sim.Right
	default:
		return nil, false
	}
	s.players[p.side] = p
	s.metrics.Connected(len(s.players))
	p.logger = logger.With("player", string(p.side))
	p.logger.Info("joined")
	conn.Send(protocol.Registered{Side: p.side, Mode: s.cfg.Mode, Infrastructure: s.cfg.Infrastructure})
	s.startIfReady()
	return p, true
}

// leave frees the side and ends the match. Whoever is left keeps their side and
// waits for the next player.
func (s *Server) leave(p *player) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.remove(p)
	if s.stop != nil {
		s.stop()
	}
}

// remove needs the lock. The side may already belong to somebody else.
func (s *Server) remove(p *player) {
	if s.players[p.side] == p {
		delete(s.players, p.side)
		s.metrics.Connected(len(s.players))
	}
}

// listen handles what a player sends until the connection breaks.
func (s *Server) listen(p *player) error {
	for {
		message, err := p.conn.Read()
		if err != nil {
			return err
		}
		switch message := message.(type) {
		case protocol.Input:
			s.mu.Lock()
			p.move = message.Move
			s.mu.Unlock()
		case protocol.Rematch:
			s.mu.Lock()
			p.again = true
			s.mu.Unlock()
		default:
			p.logger.Warn("unexpected message", "type", fmt.Sprintf("%T", message))
		}
	}
}

// startIfReady needs the lock. It starts a match once there are two players and
// the chaos of the last one is over.
func (s *Server) startIfReady() {
	if len(s.players) < 2 || s.stop != nil || s.ctx.Err() != nil {
		return
	}
	ctx, stop := context.WithCancel(s.ctx)
	s.stop = stop
	left, right := s.players[sim.Left], s.players[sim.Right]

	s.running.Go(func() {
		defer stop()
		logger := s.logger.With("match", logging.ID())
		err := s.play(ctx, left, right, logger)
		if err != nil {
			logging.Report(logger, "the match can't start", err)
		}

		s.mu.Lock()
		if err != nil {
			s.remove(left)
			s.remove(right)
		}
		s.stop = nil
		s.startIfReady()
		s.mu.Unlock()

		if err != nil {
			left.conn.Close("the match couldn't start")
			right.conn.Close("the match couldn't start")
		}
	})
}

// play runs a match until ctx is done or both players want a rematch. It only
// returns an error if the match couldn't start.
func (s *Server) play(ctx context.Context, left, right *player, logger *slog.Logger) error {
	pong, err := s.newMatch(logger)
	if err != nil {
		return err
	}
	m := s.metrics.Watch(pong)
	// Both get the same messages in the same order.
	send := func(message protocol.Message) {
		left.conn.Send(message)
		right.conn.Send(message)
	}
	sendHits := func(hits []match.Hit) {
		for _, hit := range hits {
			send(hitMessage(hit, m.Status()))
		}
	}

	over := func(reason string) {
		sendHits(m.Close())
		score := m.Game.View().Score
		logger.Info("match over", "why", reason, slog.Group("score", "left", score.Left, "right", score.Right))
	}

	logger.Info("match started", slog.Group("conns", "left", left.id, "right", right.id))
	send(protocol.Start{Resources: resources(m.Status())})
	ticker := time.NewTicker(time.Second / time.Duration(s.tickRate))
	defer ticker.Stop()
	for tick := uint64(0); ; {
		select {
		case <-ctx.Done():
			over("a player left")
			send(protocol.End{})
			return nil
		case <-ticker.C:
		}

		decided := m.Outcome().Winner != ""
		s.mu.Lock()
		in := sim.Input{Left: left.move, Right: right.move}
		again := decided && left.again && right.again
		s.mu.Unlock()
		if again {
			over("rematch")
			return nil
		}

		for range sim.TicksPerSecond / s.tickRate {
			sendHits(m.Step(in))
			tick++
		}
		if decided {
			continue // the game stands still, only the chaos comes in
		}
		send(stateMessage(tick, m.Game.View()))
		if outcome := m.Outcome(); outcome.Winner != "" {
			s.mu.Lock()
			left.again, right.again = false, false // a rematch only counts after the End
			s.mu.Unlock()
			send(protocol.End{Winner: outcome.Winner, Reason: outcome.Reason})
		}
	}
}
