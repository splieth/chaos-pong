package main

import (
	"flag"
	"log"
	"os"

	"github.com/splieth/chaos-pong/chaos"
	_ "github.com/splieth/chaos-pong/chaos/aws"
	_ "github.com/splieth/chaos-pong/chaos/gcp"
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
	// TODO(#5): hand the engines to the match. For now this only stops a
	// broken config before the match.
	if _, err := chaos.NewEngines(cfg); err != nil {
		log.Fatalf("invalid chaos config:\n%v", err)
	}

	game, err := ui.New(os.Getenv("PWD"), cfg.Mode)
	if err != nil {
		log.Fatal(err)
	}
	if err := game.Run(); err != nil {
		log.Fatal(err)
	}
}
