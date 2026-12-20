// Package metrics counts what happens in a match and serves the numbers to
// Prometheus.
package metrics

import (
	"context"
	"errors"
	"flag"
	"log/slog"
	"net"
	"net/http"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"github.com/splieth/chaos-pong/chaos"
	"github.com/splieth/chaos-pong/match"
	"github.com/splieth/chaos-pong/sim"
)

// Path is where Serve answers.
const Path = "/metrics"

const namespace = "chaos_pong"

// What a chaos action did, as the result label says it.
const (
	success  = "success"
	repeated = "repeated" // the resource was gone already
	failure  = "failure"
)

var sides = []sim.Side{sim.Left, sim.Right}

// durationBuckets reach from a simulated action to a cloud that takes its
// time, in seconds.
var durationBuckets = []float64{0.01, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10, 30}

// Metrics holds the numbers of one process. It is safe for concurrent use.
type Metrics struct {
	registry *prometheus.Registry

	connected *prometheus.GaugeVec // no labels, it only shows up once a server sets it
	started   prometheus.Counter
	running   prometheus.Gauge
	points    *prometheus.CounterVec
	score     *prometheus.GaugeVec
	ballSpeed prometheus.Gauge
	level     prometheus.Gauge

	info      *prometheus.GaugeVec
	actions   *prometheus.CounterVec
	rejected  *prometheus.CounterVec
	duration  *prometheus.HistogramVec
	initial   *prometheus.GaugeVec
	remaining *prometheus.GaugeVec
	health    *prometheus.GaugeVec
}

// New returns metrics that start at zero. They have their own registry, so
// they come without the numbers of the Go runtime.
func New() *Metrics {
	registry := prometheus.NewRegistry()
	add := promauto.With(registry)
	gauge := func(name, help string) prometheus.GaugeOpts {
		return prometheus.GaugeOpts{Namespace: namespace, Name: name, Help: help}
	}
	counter := func(name, help string) prometheus.CounterOpts {
		return prometheus.CounterOpts{Namespace: namespace, Name: name, Help: help}
	}
	player := []string{"player"}

	m := &Metrics{
		registry: registry,

		connected: add.NewGaugeVec(gauge("players_connected", "Players connected to the server."), nil),
		started:   add.NewCounter(counter("matches_started_total", "Matches that have started.")),
		running:   add.NewGauge(gauge("matches_running", "Matches that are being played.")),
		points:    add.NewCounterVec(counter("points_total", "Points scored, by the player who scored."), player),
		score:     add.NewGaugeVec(gauge("score", "Score of the latest match."), player),
		ballSpeed: add.NewGauge(gauge("ball_speed", "Speed of the ball in field units per second, 0 without a match.")),
		level:     add.NewGauge(gauge("level", "Level of the match, 0 without a match.")),

		info: add.NewGaugeVec(gauge("chaos_info", "Always 1, the labels describe the chaos of the latest match."),
			[]string{"mode", "infrastructure"}),
		actions: add.NewCounterVec(counter("chaos_actions_total",
			"Chaos actions, by the player they hit. A repeated one hit a resource that was gone already."),
			[]string{"provider", "action", "player", "result"}),
		rejected: add.NewCounterVec(counter("chaos_rejected_total",
			"Misses that never reached a chaos action, by the player who missed."), player),
		duration: add.NewHistogramVec(prometheus.HistogramOpts{
			Namespace: namespace,
			Name:      "chaos_action_duration_seconds",
			Help:      "How long chaos actions took.",
			Buckets:   durationBuckets,
		}, []string{"provider", "action"}),
		initial:   add.NewGaugeVec(gauge("resources_initial", "Resources a player had when the latest match started."), player),
		remaining: add.NewGaugeVec(gauge("resources_remaining", "Resources a player has left."), player),
		health:    add.NewGaugeVec(gauge("health_ratio", "Share of their resources a player has left, from 0 to 1."), player),
	}
	for _, side := range sides {
		m.points.WithLabelValues(string(side))
		m.score.WithLabelValues(string(side))
		m.rejected.WithLabelValues(string(side))
	}
	return m
}

// Connected sets the number of players that are connected.
func (m *Metrics) Connected(players int) {
	m.connected.WithLabelValues().Set(float64(players))
}

// Handler answers in the Prometheus text format.
func (m *Metrics) Handler() http.Handler {
	return promhttp.HandlerFor(m.registry, promhttp.HandlerOpts{})
}

