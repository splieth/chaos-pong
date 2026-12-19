package main

import (
	"context"
	"flag"
	"log"
	"math/rand/v2"
	"os"
	"os/signal"
	"syscall"

	"github.com/splieth/chaos-pong/chaos"
	_ "github.com/splieth/chaos-pong/chaos/providers"
	"github.com/splieth/chaos-pong/match"
	"github.com/splieth/chaos-pong/sim"
	"github.com/splieth/chaos-pong/ui"
)

func main() {
	configPath := flag.String("config", "", "path to the chaos config (default \""+chaos.DefaultConfigPath+"\" if it exists)")
	live := flag.Bool("live", false, "allow mode live, which destroys real resources")
	flag.Parse()

	cfg, err := chaos.LoadConfig(*configPath)
	if err != nil {
		log.Fatal(err)
	}
	cfg.AllowLive = *live

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	context.AfterFunc(ctx, stop) // a second Ctrl-C kills the game right away
	engine, err := chaos.NewEngine(ctx, cfg, string(sim.Left), string(sim.Right))
	if err != nil {
		log.Fatalf("the chaos can't start:\n%v", err)
	}
	pong, err := match.New(sim.New(rand.Uint64()), engine)
	if err != nil {
		log.Fatal(err)
	}
	game, err := ui.New(pong)
	if err != nil {
		log.Fatal(err)
	}

	err = game.Run(ctx)
	for _, hit := range pong.Close() {
		log.Println(hit)
	}
	if err != nil {
		log.Fatal(err)
	}
}
