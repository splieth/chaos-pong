package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"os/signal"
	"syscall"

	"github.com/gorilla/websocket"
	"github.com/hajimehoshi/ebiten/v2"
	"github.com/splieth/chaos-pong/logging"
	"github.com/splieth/chaos-pong/multiplayer"
	"github.com/splieth/chaos-pong/protocol"
	"github.com/splieth/chaos-pong/ui"
)

func main() {
	server := flag.String("server", "localhost:4321", "address of the server")
	logs := logging.Flags(flag.CommandLine)
	flag.Parse()

	logger := logs.Logger(os.Stderr)
	slog.SetDefault(logger)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	context.AfterFunc(ctx, stop) // a second Ctrl-C kills the client right away
	if err := run(ctx, *server, logger); err != nil {
		logging.Fatal(logger, "the client stopped", err)
	}
}

func run(ctx context.Context, server string, logger *slog.Logger) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	address := url.URL{Scheme: "ws", Host: server, Path: "/register"}
	logger.Info("connecting", "server", server)
	ws, _, err := websocket.DefaultDialer.DialContext(ctx, address.String(), nil)
	if err != nil {
		return fmt.Errorf("connecting: %w", err)
	}
	conn := protocol.NewConn(ws, logger)
	defer conn.Close("")
	context.AfterFunc(ctx, func() { conn.Close("") })

	client, err := multiplayer.Join(conn, logger)
	if err != nil {
		return fmt.Errorf("joining: %w", err)
	}
	logger.Info("joined", "player", string(client.Side()))

	ebiten.SetRunnableOnUnfocused(true) // the match goes on without us
	pong, err := ui.New(client)
	if err != nil {
		return err
	}
	return pong.Run(ctx)
}
