package multiplayer

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/gorilla/websocket"
	"github.com/splieth/chaos-pong/chaos"
	_ "github.com/splieth/chaos-pong/chaos/mock"
	"github.com/splieth/chaos-pong/logging/logtest"
	"github.com/splieth/chaos-pong/match"
	"github.com/splieth/chaos-pong/metrics"
	"github.com/splieth/chaos-pong/metrics/metricstest"
	"github.com/splieth/chaos-pong/protocol"
	"github.com/splieth/chaos-pong/protocol/protocoltest"
	"github.com/splieth/chaos-pong/sim"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// newServer returns a server with simulated chaos, a way to connect to it and
// one to shut it down.
func newServer(t *testing.T, tickRate int) (server *Server, dial func() *websocket.Conn, stop func()) {
	t.Helper()
	return newServerWithLog(t, tickRate, quiet)
}

// newServerWithLog is newServer with a server that logs to logger.
func newServerWithLog(t *testing.T, tickRate int, logger *slog.Logger) (server *Server, dial func() *websocket.Conn, stop func()) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	server, err := NewServer(ctx, chaos.DefaultConfig(), match.InfrastructureRules, sim.Levels{}, tickRate, logger, metrics.New())
	require.NoError(t, err)
	t.Cleanup(func() {
		cancel()
		server.Wait()
	})
	return server, protocoltest.Server(t, server), cancel
}

var quiet = slog.New(slog.DiscardHandler)

// peer speaks the protocol and remembers everything it hears.
type peer struct {
	*protocol.Conn

	mu       sync.Mutex
	messages []protocol.Message // without states
	states   []protocol.State
	err      error // why the connection broke
}

func newPeer(t *testing.T, ws *websocket.Conn) *peer {
	p := &peer{Conn: protocol.NewConn(ws, quiet)}
	go func() {
		for {
			message, err := p.Read()
			p.mu.Lock()
			if err != nil {
				p.err = err
				p.mu.Unlock()
				return
			}
			if state, ok := message.(protocol.State); ok {
				p.states = append(p.states, state)
			} else {
				p.messages = append(p.messages, message)
			}
			p.mu.Unlock()
		}
	}()
	t.Cleanup(func() { p.Close("") })
	return p
}

// register returns a peer that has asked for a place in the match.
func register(t *testing.T, dial func() *websocket.Conn) *peer {
	p := newPeer(t, dial())
	p.Send(protocol.Register{})
	synctest.Wait()
	return p
}

// received returns what has arrived since the last call, except for states.
func (p *peer) received() []protocol.Message {
	synctest.Wait()
	p.mu.Lock()
	defer p.mu.Unlock()
	messages := p.messages
	p.messages = nil
	return messages
}

// seen returns the states since the last call.
func (p *peer) seen() []protocol.State {
	synctest.Wait()
	p.mu.Lock()
	defer p.mu.Unlock()
	states := p.states
	p.states = nil
	return states
}

func (p *peer) lastState(t *testing.T) protocol.State {
	t.Helper()
	states := p.seen()
	require.NotEmpty(t, states)
	return states[len(states)-1]
}

func (p *peer) broken() error {
	synctest.Wait()
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.err
}

func registered(side sim.Side) protocol.Message {
	return protocol.Registered{Side: side, Mode: chaos.Simulation, Infrastructure: chaos.Separate}
}

// start is the Start message with the default infrastructure.
func start() protocol.Message {
	full := protocol.Resources{Total: 10, Remaining: 10}
	return protocol.Start{Resources: map[sim.Side]protocol.Resources{sim.Left: full, sim.Right: full}}
}

// --- The match ---

func TestServer_StartsWithTwoPlayers(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		_, dial, _ := newServer(t, 60)

		first := register(t, dial)
		time.Sleep(time.Minute)
		assert.Equal(t, []protocol.Message{registered(sim.Left)}, first.received())
		assert.Empty(t, first.seen(), "no game without a second player")

		second := register(t, dial)
		assert.Equal(t, []protocol.Message{registered(sim.Right), start()}, second.received())
		assert.Equal(t, []protocol.Message{start()}, first.received())

		time.Sleep(time.Second)
		assert.NotEmpty(t, first.seen())
		assert.NotEmpty(t, second.seen())
	})
}

