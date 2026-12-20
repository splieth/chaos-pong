package main

import (
	"context"
	"flag"
	"log/slog"
	"math/rand/v2"
	"os"
	"os/signal"
	"syscall"

	"github.com/splieth/chaos-pong/chaos"
	_ "github.com/splieth/chaos-pong/chaos/providers"
	"github.com/splieth/chaos-pong/logging"
	"github.com/splieth/chaos-pong/match"
	"github.com/splieth/chaos-pong/metrics"
	"github.com/splieth/chaos-pong/sim"
	"github.com/splieth/chaos-pong/ui"
)

func main() {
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
	cfg.Logger = logger

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	context.AfterFunc(ctx, stop) // a second Ctrl-C kills the game right away
	stats := metrics.New()
	if err := stats.Serve(ctx, *metricsAddr, logger); err != nil {
		logging.Fatal(logger, "can't serve the metrics", err)
	}
	series, err := match.NewSeries(func() (match.Round, error) {
		engine, err := chaos.NewEngine(ctx, cfg, string(sim.Left), string(sim.Right))
		if err != nil {
			return nil, err
		}
		pong, err := match.New(sim.New(rand.Uint64(), *levels), engine, *rules, logger)
		if err != nil {
			return nil, err
		}
		return stats.Watch(pong), nil
	}, logger)
	if err != nil {
		logging.Fatal(logger, "the match can't start", err)
	}
	game, err := ui.New(series)
	if err != nil {
		logging.Fatal(logger, "the game can't start", err)
	}
	logger.Info("the game starts", "rules", string(*rules), "levels", *levels, "chaos", cfg)

	err = game.Run(ctx)
	series.Close()
	if err != nil {
		logging.Fatal(logger, "the game stopped", err)
	}
}
