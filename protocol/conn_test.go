package protocol_test

import (
	"log/slog"
	"math"
	"net/http"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/gorilla/websocket"
	"github.com/splieth/chaos-pong/logging/logtest"
	"github.com/splieth/chaos-pong/protocol"
	"github.com/splieth/chaos-pong/protocol/protocoltest"
	"github.com/splieth/chaos-pong/sim"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var quiet = slog.New(slog.DiscardHandler)

// pair returns a Conn and the plain WebSocket on the other side.
func pair(t *testing.T) (*protocol.Conn, *websocket.Conn) {
	t.Helper()
	return pairWithLog(t, quiet)
}

// pairWithLog is a pair whose Conn logs to logger.
func pairWithLog(t *testing.T, logger *slog.Logger) (*protocol.Conn, *websocket.Conn) {
	t.Helper()
	accepted := make(chan *websocket.Conn, 1)
	dial := protocoltest.Server(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upgrader := websocket.Upgrader{}
		ws, err := upgrader.Upgrade(w, r, nil)
		if assert.NoError(t, err) {
			accepted <- ws
		}
	}))
	other := dial()
	conn := protocol.NewConn(<-accepted, logger)
	t.Cleanup(func() { conn.Close("") })
	return conn, other
}

// readAll collects messages until the connection breaks.
func readAll(conn *protocol.Conn) ([]protocol.Message, error) {
	var messages []protocol.Message
	for {
		message, err := conn.Read()
		if err != nil {
			return messages, err
		}
		messages = append(messages, message)
	}
}

func TestConn_ExchangesMessages(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a, ws := pair(t)
		b := protocol.NewConn(ws, quiet)

		go func() {
			a.Send(protocol.Registered{Side: sim.Left})
			a.Send(protocol.Start{})
			a.Close("")
		}()
		messages, err := readAll(b)
		b.Close("")

		assert.Equal(t, []protocol.Message{protocol.Registered{Side: sim.Left}, protocol.Start{}}, messages)
		assert.True(t, websocket.IsCloseError(err, websocket.CloseNormalClosure), "%v", err)
	})
}

func TestConn_SkipsWhatItCantRead(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		logger, log := logtest.New()
		conn, other := pairWithLog(t, logger)

		go func() {
			for _, raw := range []string{"m abc 1", "", `{"v":2,"type":"teleport","data":{}}`, `{"v":2,"type":"input","data":{"move":-1}}`} {
				assert.NoError(t, other.WriteMessage(websocket.TextMessage, []byte(raw)))
			}
			other.Close()
		}()
		messages, err := readAll(conn)

		assert.Equal(t, []protocol.Message{protocol.Input{Move: sim.Up}}, messages)
		assert.Error(t, err)
		skipped := log.Find("skipped a message")
		require.Len(t, skipped, 3)
		assert.Equal(t, "WARN", skipped[0]["level"])
		assert.NotEmpty(t, skipped[0]["err"])
	})
}

func TestConn_OtherVersion(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		conn, other := pair(t)

		go func() {
			assert.NoError(t, other.WriteMessage(websocket.TextMessage, []byte(`{"v":99,"type":"input"}`)))
		}()
		_, err := conn.Read()

		assert.ErrorIs(t, err, protocol.ErrVersion)
	})
}

func TestConn_StaysOpenWhenNobodyTalks(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a, ws := pair(t)
		b := protocol.NewConn(ws, quiet)
		var reading sync.WaitGroup
		reading.Go(func() { _, _ = readAll(a) })

		go func() {
			time.Sleep(time.Hour)
			a.Send(protocol.Start{})
		}()
		message, err := b.Read()

		require.NoError(t, err)
		assert.Equal(t, protocol.Start{}, message)
		b.Close("")
		reading.Wait()
	})
}

func TestConn_AnySignOfLifeIsEnough(t *testing.T) {
	const pause = 10 * time.Second
	tests := map[string]struct {
		answersPings bool
		talk         func(*websocket.Conn) error
	}{
		"pongs": {true, func(*websocket.Conn) error { return nil }},
		"pings": {false, func(ws *websocket.Conn) error {
			return ws.WriteControl(websocket.PingMessage, nil, time.Now().Add(time.Second))
		}},
		"messages": {false, func(ws *websocket.Conn) error {
			return ws.WriteMessage(websocket.TextMessage, []byte(`{"v":2,"type":"register","data":{}}`))
		}},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				conn, other := pair(t)
				if !tt.answersPings {
					other.SetPingHandler(func(string) error { return nil })
				}
				go func() { _, _, _ = other.ReadMessage() }()
				broken := make(chan error, 1)
				go func() {
					_, err := readAll(conn)
					broken <- err
				}()

				for range 10 {
					time.Sleep(pause)
					require.NoError(t, tt.talk(other))
				}
				synctest.Wait()

				assert.Empty(t, broken, "still connected")
			})
		})
	}
}

func TestConn_NoticesASilentPeer(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		conn, other := pair(t)
		// It still takes our pings, but doesn't answer them.
		other.SetPingHandler(func(string) error { return nil })
		go func() { _, _, _ = other.ReadMessage() }()
		start := time.Now()

		_, err := conn.Read()

		assert.ErrorContains(t, err, "timeout")
		assert.Equal(t, 15*time.Second, time.Since(start))
	})
}

func TestConn_NoticesAPeerThatStopsReading(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		conn, _ := pair(t)
		start := time.Now()

		conn.Send(protocol.Start{})
		_, err := conn.Read()

		assert.Error(t, err)
		assert.Equal(t, 5*time.Second, time.Since(start))
	})
}

func TestConn_SendNeverBlocks(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		logger, log := logtest.New()
		conn, _ := pairWithLog(t, logger)
		start := time.Now()

		for range 1000 {
			conn.Send(protocol.State{})
		}
		_, err := conn.Read()

		assert.Error(t, err)
		assert.Zero(t, time.Since(start))
		require.NotEmpty(t, log.Find("the other side is too slow, hanging up"))
		assert.Equal(t, "WARN", log.Lines()[0]["level"])
	})
}

func TestConn_UnsendableMessageBreaksTheConnection(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		conn, _ := pair(t)

		conn.Send(protocol.State{Ball: protocol.Point{X: math.NaN()}})
		_, err := conn.Read()

		assert.Error(t, err)
	})
}

func TestConn_CloseTellsTheReason(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		conn, other := pair(t)

		go conn.Close("no shoes, no service")
		_, _, err := other.ReadMessage()

		assert.True(t, websocket.IsCloseError(err, websocket.ClosePolicyViolation), "%v", err)
		assert.ErrorContains(t, err, "no shoes, no service")
	})
}

func TestConn_CloseWaitsForTheLastMessages(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		conn, other := pair(t)
		received := 0
		go func() {
			time.Sleep(time.Second)
			for {
				if _, _, err := other.ReadMessage(); err != nil {
					return
				}
				received++
			}
		}()
		for range 3 {
			conn.Send(protocol.State{})
		}

		conn.Close("")
		synctest.Wait()

		assert.Equal(t, 3, received)
	})
}

func TestConn_CloseGivesUpOnASlowPeer(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		conn, _ := pair(t)
		for range 100 {
			conn.Send(protocol.State{})
		}
		start := time.Now()

		conn.Close("")

		assert.LessOrEqual(t, time.Since(start), 5*time.Second)
	})
}

func TestConn_CloseTwiceAndSendAfterwards(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		conn, other := pair(t)
		other.Close()

		assert.NotPanics(t, func() {
			conn.Close("")
			conn.Close("again")
			conn.Send(protocol.Start{})
		})
	})
}