func TestServer_EverybodyMovesTheirOwnPaddle(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		_, dial, _ := newServer(t, 60)
		left, right := register(t, dial), register(t, dial)

		right.Send(protocol.Input{Move: sim.Down})
		left.Send(protocol.State{}) // makes no sense, but does no harm
		time.Sleep(100 * time.Millisecond)
		right.Send(protocol.Input{Move: sim.Stay})
		time.Sleep(100 * time.Millisecond)

		moved := left.lastState(t)
		assert.Zero(t, moved.Left.Y)
		assert.Positive(t, moved.Right.Y)
		assert.Equal(t, moved, right.lastState(t), "both see the same")

		time.Sleep(time.Second)
		assert.Equal(t, moved.Right, left.lastState(t).Right, "it has let go of the key")
	})
}

func TestServer_SendsTheChaosToBoth(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		_, dial, _ := newServer(t, 60)
		left, right := register(t, dial), register(t, dial)
		left.received()
		right.received()

		time.Sleep(20 * time.Second) // nobody moves, so somebody has to miss

		hits := left.received()
		require.NotEmpty(t, hits)
		assert.Equal(t, hits, right.received())
		score := left.lastState(t).Score
		assert.InDelta(t, score.Left+score.Right, len(hits), 1, "one hit per miss, the last may be on its way")
		first := hits[0].(protocol.Hit)
		assert.True(t, first.Success)
		assert.NotEmpty(t, first.Target)
		assert.Equal(t, protocol.Resources{Total: 10, Remaining: 9}, first.Resources[first.Player])
	})
}

func TestServer_TickRate(t *testing.T) {
	for _, tickRate := range []int{60, 20} {
		synctest.Test(t, func(t *testing.T) {
			_, dial, _ := newServer(t, tickRate)
			left, right := register(t, dial), register(t, dial)
			left.seen()

			right.Send(protocol.Input{Move: sim.Down})
			time.Sleep(time.Second / 2)

			states := left.seen()
			assert.InDelta(t, tickRate/2, len(states), 1)
			last := states[len(states)-1]
			assert.InDelta(t, sim.TicksPerSecond/2, last.Tick, 3)
			assert.InDelta(t, 300, last.Right.Y, 30, "the game speed stays the same")
		})
	}
}

func TestNewServer_Invalid(t *testing.T) {
	for _, tickRate := range []int{-1, 0, 7, 120} {
		_, err := NewServer(t.Context(), chaos.DefaultConfig(), match.InfrastructureRules, sim.Levels{}, tickRate, quiet, metrics.New())
		assert.ErrorContains(t, err, "has to divide 60")
	}

	cfg := chaos.DefaultConfig()
	cfg.Mode = chaos.Live
	_, err := NewServer(t.Context(), cfg, match.InfrastructureRules, sim.Levels{}, 60, quiet, metrics.New())
	assert.ErrorContains(t, err, "start with -live to allow it")
}

// --- Coming and going ---

func TestNewServer_Levels(t *testing.T) {
	server, err := NewServer(t.Context(), chaos.DefaultConfig(), match.InfrastructureRules, sim.Levels{Max: 3, Points: 1}, 60, quiet, metrics.New())
	require.NoError(t, err)
	m, err := server.newMatch(quiet)
	require.NoError(t, err)
	defer m.Close()

	m.Game.Score = sim.Score{Left: 1}
	assert.Equal(t, 2, m.Game.Level())
}

func TestServer_TurnsAwayTheThirdPlayer(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		_, dial, _ := newServer(t, 60)
		first, second := register(t, dial), register(t, dial)
		first.received()
		second.received()

		third := register(t, dial)

		assert.Empty(t, third.received())
		assert.ErrorContains(t, third.broken(), "both sides are taken")
		assert.Empty(t, first.received())
		assert.Empty(t, second.received())
	})
}

