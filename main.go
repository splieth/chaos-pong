package main

import (
	"flag"
	"log"
	"os"

	"github.com/hajimehoshi/ebiten/v2"
	"github.com/splieth/chaos-pong/chaos"
	_ "github.com/splieth/chaos-pong/chaos/aws"
	_ "github.com/splieth/chaos-pong/chaos/gcp"
	"github.com/splieth/chaos-pong/game"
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
	// TODO(#5): hand the engines to the game. For now this only stops a
	// broken config before the match.
	if _, err := chaos.NewEngines(cfg); err != nil {
		log.Fatalf("invalid chaos config:\n%v", err)
	}

	basePath := os.Getenv("PWD")
	pong := game.NewGame(1280, 720, basePath, cfg.Mode)

	ebiten.SetWindowSize(1280, 720)
	ebiten.SetWindowTitle("Chaos Pong!")

	if err := ebiten.RunGame(&pong); err != nil {
		log.Fatal(err)
	}
}
