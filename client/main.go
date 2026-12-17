package main

import (
	"context"
	"fmt"
	"log"
	"math/rand/v2"
	"os"
	"os/signal"
	"syscall"

	"github.com/gorilla/websocket"
	"github.com/hajimehoshi/ebiten/v2"
	"github.com/splieth/chaos-pong/match"
	"github.com/splieth/chaos-pong/protocol"
	"github.com/splieth/chaos-pong/sim"
	"github.com/splieth/chaos-pong/ui"
)

const serverURL = "ws://localhost:4321/register"

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	context.AfterFunc(ctx, stop) // a second Ctrl-C kills the client right away
	if err := run(ctx); err != nil {
		log.Fatal(err)
	}
}

func run(ctx context.Context) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	log.Println("connecting to", serverURL)
	ws, _, err := websocket.DefaultDialer.DialContext(ctx, serverURL, nil)
	if err != nil {
		return fmt.Errorf("connecting: %w", err)
	}
	conn := protocol.NewConn(ws)
	defer conn.Close("")
	context.AfterFunc(ctx, func() { conn.Close("") })

	side, err := register(conn)
	if err != nil {
		return fmt.Errorf("joining: %w", err)
	}
	log.Println("I spuil auf der Seite", side)
	go listen(conn)
	go sendMoves(ctx, conn, readMove)

	ebiten.SetRunnableOnUnfocused(true) // only for local debugging in order to run 2 clients
	local, err := match.New(sim.New(rand.Uint64()), nil)
	if err != nil {
		return err
	}
	pong, err := ui.New(local)
	if err != nil {
		return err
	}
	return pong.Run(ctx)
}
