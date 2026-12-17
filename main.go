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
	_ "github.com/splieth/chaos-pong/chaos/aws"
	_ "github.com/splieth/chaos-pong/chaos/gcp"
	_ "github.com/splieth/chaos-pong/chaos/mock"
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
	engine, err := chaos.NewEngine(cfg, string(sim.Left), string(sim.Right))
	if err != nil {
		log.Fatalf("invalid chaos config:\n%v", err)
	}
	status, err := engine.Status(context.Background())
	if err != nil {
		log.Fatal(err)
	}

	pong := match.New(sim.New(rand.Uint64()), engine)
	game, err := ui.New(os.Getenv("PWD"), pong, status.Mode)
	if err != nil {
		log.Fatal(err)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	context.AfterFunc(ctx, stop) // a second Ctrl-C kills the game right away
	err = game.Run(ctx)
	for _, hit := range pong.Close() {
		log.Println(hit)
	}
	if err != nil {
		log.Fatal(err)
	}
}
