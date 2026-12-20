package multiplayer

import (
	"context"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/gorilla/websocket"
	"github.com/splieth/chaos-pong/chaos"
	"github.com/splieth/chaos-pong/logging/logtest"
	"github.com/splieth/chaos-pong/match"
	"github.com/splieth/chaos-pong/protocol"
	"github.com/splieth/chaos-pong/protocol/protocoltest"
	"github.com/splieth/chaos-pong/sim"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// connect returns a connection to a server that behaves like serve.
func connect(t *testing.T, serve func(*protocol.Conn)) *protocol.Conn {
	t.Helper()
	dial := protocoltest.Server(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ws, err := upgrader.Upgrade(w, r, nil)
		if !assert.NoError(t, err) {
			return
		}
		conn := protocol.NewConn(ws, quiet)
		defer conn.Close("")
		serve(conn)
	}))
	conn := protocol.NewConn(dial(), quiet)
	t.Cleanup(func() { conn.Close("") })
	return conn
}

func TestJoin(t *testing.T) {
	tests := map[string]struct {
		answer func(*protocol.Conn)
		side   sim.Side
		err    string
	}{
		"accepted": {
			answer: func(conn *protocol.Conn) { conn.Send(protocol.Registered{Side: sim.Right, Mode: chaos.DryRun}) },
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

				client, err := Join(conn, quiet)

				if tt.err != "" {
					assert.ErrorContains(t, err, tt.err)
					return
				}
				require.NoError(t, err)
				assert.Equal(t, tt.side, client.Side())
				assert.Equal(t, chaos.DryRun, client.View().Status.Mode, "known before the match starts")
			})
		})
	}
}

func TestClient_OnlySendsChanges(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		received := make(chan protocol.Message, 100)
		conn := connect(t, func(conn *protocol.Conn) {
			defer close(received)
			conn.Send(protocol.Registered{Side: sim.Right})
			for {
				message, err := conn.Read()
				if err != nil {
					return
				}
				received <- message
			}
		})
		client, err := Join(conn, quiet)
		require.NoError(t, err)

		for _, in := range []sim.Input{{}, {Left: sim.Up}, {Left: sim.Up}, {}, {Right: sim.Down}, {Left: sim.Up, Right: sim.Down}} {
			client.Step(in)
		}
		conn.Close("")

		var got []protocol.Message
		for message := range received {
			got = append(got, message)
		}
		assert.Equal(t, []protocol.Message{
			protocol.Register{},
			protocol.Input{Move: sim.Up}, protocol.Input{Move: sim.Stay},
			protocol.Input{Move: sim.Down}, protocol.Input{Move: sim.Up},
		}, got)
	})
}

func TestClient_ConnectionLost(t *testing.T) {
	tests := map[string]struct {
		lose   func(server, client *protocol.Conn)
		notice string
	}{
		"with a reason":    {func(server, _ *protocol.Conn) { server.Close("no cheating") }, "Connection lost: no cheating"},
		"without a reason": {func(server, _ *protocol.Conn) { server.Close("") }, "Connection lost"},
		"just gone":        {func(_, client *protocol.Conn) { client.Close("") }, "Connection lost"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				servers := make(chan *protocol.Conn, 1)
				conn := connect(t, func(conn *protocol.Conn) {
					conn.Send(protocol.Registered{Side: sim.Left})
					servers <- conn
					for {
						if _, err := conn.Read(); err != nil {
							return
						}
					}
				})
				client, err := Join(conn, quiet)
				require.NoError(t, err)

				tt.lose(<-servers, conn)
				synctest.Wait()

				assert.Equal(t, tt.notice, client.View().Notice)
			})
		})
	}
}

// --- Two clients and a server ---

// join returns a client the way the real program creates it.
func join(t *testing.T, dial func() *websocket.Conn) *Client {
	t.Helper()
	conn := protocol.NewConn(dial(), quiet)
	t.Cleanup(func() { conn.Close("") })
	client, err := Join(conn, quiet)
	require.NoError(t, err)
	return client
}

// play lets both clients run for a while and returns the hits each of them got.
func play(left, right *Client, duration time.Duration, leftKeys, rightKeys sim.Input) (leftHits, rightHits []match.Hit) {
	for range duration * sim.TicksPerSecond / time.Second {
		leftHits = append(leftHits, left.Step(leftKeys)...)
		rightHits = append(rightHits, right.Step(rightKeys)...)
		time.Sleep(time.Second / sim.TicksPerSecond)
		synctest.Wait()
	}
	return leftHits, rightHits
}

