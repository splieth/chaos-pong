package metrics

import (
	"context"
	"errors"
	"flag"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/splieth/chaos-pong/chaos"
	_ "github.com/splieth/chaos-pong/chaos/mock"
	"github.com/splieth/chaos-pong/logging/logtest"
	"github.com/splieth/chaos-pong/match"
	"github.com/splieth/chaos-pong/metrics/metricstest"
	"github.com/splieth/chaos-pong/sim"
	"github.com/splieth/chaos-pong/sim/geom"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var quiet = slog.New(slog.DiscardHandler)

// fakeChaos answers every event with the next of its results.
type fakeChaos struct {
	mu      sync.Mutex
	results []chaos.Result
	status  chaos.Status
	err     error // of Status
}

func (f *fakeChaos) Trigger(context.Context, chaos.Event) chaos.Result {
	f.mu.Lock()
	defer f.mu.Unlock()
	result := f.results[0]
	f.results = f.results[1:]
	return result
}

func (f *fakeChaos) Status(context.Context) (chaos.Status, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.status, f.err
}

func (f *fakeChaos) Close() error { return nil }

func (f *fakeChaos) set(status chaos.Status, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.status, f.err = status, err
}

// resources is the status of a live match on separate infrastructure.
func resources(left, right chaos.Resources) chaos.Status {
	return chaos.Status{
		Mode:           chaos.Live,
		Infrastructure: chaos.Separate,
		Players:        map[string]chaos.Resources{"left": left, "right": right},
	}
}

func watch(t *testing.T, m *Metrics, engine match.Chaos) *Match {
	t.Helper()
	pong, err := match.New(sim.New(1, sim.Levels{}), engine, match.InfrastructureRules, quiet)
	require.NoError(t, err)
	return m.Watch(pong)
}

// miss plays until side misses the ball and the chaos is over.
func miss(w *Match, side sim.Side) {
	for before := w.Game.Score; w.Game.Score == before; {
		if side == sim.Left {
			w.Game.Ball.Pos, w.Game.Ball.Dir = geom.Vector{X: 1, Y: 300}, geom.Vector{X: -1}
		} else {
			w.Game.Ball.Pos, w.Game.Ball.Dir = geom.Vector{X: sim.FieldWidth - sim.BallSize - 1, Y: 300}, geom.Vector{X: 1}
		}
		w.Step(sim.Input{})
	}
	synctest.Wait()
	w.Step(sim.Input{})
}

func scrape(t *testing.T, m *Metrics) metricstest.Samples {
	t.Helper()
	return metricstest.Scrape(t, m.Handler())
}

// named returns the samples of one metric.
func named(samples metricstest.Samples, name string) metricstest.Samples {
	found := metricstest.Samples{}
	for series, value := range samples {
		if series == name || strings.HasPrefix(series, name+"{") {
			found[series] = value
		}
	}
	return found
}

func TestNew_StartsAtZero(t *testing.T) {
	assert.Equal(t, metricstest.Samples{
		`chaos_pong_matches_started_total`:                0,
		`chaos_pong_matches_running`:                      0,
		`chaos_pong_ball_speed`:                           0,
		`chaos_pong_level`:                                0,
		`chaos_pong_points_total{player="left"}`:          0,
		`chaos_pong_points_total{player="right"}`:         0,
		`chaos_pong_score{player="left"}`:                 0,
		`chaos_pong_score{player="right"}`:                0,
		`chaos_pong_chaos_rejected_total{player="left"}`:  0,
		`chaos_pong_chaos_rejected_total{player="right"}`: 0,
	}, scrape(t, New()), "nothing about players, chaos or the Go runtime")
}

func TestWatch_CountsMatches(t *testing.T) {
	m := New()

	first := watch(t, m, nil)
	samples := scrape(t, m)
	assert.Equal(t, 1.0, samples[`chaos_pong_matches_started_total`])
	assert.Equal(t, 1.0, samples[`chaos_pong_matches_running`])

	first.Close()
	first.Close()
	samples = scrape(t, m)
	assert.Equal(t, 1.0, samples[`chaos_pong_matches_started_total`])
	assert.Zero(t, samples[`chaos_pong_matches_running`], "closing twice counts once")

	watch(t, m, nil)
	samples = scrape(t, m)
	assert.Equal(t, 2.0, samples[`chaos_pong_matches_started_total`])
	assert.Equal(t, 1.0, samples[`chaos_pong_matches_running`])
}

func TestStep_CountsPoints(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := New()
		w := watch(t, m, nil)

		miss(w, sim.Left)
		miss(w, sim.Left)
		miss(w, sim.Right)

		samples := scrape(t, m)
		assert.Equal(t, 1.0, samples[`chaos_pong_points_total{player="left"}`])
		assert.Equal(t, 2.0, samples[`chaos_pong_points_total{player="right"}`], "the other one gets the point")
		assert.Equal(t, 1.0, samples[`chaos_pong_score{player="left"}`])
		assert.Equal(t, 2.0, samples[`chaos_pong_score{player="right"}`])

		w.Close()
		assert.Equal(t, 2.0, scrape(t, m)[`chaos_pong_score{player="right"}`], "the result stays on the board")

		next := watch(t, m, nil)
		miss(next, sim.Right)
		samples = scrape(t, m)
		assert.Equal(t, 1.0, samples[`chaos_pong_score{player="left"}`], "every match starts at 0:0")
		assert.Zero(t, samples[`chaos_pong_score{player="right"}`])
		assert.Equal(t, 2.0, samples[`chaos_pong_points_total{player="left"}`], "points add up over the matches")
		assert.Equal(t, 2.0, samples[`chaos_pong_points_total{player="right"}`])
	})
}

