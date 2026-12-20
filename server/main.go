package main

import (
	"context"
	"errors"
	"flag"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/splieth/chaos-pong/chaos"
	_ "github.com/splieth/chaos-pong/chaos/providers"
	"github.com/splieth/chaos-pong/logging"
	"github.com/splieth/chaos-pong/match"
	"github.com/splieth/chaos-pong/metrics"
	"github.com/splieth/chaos-pong/multiplayer"
	"github.com/splieth/chaos-pong/sim"
)

func main() {
	addr := flag.String("addr", ":4321", "address to listen on")
	tickRate := flag.Int("tick-rate", sim.TicksPerSecond, "updates per second, the game speed stays the same")
	configPath := flag.String("config", "", "path to the chaos config (default \""+chaos.DefaultConfigPath+"\" if it exists)")
	live := flag.Bool("live", false, "allow mode live, which destroys real resources")
	rules := match.RulesFlag(flag.CommandLine)
	levels := sim.LevelFlags(flag.CommandLine)
	metricsAddr := metrics.Flag(flag.CommandLine)
	logs := logging.Flags(flag.CommandLine)
	flag.Parse()

	logger := logs.Logger(os.Stderr)
	slog.SetDefault(logger)

	cfg, err := chaos.LoadConfig(*configPath)
	if err != nil {
		logging.Fatal(logger, "can't load the config", err)
	}
	cfg.AllowLive = *live

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	context.AfterFunc(ctx, stop) // a second Ctrl-C kills the server right away
	stats := metrics.New()
	game, err := multiplayer.NewServer(ctx, cfg, *rules, *levels, *tickRate, logger, stats)
	if err != nil {
		logging.Fatal(logger, "the server can't start", err)
	}
	if err := stats.Serve(ctx, *metricsAddr, logger); err != nil {
		logging.Fatal(logger, "can't serve the metrics", err)
	}
	mux := http.NewServeMux()
	mux.Handle("/register", game)
	server := &http.Server{
		Addr:              *addr,
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
		ErrorLog:          slog.NewLogLogger(logger.Handler(), slog.LevelWarn),
	}
	context.AfterFunc(ctx, func() { _ = server.Close() })

	logger.Info("waiting for players", "addr", *addr, "rules", string(*rules), "levels", *levels, "chaos", cfg)
	if err := server.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
		logging.Fatal(logger, "the server stopped", err)
	}
	game.Wait()
	logger.Info("the server is done")
}