func TestServer_ReplacesAPlayerWhoLeaves(t *testing.T) {
	for name, leaver := range map[string]int{"left": 0, "right": 1} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				_, dial, _ := newServer(t, 60)
				players := []*peer{register(t, dial), register(t, dial)}
				leaves, stays := players[leaver], players[1-leaver]
				time.Sleep(time.Second)
				stays.received()

				leaves.Close("")
				assert.Equal(t, []protocol.Message{protocol.End{}}, stays.received())
				stays.seen()
				time.Sleep(time.Second)
				assert.Empty(t, stays.seen(), "the game has stopped")

				replacement := register(t, dial)
				assert.Equal(t, []protocol.Message{registered(sim.Side(name)), start()}, replacement.received())
				assert.Equal(t, []protocol.Message{start()}, stays.received())
				time.Sleep(time.Second / 2)
				assert.LessOrEqual(t, stays.lastState(t).Tick, uint64(30), "it is a new game")
			})
		})
	}
}

func TestServer_NoticesAPlayerWhoVanishes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		_, dial, _ := newServer(t, 60)
		stays := register(t, dial)
		vanishes := dial()
		go func() {
			_ = vanishes.WriteMessage(websocket.TextMessage, []byte(`{"v":2,"type":"register","data":{}}`))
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
		_, dial, _ := newServer(t, 60)
		peers := make([]*peer, 10)
		for i := range peers {
			peers[i] = newPeer(t, dial())
		}

		var sending sync.WaitGroup
		for _, p := range peers {
			sending.Go(func() { p.Send(protocol.Register{}) })
		}
		sending.Wait()

		sides := map[sim.Side]int{}
		for _, p := range peers {
			for _, message := range p.received() {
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
		"another version":     {`{"v":99,"type":"register"}`, "got 99, want 2", 0},
		"input first":         {`{"v":2,"type":"input","data":{"move":1}}`, "register first", 0},
		"nothing readable":    {"hello", "register first", registerTimeout},
		"a very long message": {strings.Repeat("a", maxMessageSize+1), "too big", 0},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				server, dial, _ := newServer(t, 60)
				ws := dial()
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

// --- When things go wrong ---

func TestServer_MatchCannotStart(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		server, dial, _ := newServer(t, 60)
		working := server.newMatch
		attempts := 0
		server.newMatch = func(logger *slog.Logger) (*match.Match, error) {
			attempts++
			if attempts > 10 {
				return working(logger) // or the test would never end
			}
			return nil, errors.New("no permission")
		}

		for _, p := range []*peer{register(t, dial), register(t, dial)} {
			assert.ErrorContains(t, p.broken(), "the match couldn't start")
		}
		assert.Equal(t, 1, attempts)

		server.newMatch = working
		register(t, dial)
		assert.Contains(t, register(t, dial).received(), start(), "the next ones can play")
	})
}

// stubbornChaos needs a while, even after it was cancelled.
type stubbornChaos struct{}

const stubbornness = 3 * time.Second

func (stubbornChaos) Trigger(ctx context.Context, _ chaos.Event) chaos.Result {
	<-ctx.Done()
	time.Sleep(stubbornness)
	return chaos.Failed("i-1", ctx.Err().Error())
}

func (stubbornChaos) Status(context.Context) (chaos.Status, error) {
	return chaos.Status{Mode: chaos.Live}, nil
}

func (stubbornChaos) Close() error { return nil }

func TestServer_NextMatchWaitsForTheChaos(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		server, dial, _ := newServer(t, 60)
		server.newMatch = func(*slog.Logger) (*match.Match, error) {
			return match.New(sim.New(1, sim.Levels{}), stubbornChaos{}, match.InfrastructureRules, quiet)
		}
		stays, leaves := register(t, dial), register(t, dial)
		time.Sleep(10 * time.Second) // long enough for a miss
		stays.received()

		leaves.Close("")
		replacement := register(t, dial)
		assert.Equal(t, []protocol.Message{registered(sim.Right)}, replacement.received())

		time.Sleep(stubbornness * 10)
		messages := stays.received()
		assert.IsType(t, protocol.Hit{}, messages[0], "no hit gets lost")
		assert.Equal(t, []protocol.Message{protocol.End{}, protocol.Start{}}, withoutHits(messages))
		assert.Equal(t, protocol.Start{}, replacement.received()[0], "the old match is none of its business")
	})
}

