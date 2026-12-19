// Package multiplayer plays a match over the network. The server runs the game
// and the chaos, the clients send their moves and show the result.
package multiplayer

import (
	"context"
	"errors"
	"fmt"
	"log"
	"math/rand/v2"
	"net/http"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	"github.com/splieth/chaos-pong/chaos"
	"github.com/splieth/chaos-pong/match"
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
	newMatch func() (*match.Match, error)
	tickRate int
	running  sync.WaitGroup // requests and matches

	mu      sync.Mutex
	players map[sim.Side]*player
	stop    context.CancelFunc // ends the current match, nil if there is none
}

type player struct {
	conn *protocol.Conn
	side sim.Side
	move sim.Move // guarded by Server.mu
}

// NewServer checks the config and whether the chaos can reach its resources.
// The server runs until ctx is done. tickRate is how often it updates the
// players per second, the speed of the game stays the same.
func NewServer(ctx context.Context, cfg *chaos.Config, tickRate int) (*Server, error) {
	if tickRate <= 0 || sim.TicksPerSecond%tickRate != 0 {
		return nil, fmt.Errorf("tick rate %d has to divide %d", tickRate, sim.TicksPerSecond)
	}
	newEngine := func() (*chaos.Engine, error) {
		return chaos.NewEngine(ctx, cfg, string(sim.Left), string(sim.Right))
	}
	engine, err := newEngine()
	if err != nil {
		return nil, fmt.Errorf("the chaos can't start:\n%w", err)
	}
	_ = engine.Close() // every match gets its own
	return &Server{
		ctx:      ctx,
		cfg:      cfg,
		tickRate: tickRate,
		players:  map[sim.Side]*player{},
		newMatch: func() (*match.Match, error) {
			engine, err := newEngine()
			if err != nil {
				return nil, err
			}
			return match.New(sim.New(rand.Uint64()), engine)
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

	ws, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		log.Println("upgrade:", err)
		return
	}
	ws.SetReadLimit(maxMessageSize)
	conn := protocol.NewConn(ws)
	stop := context.AfterFunc(s.ctx, func() { conn.Close("the server is shutting down") })
	defer stop()

	if err := waitForRegister(conn); err != nil {
		log.Println("register:", err)
		conn.Close(refusal(err))
		return
	}
	p, ok := s.join(conn)
	if !ok {
		log.Println("turned a player away, both sides are taken")
		conn.Close("both sides are taken")
		return
	}
	err = s.listen(p)
	log.Printf("%s is gone: %v", p.side, err)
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
func (s *Server) join(conn *protocol.Conn) (p *player, ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	p = &player{conn: conn}
	switch {
	case s.players[sim.Left] == nil:
		p.side = sim.Left
	case s.players[sim.Right] == nil:
		p.side = sim.Right
	default:
		return nil, false
	}
	s.players[p.side] = p
	log.Println(p.side, "joined")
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
		default:
			log.Printf("%s sent an unexpected %T", p.side, message)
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
		err := s.play(ctx, left, right)
		if err != nil {
			log.Println("starting the match:", err)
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

// play runs a match until ctx is done. It only returns an error if the match
// couldn't start.
func (s *Server) play(ctx context.Context, left, right *player) error {
	m, err := s.newMatch()
	if err != nil {
		return err
	}
	// Both get the same messages in the same order.
	send := func(message protocol.Message) {
		left.conn.Send(message)
		right.conn.Send(message)
	}
	sendHits := func(hits []match.Hit) {
		for _, hit := range hits {
			log.Println(hit)
			send(hitMessage(hit, m.Status()))
		}
	}

	log.Println("the match starts")
	send(protocol.Start{Resources: resources(m.Status())})
	ticker := time.NewTicker(time.Second / time.Duration(s.tickRate))
	defer ticker.Stop()
	for tick := uint64(0); ; {
		select {
		case <-ctx.Done():
			sendHits(m.Close())
			log.Println("the match is over")
			send(protocol.End{})
			return nil
		case <-ticker.C:
		}

		s.mu.Lock()
		in := sim.Input{Left: left.move, Right: right.move}
		s.mu.Unlock()
		for range sim.TicksPerSecond / s.tickRate {
			sendHits(m.Step(in))
			tick++
		}
		send(stateMessage(tick, m.Game.View()))
	}
}