func TestTwoClients_PlayTheSameMatch(t *testing.T) {
	for _, tickRate := range []int{60, 20} {
		synctest.Test(t, func(t *testing.T) {
			_, dial, _ := newServer(t, tickRate)
			left := join(t, dial)
			assert.Equal(t, "You play on the left, waiting for another player", left.View().Notice)
			right := join(t, dial)
			synctest.Wait()
			assert.Empty(t, left.View().Notice)
			assert.Equal(t, sim.New(0, sim.Levels{}).View(), left.View().Field)

			// The right player may use W and S as well.
			play(left, right, time.Second/2, sim.Input{}, sim.Input{Left: sim.Down})

			for _, view := range []match.View{left.View(), right.View()} {
				assert.Zero(t, view.Field.Left.Y)
				assert.InDelta(t, 300, view.Field.Right.Y, 100, "at most ten ticks late")
				assert.Equal(t, map[string]chaos.Resources{
					"left": {Total: 10, Remaining: 10}, "right": {Total: 10, Remaining: 10},
				}, view.Status.Players)
			}

			// Nobody moves, so somebody has to miss.
			leftHits, rightHits := play(left, right, 20*time.Second, sim.Input{}, sim.Input{})

			require.NotEmpty(t, leftHits)
			assert.Equal(t, leftHits, rightHits)
			view := left.View()
			assert.Equal(t, leftHits, view.Hits)
			assert.Equal(t, view, right.View())
			for _, side := range []sim.Side{sim.Left, sim.Right} {
				left := view.Status.Players[string(side)]
				assert.Equal(t, view.Damage(side), left.Total-left.Remaining)
			}
		})
	}
}

func TestTwoClients_OneLeaves(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		_, dial, _ := newServer(t, 60)
		left, right := join(t, dial), join(t, dial)
		play(left, right, 20*time.Second, sim.Input{}, sim.Input{})
		require.NotEmpty(t, left.View().Hits)

		right.conn.Close("")
		synctest.Wait()
		assert.Equal(t, "The other player left, waiting for a new one", left.View().Notice)
		assert.NotEmpty(t, left.View().Hits, "there is time to look at the damage")

		right = join(t, dial)
		play(left, right, time.Second/2, sim.Input{}, sim.Input{})
		view := left.View()
		assert.Empty(t, view.Notice)
		assert.Empty(t, view.Hits)
		assert.Equal(t, sim.Score{}, view.Field.Score)
	})
}

func TestTwoClients_ServerStops(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		_, dial, stop := newServer(t, 60)
		left, right := join(t, dial), join(t, dial)
		play(left, right, time.Second, sim.Input{}, sim.Input{})

		stop()
		synctest.Wait()

		for _, client := range []*Client{left, right} {
			assert.Equal(t, "Connection lost: the server is shutting down", client.View().Notice)
			assert.NotPanics(t, func() { client.Step(sim.Input{Left: sim.Up}) })
		}
	})
}

func TestClient_LogsHits(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		conn := connect(t, func(conn *protocol.Conn) {
			conn.Send(protocol.Registered{Side: sim.Left})
			conn.Send(protocol.Hit{Player: sim.Right, Success: true, Target: "i-1", Message: "Terminated instance"})
			conn.Send(protocol.Hit{Player: sim.Left, Message: "access denied"})
			conn.Send(protocol.Registered{})
			_, _ = conn.Read() // until the client hangs up
		})
		logger, log := logtest.New()
		_, err := Join(conn, logger)
		require.NoError(t, err)
		synctest.Wait()

		hits := log.Find("chaos")
		require.Len(t, hits, 2)
		assert.Equal(t, "INFO", hits[0]["level"])
		assert.Equal(t, map[string]any{
			"player": "right", "target": "i-1", "success": true, "message": "Terminated instance",
		}, hits[0].Attrs())
		assert.Equal(t, "WARN", hits[1]["level"])
		assert.Equal(t, map[string]any{"player": "left", "success": false, "message": "access denied"}, hits[1].Attrs())

		unexpected := log.Find("unexpected message")
		require.Len(t, unexpected, 1)
		assert.Equal(t, "protocol.Registered", unexpected[0]["type"])

		conn.Close("")
		synctest.Wait()
		assert.Len(t, log.Find("disconnected"), 1)
	})
}