func withoutHits(messages []protocol.Message) []protocol.Message {
	return slices.DeleteFunc(slices.Clone(messages), func(message protocol.Message) bool {
		_, isHit := message.(protocol.Hit)
		return isHit
	})
}

func TestServer_ShutsDown(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		server, dial, stop := newServer(t, 60)
		server.newMatch = func(*slog.Logger) (*match.Match, error) {
			return match.New(sim.New(1, sim.Levels{}), stubbornChaos{}, match.InfrastructureRules, quiet)
		}
		left, right, silent := register(t, dial), register(t, dial), newPeer(t, dial())
		time.Sleep(9 * time.Second) // long enough for a miss
		start := time.Now()

		stop()
		server.Wait()

		assert.GreaterOrEqual(t, time.Since(start), stubbornness, "it waits for the chaos")
		for _, p := range []*peer{left, right, silent} {
			assert.ErrorContains(t, p.broken(), "the server is shutting down")
		}
		response := httptest.NewRecorder()
		server.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/", nil))
		assert.Equal(t, http.StatusServiceUnavailable, response.Code)
	})
}

func TestServer_NoNewMatchWhileShuttingDown(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		server, dial, stop := newServer(t, 60)
		matches := 0
		server.newMatch = func(*slog.Logger) (*match.Match, error) {
			matches++
			return match.New(sim.New(1, sim.Levels{}), nil, match.InfrastructureRules, quiet)
		}
		register(t, dial)
		// This one doesn't read, so it takes a while to get rid of it.
		slow := dial()
		go func() { _ = slow.WriteMessage(websocket.TextMessage, []byte(`{"v":2,"type":"register","data":{}}`)) }()
		synctest.Wait()

		stop()
		server.Wait()

		assert.Equal(t, 1, matches)
	})
}

// --- Logging ---

func TestServer_LogsWhoPlaysWhichMatch(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		logger, log := logtest.New()
		server, dial, stop := newServerWithLog(t, 60, logger)
		assert.Empty(t, log.Find("stage opened")[0]["match"], "the server tries the chaos before any match")

		register(t, dial)
		register(t, dial)
		assert.ErrorContains(t, register(t, dial).broken(), "both sides are taken")
		time.Sleep(20 * time.Second) // nobody moves, so somebody has to miss
		stop()
		server.Wait()

		connected, joined := log.Find("connected"), log.Find("joined")
		require.Len(t, connected, 3)
		require.Len(t, joined, 2)
		left, right, third := connected[0]["conn"], connected[1]["conn"], connected[2]["conn"]
		assert.Len(t, map[any]bool{left: true, right: true, third: true}, 3, "everybody has their own ID")
		assert.NotEmpty(t, connected[0]["remote"])
		assert.Equal(t, map[string]any{"conn": left, "player": "left"}, joined[0].Attrs())
		assert.Equal(t, map[string]any{"conn": right, "player": "right"}, joined[1].Attrs())
		assert.Equal(t, map[string]any{"conn": third}, log.Find("turned away, both sides are taken")[0].Attrs())

		started := log.Find("match started")
		require.Len(t, started, 1)
		id := started[0]["match"]
		assert.Regexp(t, `^[0-9a-f]{8}$`, id)
		assert.Equal(t, map[string]any{"left": left, "right": right}, started[0]["conns"])

		hits := log.Find("chaos")
		require.NotEmpty(t, hits)
		for _, hit := range hits {
			assert.Equal(t, id, hit["match"])
			assert.Contains(t, []any{"left", "right"}, hit["player"])
		}
		over := log.Find("match over")
		require.Len(t, over, 1)
		assert.Equal(t, id, over[0]["match"])
		score := over[0]["score"].(map[string]any)
		assert.InDelta(t, len(hits), score["left"].(float64)+score["right"].(float64), 1, "the last hit may have been cancelled")

		gone := log.Find("disconnected")
		require.Len(t, gone, 2)
		for _, line := range gone {
			assert.Contains(t, []any{left, right}, line["conn"])
			assert.NotEmpty(t, line["player"])
			assert.NotEmpty(t, line["err"])
		}
	})
}

