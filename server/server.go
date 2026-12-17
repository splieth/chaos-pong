package main

import (
	"errors"
	"log"
	"net/http"
	"sync"
	"time"

	"github.com/gorilla/websocket"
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

// Server brings two players together. Every request is one player, from joining
// to leaving.
type Server struct {
	mu      sync.Mutex
	players map[sim.Side]*protocol.Conn
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	ws, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		log.Println("upgrade:", err)
		return
	}
	ws.SetReadLimit(maxMessageSize)
	conn := protocol.NewConn(ws)

	if err := waitForRegister(conn); err != nil {
		log.Println("register:", err)
		conn.Close(refusal(err))
		return
	}
	side, ok := s.join(conn)
	if !ok {
		log.Println("turned a player away, both sides are taken")
		conn.Close("both sides are taken")
		return
	}
	err = listen(conn, side)
	log.Printf("%s left: %v", side, err)
	s.leave(side)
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

// join gives the player a free side. The match starts once both are taken.
func (s *Server) join(conn *protocol.Conn) (side sim.Side, ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	switch {
	case s.players[sim.Left] == nil:
		side = sim.Left
	case s.players[sim.Right] == nil:
		side = sim.Right
	default:
		return "", false
	}
	if s.players == nil {
		s.players = map[sim.Side]*protocol.Conn{}
	}
	s.players[side] = conn
	log.Println(side, "joined")
	conn.Send(protocol.Registered{Side: side})

	if len(s.players) == 2 {
		log.Println("Clients are ready, time to start ze game!")
		s.broadcast(protocol.Start{})
	}
	return side, true
}

// leave frees the side and calls the match off. Whoever is left keeps their
// side and waits for the next player.
func (s *Server) leave(side sim.Side) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.players, side)
	s.broadcast(protocol.End{})
}

// broadcast needs the lock, so everybody gets the messages in the same order.
func (s *Server) broadcast(message protocol.Message) {
	for _, conn := range s.players {
		conn.Send(message)
	}
}

// listen handles what a player sends until the connection breaks.
func listen(conn *protocol.Conn, side sim.Side) error {
	for {
		message, err := conn.Read()
		if err != nil {
			return err
		}
		switch message := message.(type) {
		case protocol.Input:
			log.Printf("%s moved: %d", side, message.Move)
		default:
			log.Printf("%s sent an unexpected %T", side, message)
		}
	}
}
