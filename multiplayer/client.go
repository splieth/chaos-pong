package multiplayer

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"

	"github.com/gorilla/websocket"
	"github.com/splieth/chaos-pong/chaos"
	"github.com/splieth/chaos-pong/match"
	"github.com/splieth/chaos-pong/protocol"
	"github.com/splieth/chaos-pong/sim"
)

// Client is a match on a server, seen by one of the players.
type Client struct {
	conn   *protocol.Conn
	side   sim.Side
	logger *slog.Logger

	mu       sync.Mutex
	move     sim.Move // the last one sent
	playback playback
	status   chaos.Status
	hits     []match.Hit
	fresh    []match.Hit // not yet returned by Step
	notice   string
	outcome  match.Outcome
	again    bool // asked for a rematch
}

// Join asks for a place in the match. The client lives as long as the
// connection, which the caller has to close.
func Join(conn *protocol.Conn, logger *slog.Logger) (*Client, error) {
	conn.Send(protocol.Register{})
	message, err := conn.Read()
	if err != nil {
		return nil, err
	}
	registered, ok := message.(protocol.Registered)
	if !ok {
		return nil, fmt.Errorf("the server answered with %T", message)
	}
	c := &Client{
		conn:   conn,
		side:   registered.Side,
		logger: logger,
		status: chaos.Status{Mode: registered.Mode, Infrastructure: registered.Infrastructure},
		notice: fmt.Sprintf("You play on the %s, waiting for another player", registered.Side),
	}
	go c.listen()
	return c, nil
}

// Side is the side this player defends.
func (c *Client) Side() sim.Side { return c.side }

// Step sends the player's move if it has changed and returns the latest hits.
// It takes the keys of both sides, so everybody can use their favorites.
func (c *Client) Step(in sim.Input) []match.Hit {
	move := in.Left
	if move == sim.Stay {
		move = in.Right
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	if move != c.move {
		c.move = move
		c.conn.Send(protocol.Input{Move: move})
	}
	c.playback.advance()
	fresh := c.fresh
	c.fresh = nil
	return fresh
}

// View returns the match as the server sees it, a moment late.
func (c *Client) View() match.View {
	c.mu.Lock()
	defer c.mu.Unlock()
	return match.View{Field: c.playback.view(), Status: c.status, Hits: c.hits, Notice: c.notice, Outcome: c.outcome}
}

// Rematch asks the server for another match once this one is over.
func (c *Client) Rematch() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.outcome.Winner == "" || c.again {
		return
	}
	c.again = true
	c.notice = "Waiting for the other player"
	c.conn.Send(protocol.Rematch{})
}

// listen follows the server until the connection breaks.
func (c *Client) listen() {
	for {
		message, err := c.conn.Read()
		if err != nil {
			c.logger.Info("disconnected", "err", err)
			c.disconnected(err)
			return
		}
		c.handle(message)
	}
}

func (c *Client) handle(message protocol.Message) {
	c.mu.Lock()
	defer c.mu.Unlock()

	switch message := message.(type) {
	case protocol.Start:
		c.playback = playback{}
		c.hits = nil
		c.status.Players = playersFrom(message.Resources)
		c.notice = ""
		c.outcome = match.Outcome{}
		c.again = false
	case protocol.State:
		c.playback.add(message)
	case protocol.Hit:
		hit := hitFrom(message)
		c.hits = append(c.hits, hit)
		c.fresh = append(c.fresh, hit)
		level := slog.LevelInfo
		if !hit.Result.Success {
			level = slog.LevelWarn
		}
		c.logger.LogAttrs(context.Background(), level, "chaos", slog.Any("", hit))
		c.status.Players = playersFrom(message.Resources)
	case protocol.End:
		c.outcome = match.Outcome{Winner: message.Winner, Reason: message.Reason}
		c.again = false
		if message.Winner != "" {
			c.playback.catchUp() // the game stands still now
		} else {
			c.notice = "The other player left, waiting for a new one"
		}
	default:
		c.logger.Warn("unexpected message", "type", fmt.Sprintf("%T", message))
	}
}

func (c *Client) disconnected(err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.notice = "Connection lost"
	if closed := (*websocket.CloseError)(nil); errors.As(err, &closed) && closed.Code == websocket.ClosePolicyViolation {
		c.notice += ": " + closed.Text
	}
}