func TestClient_Rematch(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		received := make(chan protocol.Message, 100)
		server := make(chan *protocol.Conn, 1)
		conn := connect(t, func(conn *protocol.Conn) {
			defer close(received)
			conn.Send(protocol.Registered{Side: sim.Left})
			server <- conn
			for {
				message, err := conn.Read()
				if err != nil {
					return
				}
				received <- message
			}
		})
		client, err := Join(conn, quiet)
		require.NoError(t, err)
		other := <-server

		other.Send(protocol.Start{})
		synctest.Wait()
		client.Rematch() // too early
		won := protocol.End{Winner: sim.Right, Reason: "Left has no infrastructure left"}
		other.Send(won)
		synctest.Wait()
		assert.Equal(t, match.Outcome{Winner: sim.Right, Reason: won.Reason}, client.View().Outcome)
		assert.Empty(t, client.View().Notice)

		client.Rematch()
		client.Rematch() // once is enough
		assert.Equal(t, "Waiting for the other player", client.View().Notice)
		other.Send(protocol.Start{})
		synctest.Wait()
		assert.False(t, client.View().Over())
		assert.Empty(t, client.View().Notice)

		other.Send(won)
		other.Send(protocol.End{}) // and then the other one leaves
		synctest.Wait()
		assert.False(t, client.View().Over(), "no rematch without the other player")
		assert.Equal(t, "The other player left, waiting for a new one", client.View().Notice)
		client.Rematch()

		conn.Close("")
		var got []protocol.Message
		for message := range received {
			got = append(got, message)
		}
		assert.Equal(t, []protocol.Message{protocol.Register{}, protocol.Rematch{}}, got)
	})
}

// suddenDeath gives every player a single resource, so the first miss decides
// the match.
func suddenDeath(server *Server, levels sim.Levels) {
	cfg := chaos.DefaultConfig()
	cfg.Logger = quiet
	cfg.Providers = map[string]chaos.ProviderConfig{
		"mock": {Enabled: true, Options: map[string]string{"instances": "1", "volumes": "0", "databases": "0"}},
	}
	server.newMatch = func(logger *slog.Logger) (*match.Match, error) {
		engine, err := chaos.NewEngine(context.Background(), cfg, string(sim.Left), string(sim.Right))
		if err != nil {
			return nil, err
		}
		return match.New(sim.New(1, levels), engine, match.InfrastructureRules, logger)
	}
}

func TestTwoClients_Rematch(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		server, dial, _ := newServer(t, 60)
		suddenDeath(server, sim.Levels{Max: 3, Points: 1})
		left, right := join(t, dial), join(t, dial)

		play(left, right, 20*time.Second, sim.Input{}, sim.Input{})

		view := left.View()
		require.True(t, view.Over())
		assert.Equal(t, view.Outcome, right.View().Outcome)
		loser := view.Outcome.Winner.Other()
		assert.Equal(t, title(loser)+" has no infrastructure left", view.Outcome.Reason)
		assert.Equal(t, 1, view.Damage(loser))
		field := view.Field
		assert.Equal(t, 1, points(field.Score, view.Outcome.Winner), "the last point is on screen")
		assert.Equal(t, 2, field.Level, "the point raised it")
		play(left, right, time.Second, sim.Input{Left: sim.Down}, sim.Input{Left: sim.Down})
		assert.Equal(t, field, left.View().Field, "the game stands still")

		left.Rematch()
		play(left, right, time.Second, sim.Input{}, sim.Input{})
		assert.True(t, left.View().Over(), "the other one has to want it too")
		assert.Equal(t, "Waiting for the other player", left.View().Notice)

		right.Rematch()
		play(left, right, time.Second, sim.Input{}, sim.Input{})
		for _, client := range []*Client{left, right} {
			view := client.View()
			assert.False(t, view.Over())
			assert.Empty(t, view.Hits)
			assert.Empty(t, view.Notice)
			assert.Equal(t, 1, view.Field.Level, "a new match starts at the bottom")
			assert.Equal(t, map[string]chaos.Resources{
				"left": {Total: 1, Remaining: 1}, "right": {Total: 1, Remaining: 1},
			}, view.Status.Players)
		}
	})
}

func title(side sim.Side) string {
	return strings.ToUpper(string(side[0])) + string(side[1:])
}

func points(score sim.Score, side sim.Side) int {
	if side == sim.Left {
		return score.Left
	}
	return score.Right
}

func TestClient_ShowsTheLastStateAtTheEnd(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		server := make(chan *protocol.Conn, 1)
		conn := connect(t, func(conn *protocol.Conn) {
			conn.Send(protocol.Registered{Side: sim.Left})
			server <- conn
			for {
				if _, err := conn.Read(); err != nil {
					return // the client hung up
				}
			}
		})
		client, err := Join(conn, quiet)
		require.NoError(t, err)
		other := <-server

		other.Send(protocol.Start{})
		for tick := uint64(1); tick <= 10; tick++ {
			state := protocol.State{Tick: tick}
			if tick == 10 {
				state.Score.Right = 1 // the deciding point
			}
			other.Send(state)
			synctest.Wait()
			client.Step(sim.Input{})
		}
		assert.Zero(t, client.View().Field.Score.Right, "a moment late")

		other.Send(protocol.End{Winner: sim.Right})
		synctest.Wait()
		client.Step(sim.Input{})

		assert.Equal(t, 1, client.View().Field.Score.Right)
	})
}