func TestStep_FollowsTheBall(t *testing.T) {
	m := New()
	w := watch(t, m, nil)
	serve := scrape(t, m)[`chaos_pong_ball_speed`]
	assert.Equal(t, w.Game.Ball.Speed*sim.TicksPerSecond, serve, "per second")
	assert.Positive(t, serve)

	w.Game.Ball.Speed *= 2
	w.Step(sim.Input{})
	assert.Equal(t, 2*serve, scrape(t, m)[`chaos_pong_ball_speed`])

	w.Close()
	assert.Zero(t, scrape(t, m)[`chaos_pong_ball_speed`])
	w.Step(sim.Input{})
	assert.Zero(t, scrape(t, m)[`chaos_pong_ball_speed`], "a closed match doesn't count any more")
}

func TestStep_FollowsTheLevel(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := New()
		pong, err := match.New(sim.New(1, sim.Levels{Max: 3, Points: 1}), nil, match.InfrastructureRules, quiet)
		require.NoError(t, err)
		w := m.Watch(pong)
		assert.Equal(t, 1.0, scrape(t, m)[`chaos_pong_level`])

		miss(w, sim.Left)
		assert.Equal(t, 2.0, scrape(t, m)[`chaos_pong_level`])

		w.Close()
		assert.Zero(t, scrape(t, m)[`chaos_pong_level`])
	})
}

func TestStep_CountsChaos(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		terminated := chaos.Result{Provider: "aws", Action: "terminate-instance", Target: "i-1", Success: true, Duration: 2 * time.Second}
		denied := chaos.Result{Provider: "aws", Action: "terminate-instance", Target: "i-2", Duration: 500 * time.Millisecond}
		stopped := chaos.Result{Provider: "gcp", Action: "stop-instance", Target: "vm-1", Success: true, Duration: 4 * time.Second}
		engine := &fakeChaos{
			status:  resources(chaos.Resources{Total: 3, Remaining: 3}, chaos.Resources{Total: 3, Remaining: 3}),
			results: []chaos.Result{terminated, terminated, denied, stopped, chaos.Failed("", "the match has reached its limit")},
		}
		m := New()
		w := watch(t, m, engine)
		defer w.Close()

		for _, side := range []sim.Side{sim.Left, sim.Left, sim.Left, sim.Right, sim.Right} {
			miss(w, side)
		}

		samples := scrape(t, m)
		assert.Equal(t, metricstest.Samples{
			`chaos_pong_chaos_actions_total{action="terminate-instance",player="left",provider="aws",result="success"}`:  1,
			`chaos_pong_chaos_actions_total{action="terminate-instance",player="left",provider="aws",result="repeated"}`: 1,
			`chaos_pong_chaos_actions_total{action="terminate-instance",player="left",provider="aws",result="failure"}`:  1,
			`chaos_pong_chaos_actions_total{action="stop-instance",player="right",provider="gcp",result="success"}`:      1,
		}, named(samples, `chaos_pong_chaos_actions_total`))
		assert.Equal(t, metricstest.Samples{
			`chaos_pong_chaos_rejected_total{player="left"}`:  0,
			`chaos_pong_chaos_rejected_total{player="right"}`: 1,
		}, named(samples, `chaos_pong_chaos_rejected_total`))

		aws := `{action="terminate-instance",provider="aws"`
		assert.Equal(t, 3.0, samples[`chaos_pong_chaos_action_duration_seconds_count`+aws+`}`])
		assert.Equal(t, 4.5, samples[`chaos_pong_chaos_action_duration_seconds_sum`+aws+`}`])
		assert.Equal(t, 1.0, samples[`chaos_pong_chaos_action_duration_seconds_bucket`+aws+`,le="0.5"}`])
		assert.Equal(t, 3.0, samples[`chaos_pong_chaos_action_duration_seconds_bucket`+aws+`,le="2.5"}`])
		assert.Equal(t, 4.0, samples[`chaos_pong_chaos_action_duration_seconds_sum{action="stop-instance",provider="gcp"}`])
	})
}