func TestServer_EveryMatchHasItsOwnID(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		logger, log := logtest.New()
		_, dial, _ := newServerWithLog(t, 60, logger)
		register(t, dial)
		leaves := register(t, dial)

		leaves.Close("")
		synctest.Wait()
		register(t, dial)

		started := log.Find("match started")
		require.Len(t, started, 2)
		assert.NotEqual(t, started[0]["match"], started[1]["match"])
		assert.Equal(t, started[0]["conns"].(map[string]any)["left"], started[1]["conns"].(map[string]any)["left"])
		assert.NotEqual(t, started[0]["conns"].(map[string]any)["right"], started[1]["conns"].(map[string]any)["right"])
	})
}

func TestServer_LogsWhyAMatchCannotStart(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		logger, log := logtest.New()
		server, dial, _ := newServerWithLog(t, 60, logger)
		server.newMatch = func(*slog.Logger) (*match.Match, error) {
			return nil, errors.Join(errors.New("no permission"), errors.New("no region"))
		}

		register(t, dial)
		register(t, dial)

		lines := log.Find("the match can't start")
		require.Len(t, lines, 2, "one line per problem")
		assert.Equal(t, "ERROR", lines[0]["level"])
		assert.Equal(t, "no permission", lines[0]["err"])
		assert.Equal(t, "no region", lines[1]["err"])
		assert.NotEmpty(t, lines[0]["match"])
	})
}

func TestServer_LogsStrangePlayers(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		logger, log := logtest.New()
		_, dial, _ := newServerWithLog(t, 60, logger)

		player := register(t, dial)
		player.Send(protocol.State{})
		stranger := newPeer(t, dial())
		stranger.Send(protocol.Input{})
		synctest.Wait()

		unexpected := log.Find("unexpected message")
		require.Len(t, unexpected, 1)
		assert.Equal(t, "WARN", unexpected[0]["level"])
		assert.Equal(t, "protocol.State", unexpected[0]["type"])
		assert.Equal(t, "left", unexpected[0]["player"])
		refused := log.Find("didn't register")
		require.Len(t, refused, 1)
		assert.Equal(t, "WARN", refused[0]["level"])
		assert.Equal(t, "register first", refused[0]["err"])
		assert.NotEqual(t, unexpected[0]["conn"], refused[0]["conn"])
	})
}

// --- Metrics ---

func TestServer_CountsPlayersAndMatches(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		server, dial, _ := newServer(t, 60)
		scrape := func() metricstest.Samples {
			synctest.Wait()
			return metricstest.Scrape(t, server.metrics.Handler())
		}
		samples := scrape()
		assert.Contains(t, samples, `chaos_pong_players_connected`)
		assert.Zero(t, samples[`chaos_pong_players_connected`])

		stays := register(t, dial)
		samples = scrape()
		assert.Equal(t, 1.0, samples[`chaos_pong_players_connected`])
		assert.Zero(t, samples[`chaos_pong_matches_started_total`], "one player is no match")

		leaves := register(t, dial)
		time.Sleep(20 * time.Second) // nobody moves, so somebody has to miss
		samples = scrape()
		assert.Equal(t, 2.0, samples[`chaos_pong_players_connected`])
		assert.Equal(t, 1.0, samples[`chaos_pong_matches_started_total`])
		assert.Equal(t, 1.0, samples[`chaos_pong_matches_running`])
		assert.Positive(t, samples[`chaos_pong_ball_speed`])
		score := stays.lastState(t).Score
		assert.Positive(t, score.Left+score.Right)
		assert.Equal(t, float64(score.Left), samples[`chaos_pong_score{player="left"}`])
		assert.Equal(t, float64(score.Right), samples[`chaos_pong_score{player="right"}`])
		remaining := samples[`chaos_pong_resources_remaining{player="left"}`] + samples[`chaos_pong_resources_remaining{player="right"}`]
		assert.InDelta(t, 20-score.Left-score.Right, remaining, 1, "one resource per miss, the last hit may be on its way")

		leaves.Close("")
		time.Sleep(time.Second)
		samples = scrape()
		assert.Equal(t, 1.0, samples[`chaos_pong_players_connected`])
		assert.Zero(t, samples[`chaos_pong_matches_running`])
		assert.Equal(t, float64(score.Left), samples[`chaos_pong_score{player="left"}`], "the result stays on the board")

		register(t, dial)
		samples = scrape()
		assert.Equal(t, 2.0, samples[`chaos_pong_matches_started_total`])
		assert.Zero(t, samples[`chaos_pong_score{player="left"}`]+samples[`chaos_pong_score{player="right"}`])
		assert.Equal(t, 20.0, samples[`chaos_pong_resources_remaining{player="left"}`]+samples[`chaos_pong_resources_remaining{player="right"}`],
			"the next match has its own stage")
	})
}

