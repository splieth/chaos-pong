package main

import (
	"context"
	"net/http"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/gorilla/websocket"
	"github.com/splieth/chaos-pong/protocol"
	"github.com/splieth/chaos-pong/protocol/protocoltest"
	"github.com/splieth/chaos-pong/sim"
	"github.com/stretchr/testify/assert"
)

// connect returns a connection to a server that behaves like serve.
func connect(t *testing.T, serve func(*protocol.Conn)) *protocol.Conn {
	t.Helper()
	dial := protocoltest.Server(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upgrader := websocket.Upgrader{}
		ws, err := upgrader.Upgrade(w, r, nil)
		if !assert.NoError(t, err) {
			return
		}
		conn := protocol.NewConn(ws)
		defer conn.Close("")
		serve(conn)
	}))
	conn := protocol.NewConn(dial())
	t.Cleanup(func() { conn.Close("") })
	return conn
}

func TestRegister(t *testing.T) {
	tests := map[string]struct {
		answer func(*protocol.Conn)
		side   sim.Side
		err    string
	}{
		"accepted": {
			answer: func(conn *protocol.Conn) { conn.Send(protocol.Registered{Side: sim.Right}) },
			side:   sim.Right,
		},
		"turned away": {
			answer: func(conn *protocol.Conn) { conn.Close("both sides are taken") },
			err:    "both sides are taken",
		},
		"nonsense": {
			answer: func(conn *protocol.Conn) { conn.Send(protocol.End{}) },
			err:    "answered with protocol.End",
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				conn := connect(t, func(conn *protocol.Conn) {
					message, err := conn.Read()
					assert.NoError(t, err)
					assert.Equal(t, protocol.Register{}, message)
					tt.answer(conn)
				})

				side, err := register(conn)

				assert.Equal(t, tt.side, side)
				if tt.err == "" {
					assert.NoError(t, err)
				} else {
					assert.ErrorContains(t, err, tt.err)
				}
			})
		})
	}
}

func TestListen_EndsWithTheConnection(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		conn := connect(t, func(conn *protocol.Conn) {
			conn.Send(protocol.Start{})
			conn.Send(protocol.End{})
			conn.Send(protocol.Register{}) // makes no sense, but does no harm
		})

		listen(conn)
	})
}

func TestSendMoves_OnlySendsChanges(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		received := make(chan protocol.Message, 100)
		conn := connect(t, func(conn *protocol.Conn) {
			defer close(received)
			for {
				message, err := conn.Read()
				if err != nil {
					return
				}
				received <- message
			}
		})
		go listen(conn)
		var pressed atomic.Int64
		ctx, cancel := context.WithCancel(t.Context())
		go sendMoves(ctx, conn, func() sim.Move { return sim.Move(pressed.Load()) })

		for _, move := range []sim.Move{sim.Stay, sim.Up, sim.Up, sim.Stay, sim.Down} {
			pressed.Store(int64(move))
			time.Sleep(time.Second)
		}
		cancel()
		conn.Close("")

		var got []protocol.Message
		for message := range received {
			got = append(got, message)
		}
		assert.Equal(t, []protocol.Message{
			protocol.Input{Move: sim.Up}, protocol.Input{Move: sim.Stay}, protocol.Input{Move: sim.Down},
		}, got)
	})
}