// Flag adds -metrics-addr to flags. Pass its value to Serve.
func Flag(flags *flag.FlagSet) *string {
	return flags.String("metrics-addr", "", "address to serve Prometheus metrics on, for example :9321 (default off)")
}

// Serve answers under Path on addr until ctx is done. It does nothing without
// an address.
func (m *Metrics) Serve(ctx context.Context, addr string, logger *slog.Logger) error {
	if addr == "" {
		return nil
	}
	listener, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	mux := http.NewServeMux()
	mux.Handle(Path, m.Handler())
	server := &http.Server{
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
		ErrorLog:          slog.NewLogLogger(logger.Handler(), slog.LevelWarn),
	}
	context.AfterFunc(ctx, func() { _ = server.Close() })
	go func() {
		if err := server.Serve(listener); !errors.Is(err, http.ErrServerClosed) {
			logger.Error("the metrics are gone", "err", err)
		}
	}()
	logger.Info("serving metrics", "url", "http://"+listener.Addr().String()+Path)
	return nil
}

// Match is a match that gets counted while it is played.
type Match struct {
	*match.Match

	metrics *Metrics
	score   sim.Score // already counted
	over    bool
}

// Watch counts a match that is about to start. Play and close the one it
// returns in place of pong.
func (m *Metrics) Watch(pong *match.Match) *Match {
	m.started.Inc()
	m.running.Inc()

	status := pong.Status()
	m.info.Reset()
	if status.Mode != "" {
		m.info.WithLabelValues(string(status.Mode), string(status.Infrastructure)).Set(1)
	}
	m.setResources(status)

	watched := &Match{Match: pong, metrics: m}
	watched.record(nil)
	return watched
}

// Step is match.Match.Step.
func (w *Match) Step(in sim.Input) []match.Hit {
	hits := w.Match.Step(in)
	if !w.over {
		w.record(hits)
	}
	return hits
}

// Close is match.Match.Close. The score and the resources keep their values
// until the next match starts.
func (w *Match) Close() []match.Hit {
	hits := w.Match.Close()
	if w.over {
		return hits
	}
	w.over = true
	w.record(hits)
	w.metrics.running.Dec()
	w.metrics.ballSpeed.Set(0)
	w.metrics.level.Set(0)
	return hits
}

func (w *Match) record(hits []match.Hit) {
	m := w.metrics
	score := w.Game.Score
	for _, side := range sides {
		now := points(score, side)
		m.points.WithLabelValues(string(side)).Add(float64(now - points(w.score, side)))
		m.score.WithLabelValues(string(side)).Set(float64(now))
	}
	w.score = score
	m.ballSpeed.Set(w.Game.Ball.Speed * sim.TicksPerSecond)
	m.level.Set(float64(w.Game.Level()))

	for _, hit := range hits {
		m.count(hit)
	}
	if len(hits) > 0 {
		m.setResources(w.Status())
	}
}

func points(score sim.Score, side sim.Side) int {
	if side == sim.Left {
		return score.Left
	}
	return score.Right
}

func (m *Metrics) count(hit match.Hit) {
	result, player := hit.Result, string(hit.Player)
	if result.Provider == "" {
		m.rejected.WithLabelValues(player).Inc()
		return
	}
	outcome := failure
	switch {
	case hit.Repeated:
		outcome = repeated
	case result.Success:
		outcome = success
	}
	m.actions.WithLabelValues(result.Provider, result.Action, player, outcome).Inc()
	m.duration.WithLabelValues(result.Provider, result.Action).Observe(result.Duration.Seconds())
}

// setResources drops the numbers nobody knows. A gap is better than an
// outdated value.
func (m *Metrics) setResources(status chaos.Status) {
	for _, side := range sides {
		player := string(side)
		resources, ok := status.Players[player]
		if !ok {
			m.initial.DeleteLabelValues(player)
			m.remaining.DeleteLabelValues(player)
			m.health.DeleteLabelValues(player)
			continue
		}
		m.initial.WithLabelValues(player).Set(float64(resources.Total))
		m.remaining.WithLabelValues(player).Set(float64(resources.Remaining))
		if health, known := resources.Health(); known {
			m.health.WithLabelValues(player).Set(health)
		} else {
			m.health.DeleteLabelValues(player)
		}
	}
}