// --- The end of a match ---

// ends returns the End messages among messages.
func ends(messages []protocol.Message) []protocol.End {
	var all []protocol.End
	for _, message := range messages {
		if end, ok := message.(protocol.End); ok {
			all = append(all, end)
		}
	}
	return all
}

func TestServer_EndsTheMatch(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		server, dial, _ := newServer(t, 60)
		suddenDeath(server, sim.Levels{})
		left, right := register(t, dial), register(t, dial)
		left.received()
		right.received()
		// Before the end, so it doesn't count.
		left.Send(protocol.Rematch{})
		right.Send(protocol.Rematch{})
		time.Sleep(time.Second / 2)
		assert.Empty(t, left.received(), "no new match")

		time.Sleep(20 * time.Second)

		messages := left.received()
		assert.Equal(t, messages, right.received())
		require.Len(t, ends(messages), 1)
		end := ends(messages)[0]
		assert.NotEmpty(t, end.Winner)
		assert.Equal(t, title(end.Winner.Other())+" has no infrastructure left", end.Reason)
		hit, ok := messages[0].(protocol.Hit)
		require.True(t, ok, "the hit decides it")
		assert.Equal(t, end.Winner.Other(), hit.Player)

		left.seen()
		time.Sleep(time.Second)
		assert.Empty(t, left.seen(), "nothing moves anymore")

		right.Send(protocol.Rematch{})
		time.Sleep(time.Second)
		assert.Empty(t, left.received(), "the left one asked too early")

		left.Send(protocol.Rematch{})
		time.Sleep(time.Second)
		full := protocol.Resources{Total: 1, Remaining: 1}
		want := protocol.Start{Resources: map[sim.Side]protocol.Resources{sim.Left: full, sim.Right: full}}
		assert.Equal(t, []protocol.Message{want}, left.received())
		assert.Equal(t, []protocol.Message{want}, right.received())
		assert.NotEmpty(t, left.seen(), "a new game")
	})
}

func TestServer_PlayerLeavesAfterTheEnd(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		server, dial, _ := newServer(t, 60)
		suddenDeath(server, sim.Levels{})
		left, right := register(t, dial), register(t, dial)
		time.Sleep(20 * time.Second)
		require.Len(t, ends(right.received()), 1)

		left.Close("")

		assert.Equal(t, []protocol.End{{}}, ends(right.received()), "called off, no rematch")
	})
}

func TestServer_LogsTheEnd(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		logger, log := logtest.New()
		server, dial, _ := newServerWithLog(t, 60, logger)
		suddenDeath(server, sim.Levels{})
		left, right := register(t, dial), register(t, dial)
		time.Sleep(20 * time.Second)

		left.Send(protocol.Rematch{})
		right.Send(protocol.Rematch{})
		time.Sleep(time.Second)

		won := log.Find("match won")
		require.Len(t, won, 1)
		assert.NotEmpty(t, won[0]["match"])
		over := log.Find("match over")
		require.Len(t, over, 1)
		assert.Equal(t, "rematch", over[0]["why"])
		assert.Equal(t, won[0]["match"], over[0]["match"])
		assert.Len(t, log.Find("match started"), 2)
	})
}
