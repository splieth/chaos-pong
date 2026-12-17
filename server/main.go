package main

import (
	"context"
	"errors"
	"flag"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/splieth/chaos-pong/chaos"
	_ "github.com/splieth/chaos-pong/chaos/providers"
	"github.com/splieth/chaos-pong/multiplayer"
	"github.com/splieth/chaos-pong/sim"
)

func main() {
	addr := flag.String("addr", ":4321", "address to listen on")
	tickRate := flag.Int("tick-rate", sim.TicksPerSecond, "updates per second, the game speed stays the same")
	configPath := flag.String("config", "", "path to the chaos config (default \""+chaos.DefaultConfigPath+"\" if it exists)")
	live := flag.Bool("live", false, "allow mode live, which destroys real resources")
	flag.Parse()

	cfg, err := chaos.LoadConfig(*configPath)
	if err != nil {
		log.Fatal(err)
	}
	cfg.AllowLive = *live

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	context.AfterFunc(ctx, stop) // a second Ctrl-C kills the server right away
	game, err := multiplayer.NewServer(ctx, cfg, *tickRate)
	if err != nil {
		log.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.Handle("/register", game)
	server := &http.Server{Addr: *addr, Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	context.AfterFunc(ctx, func() { _ = server.Close() })

	log.Printf("waiting for players on %s, chaos mode %s", *addr, cfg.Mode)
	if err := server.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
		log.Fatal(err)
	}
	game.Wait()
}
