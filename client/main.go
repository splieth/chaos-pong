package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"net/url"
	"os"
	"os/signal"
	"syscall"

	"github.com/gorilla/websocket"
	"github.com/hajimehoshi/ebiten/v2"
	"github.com/splieth/chaos-pong/multiplayer"
	"github.com/splieth/chaos-pong/protocol"
	"github.com/splieth/chaos-pong/ui"
)

func main() {
	server := flag.String("server", "localhost:4321", "address of the server")
	flag.Parse()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	context.AfterFunc(ctx, stop) // a second Ctrl-C kills the client right away
	if err := run(ctx, *server); err != nil {
		log.Fatal(err)
	}
}

func run(ctx context.Context, server string) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	address := url.URL{Scheme: "ws", Host: server, Path: "/register"}
	log.Println("connecting to", server)
	ws, _, err := websocket.DefaultDialer.DialContext(ctx, address.String(), nil)
	if err != nil {
		return fmt.Errorf("connecting: %w", err)
	}
	conn := protocol.NewConn(ws)
	defer conn.Close("")
	context.AfterFunc(ctx, func() { conn.Close("") })

	client, err := multiplayer.Join(conn)
	if err != nil {
		return fmt.Errorf("joining: %w", err)
	}
	log.Println("I spuil auf der Seite", client.Side())

	ebiten.SetRunnableOnUnfocused(true) // the match goes on without us
	pong, err := ui.New(client)
	if err != nil {
		return err
	}
	return pong.Run(ctx)
}