func TestStep_CountsWhatCloseBringsIn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		engine := &fakeChaos{
			status:  resources(chaos.Resources{Total: 1, Remaining: 1}, chaos.Resources{Total: 1, Remaining: 1}),
			results: []chaos.Result{{Provider: "aws", Action: "terminate-instance", Target: "i-1", Success: true}},
		}
		m := New()
		w := watch(t, m, engine)
		for before := w.Game.Score; w.Game.Score == before; {
			w.Game.Ball.Pos, w.Game.Ball.Dir = geom.Vector{X: 1, Y: 300}, geom.Vector{X: -1}
			w.Step(sim.Input{})
		}

		w.Close()

		assert.Len(t, named(scrape(t, m), `chaos_pong_chaos_actions_total`), 1, "the hit came in with Close")
	})
}

func TestResources(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		hit := chaos.Result{Provider: "aws", Action: "terminate-instance", Success: true}
		engine := &fakeChaos{
			status:  resources(chaos.Resources{Total: 4, Remaining: 4}, chaos.Resources{Total: 2, Remaining: 2}),
			results: []chaos.Result{hit, hit, hit, hit},
		}
		m := New()
		w := watch(t, m, engine)
		defer w.Close()

		samples := scrape(t, m)
		assert.Equal(t, 4.0, samples[`chaos_pong_resources_initial{player="left"}`])
		assert.Equal(t, 4.0, samples[`chaos_pong_resources_remaining{player="left"}`])
		assert.Equal(t, 1.0, samples[`chaos_pong_health_ratio{player="left"}`])
		assert.Equal(t, 2.0, samples[`chaos_pong_resources_initial{player="right"}`])
		assert.Equal(t, 1.0, samples[`chaos_pong_chaos_info{infrastructure="separate",mode="live"}`])

		engine.set(resources(chaos.Resources{Total: 4, Remaining: 3}, chaos.Resources{Total: 2, Remaining: 2}), nil)
		miss(w, sim.Left)
		samples = scrape(t, m)
		assert.Equal(t, 4.0, samples[`chaos_pong_resources_initial{player="left"}`])
		assert.Equal(t, 3.0, samples[`chaos_pong_resources_remaining{player="left"}`])
		assert.Equal(t, 0.75, samples[`chaos_pong_health_ratio{player="left"}`])
		assert.Equal(t, 1.0, samples[`chaos_pong_health_ratio{player="right"}`])

		engine.set(resources(chaos.Resources{Total: 4, Remaining: 3}, chaos.Resources{}), nil)
		miss(w, sim.Left)
		samples = scrape(t, m)
		assert.Zero(t, samples[`chaos_pong_resources_remaining{player="right"}`])
		assert.NotContains(t, samples, `chaos_pong_health_ratio{player="right"}`, "nobody knows the health of nothing")
		assert.Equal(t, 0.75, samples[`chaos_pong_health_ratio{player="left"}`])

		engine.set(chaos.Status{}, errors.New("the cloud is down"))
		miss(w, sim.Left)
		samples = scrape(t, m)
		for _, name := range []string{`chaos_pong_resources_initial`, `chaos_pong_resources_remaining`, `chaos_pong_health_ratio`} {
			assert.Empty(t, named(samples, name), "better a gap than an old number")
		}

		engine.set(resources(chaos.Resources{Total: 4, Remaining: 1}, chaos.Resources{Total: 2, Remaining: 2}), nil)
		miss(w, sim.Left)
		samples = scrape(t, m)
		assert.Equal(t, 0.25, samples[`chaos_pong_health_ratio{player="left"}`], "the numbers are back")
		assert.Equal(t, 2.0, samples[`chaos_pong_resources_remaining{player="right"}`])
	})
}

