package main

import (
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/gorilla/websocket"
	"github.com/splieth/chaos-pong/protocol"
	"github.com/splieth/chaos-pong/protocol/protocoltest"
	"github.com/splieth/chaos-pong/sim"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// client is a player that keeps reading, like the real one.
type client struct {
	*protocol.Conn
	messages chan protocol.Message // closed when the connection breaks
	err      error                 // why, once messages is closed
}

func newClient(t *testing.T, ws *websocket.Conn) *client {
	c := &client{Conn: protocol.NewConn(ws), messages: make(chan protocol.Message, 100)}
	go func() {
		defer close(c.messages)
		for {
			message, err := c.Read()
			if err != nil {
				c.err = err
				return
			}
			c.messages <- message
		}
	}()
	t.Cleanup(func() { c.Close("") })
	return c
}

// register returns a client that has asked for a place in the match.
func register(t *testing.T, dial func() *websocket.Conn) *client {
	c := newClient(t, dial())
	c.Send(protocol.Register{})
	synctest.Wait()
	return c
}

// received returns what has arrived since the last call.
func (c *client) received() []protocol.Message {
	synctest.Wait()
	var messages []protocol.Message
	for {
		select {
		case message, ok := <-c.messages:
			if !ok {
				return messages
			}
			messages = append(messages, message)
		default:
			return messages
		}
	}
}

func TestServer_StartsWithTwoPlayers(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		dial := protocoltest.Server(t, &Server{})

		first := register(t, dial)
		assert.Equal(t, []protocol.Message{protocol.Registered{Side: sim.Left}}, first.received())

		second := register(t, dial)
		assert.Equal(t, []protocol.Message{protocol.Registered{Side: sim.Right}, protocol.Start{}}, second.received())
		assert.Equal(t, []protocol.Message{protocol.Start{}}, first.received())

		first.Send(protocol.Input{Move: sim.Up})
		first.Send(protocol.State{}) // makes no sense, but does no harm
		time.Sleep(time.Hour)
		assert.Empty(t, first.received())
		assert.Empty(t, second.received())
	})
}

func TestServer_TurnsAwayTheThirdPlayer(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		dial := protocoltest.Server(t, &Server{})
		first, second := register(t, dial), register(t, dial)
		first.received()
		second.received()

		third := register(t, dial)

		assert.Empty(t, third.received())
		assert.ErrorContains(t, third.err, "both sides are taken")
		assert.Empty(t, first.received())
		assert.Empty(t, second.received())
	})
}

func TestServer_ReplacesAPlayerWhoLeaves(t *testing.T) {
	for name, leaver := range map[string]int{"left": 0, "right": 1} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				dial := protocoltest.Server(t, &Server{})
				players := []*client{register(t, dial), register(t, dial)}
				leaves, stays := players[leaver], players[1-leaver]
				stays.received()

				leaves.Close("")
				assert.Equal(t, []protocol.Message{protocol.End{}}, stays.received())

				replacement := register(t, dial)
				assert.Equal(t,
					[]protocol.Message{protocol.Registered{Side: sim.Side(name)}, protocol.Start{}},
					replacement.received())
				assert.Equal(t, []protocol.Message{protocol.Start{}}, stays.received())
			})
		})
	}
}

func TestServer_NoticesAPlayerWhoVanishes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		dial := protocoltest.Server(t, &Server{})
		stays := register(t, dial)
		vanishes := dial()
		go func() {
			_ = vanishes.WriteMessage(websocket.TextMessage, []byte(`{"v":1,"type":"register","data":{}}`))
		}()
		_, _, err := vanishes.ReadMessage()
		require.NoError(t, err)

		time.Sleep(time.Minute)

		messages := stays.received()
		require.NotEmpty(t, messages)
		assert.Equal(t, protocol.End{}, messages[len(messages)-1])
	})
}

func TestServer_EverybodyAtOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		dial := protocoltest.Server(t, &Server{})
		clients := make([]*client, 10)
		for i := range clients {
			clients[i] = newClient(t, dial())
		}

		var sending sync.WaitGroup
		for _, c := range clients {
			sending.Go(func() { c.Send(protocol.Register{}) })
		}
		sending.Wait()

		sides := map[sim.Side]int{}
		for _, c := range clients {
			for _, message := range c.received() {
				if registered, ok := message.(protocol.Registered); ok {
					sides[registered.Side]++
				}
			}
		}
		assert.Equal(t, map[sim.Side]int{sim.Left: 1, sim.Right: 1}, sides)
	})
}

func TestServer_Refuses(t *testing.T) {
	tests := map[string]struct {
		raw, want string
		after     time.Duration
	}{
		"another version":     {`{"v":99,"type":"register"}`, "got 99, want 1", 0},
		"input first":         {`{"v":1,"type":"input","data":{"move":1}}`, "register first", 0},
		"nothing readable":    {"hello", "register first", registerTimeout},
		"a very long message": {strings.Repeat("a", maxMessageSize+1), "too big", 0},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				server := &Server{}
				ws := protocoltest.Server(t, server)()
				start := time.Now()

				go func() { _ = ws.WriteMessage(websocket.TextMessage, []byte(tt.raw)) }()
				_, _, err := ws.ReadMessage()

				assert.ErrorContains(t, err, tt.want)
				assert.Equal(t, tt.after, time.Since(start))
				assert.Empty(t, server.players)
			})
		})
	}
}