func TestWatch_WithoutChaos(t *testing.T) {
	m := New()
	live := watch(t, m, &fakeChaos{status: resources(chaos.Resources{Total: 1, Remaining: 1}, chaos.Resources{})})
	live.Close()

	watch(t, m, nil)

	samples := scrape(t, m)
	assert.Empty(t, named(samples, `chaos_pong_chaos_info`), "the last match had chaos, this one doesn't")
	assert.Empty(t, named(samples, `chaos_pong_resources_initial`))
	assert.Empty(t, named(samples, `chaos_pong_resources_remaining`))
	assert.Empty(t, named(samples, `chaos_pong_health_ratio`))
}

func TestWatch_RealEngine(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		engine, err := chaos.NewEngine(t.Context(), chaos.DefaultConfig(), string(sim.Left), string(sim.Right))
		require.NoError(t, err)
		m := New()
		w := watch(t, m, engine)
		defer w.Close()

		miss(w, sim.Right)

		samples := scrape(t, m)
		assert.Equal(t, 1.0, samples[`chaos_pong_chaos_info{infrastructure="separate",mode="simulation"}`])
		actions := named(samples, `chaos_pong_chaos_actions_total`)
		require.Len(t, actions, 1)
		for series, count := range actions {
			assert.Contains(t, series, `player="right",provider="mock",result="success"`)
			assert.Equal(t, 1.0, count)
		}
		assert.Equal(t, 10.0, samples[`chaos_pong_resources_initial{player="right"}`])
		assert.Equal(t, 9.0, samples[`chaos_pong_resources_remaining{player="right"}`])
		assert.Equal(t, 0.9, samples[`chaos_pong_health_ratio{player="right"}`])
		assert.Equal(t, 1.0, samples[`chaos_pong_health_ratio{player="left"}`])
	})
}

func TestConnected(t *testing.T) {
	m := New()
	assert.NotContains(t, scrape(t, m), `chaos_pong_players_connected`, "a game without a server has no connections")

	m.Connected(2)
	assert.Equal(t, 2.0, scrape(t, m)[`chaos_pong_players_connected`])

	m.Connected(0)
	samples := scrape(t, m)
	assert.Contains(t, samples, `chaos_pong_players_connected`)
	assert.Zero(t, samples[`chaos_pong_players_connected`])
}

func TestFlag(t *testing.T) {
	flags := flag.NewFlagSet("test", flag.ContinueOnError)
	addr := Flag(flags)
	assert.Empty(t, *addr, "off unless asked for")

	require.NoError(t, flags.Parse([]string{"-metrics-addr", ":9321"}))
	assert.Equal(t, ":9321", *addr)
}

// served returns the URL from the log of Serve.
func served(t *testing.T, log *logtest.Log) string {
	t.Helper()
	lines := log.Find("serving metrics")
	require.Len(t, lines, 1)
	return lines[0]["url"].(string)
}

func get(t *testing.T, url string) (status int, body string) {
	t.Helper()
	response, err := http.Get(url)
	require.NoError(t, err)
	defer response.Body.Close()
	content, err := io.ReadAll(response.Body)
	require.NoError(t, err)
	return response.StatusCode, string(content)
}

func TestServe(t *testing.T) {
	logger, log := logtest.New()
	ctx, cancel := context.WithCancel(t.Context())
	m := New()
	m.Connected(1)

	require.NoError(t, m.Serve(ctx, "127.0.0.1:0", logger))

	url := served(t, log)
	assert.Equal(t, "/metrics", Path)
	assert.True(t, strings.HasSuffix(url, Path), url)
	status, body := get(t, url)
	assert.Equal(t, http.StatusOK, status)
	assert.Contains(t, body, "# TYPE chaos_pong_players_connected gauge\nchaos_pong_players_connected 1\n")
	status, _ = get(t, strings.TrimSuffix(url, Path)+"/")
	assert.Equal(t, http.StatusNotFound, status, "there is nothing else")

	cancel()
	assert.Eventually(t, func() bool {
		_, err := http.Get(url)
		return err != nil
	}, 5*time.Second, 10*time.Millisecond, "it stops with the context")
	assert.Empty(t, log.Find("the metrics are gone"), "stopping is no trouble")
}

func TestServe_Off(t *testing.T) {
	logger, log := logtest.New()

	require.NoError(t, New().Serve(t.Context(), "", logger))

	assert.Empty(t, log.Lines())
}

func TestServe_AddressTaken(t *testing.T) {
	taken, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	defer taken.Close()
	logger, log := logtest.New()

	err = New().Serve(t.Context(), taken.Addr().String(), logger)

	assert.ErrorContains(t, err, "address already in use")
	assert.Empty(t, log.Lines())
}
