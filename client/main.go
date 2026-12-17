package main

import (
	"context"
	"log"
	"math/rand/v2"
	"net/url"
	"os"
	"os/signal"

	"github.com/gorilla/websocket"
	"github.com/hajimehoshi/ebiten/v2"
	"github.com/splieth/chaos-pong/match"
	"github.com/splieth/chaos-pong/protocol"
	"github.com/splieth/chaos-pong/sim"
	"github.com/splieth/chaos-pong/ui"
)

func send(c *websocket.Conn, message protocol.Message) error {
	raw, err := protocol.Encode(message)
	if err != nil {
		return err
	}
	return c.WriteMessage(websocket.TextMessage, raw)
}

func readMove() sim.Move {
	switch {
	case ebiten.IsKeyPressed(ebiten.KeyW):
		return sim.Up
	case ebiten.IsKeyPressed(ebiten.KeyS):
		return sim.Down
	default:
		return sim.Stay
	}
}

// sendMoves tells the server whenever the player changes their move.
func sendMoves(c *websocket.Conn) {
	last := sim.Stay
	for {
		move := readMove()
		if move == last {
			continue
		}
		if err := send(c, protocol.Input{Move: move}); err != nil {
			log.Println("write:", err)
			return
		}
		last = move
	}
}

// readMessages logs what the server says and skips what it can't read. It
// returns when the connection breaks.
func readMessages(c *websocket.Conn) {
	for {
		_, raw, err := c.ReadMessage()
		if err != nil {
			log.Println("read:", err)
			return
		}
		message, err := protocol.Decode(raw)
		if err != nil {
			log.Println("skipped:", err)
			continue
		}
		switch message := message.(type) {
		case protocol.Registered:
			log.Printf("I spuil auf der Seite %q", message.Side)
		case protocol.Start:
			log.Println("The match starts")
		default:
			log.Printf("Unexpected %T", message)
		}
	}
}

func main() {
	addr := "localhost:4321"

	interrupt := make(chan os.Signal, 1)
	signal.Notify(interrupt, os.Interrupt)

	u := url.URL{Scheme: "ws", Host: addr, Path: "/register"}
	log.Printf("connecting to %s", u.String())

	c, _, err := websocket.DefaultDialer.Dial(u.String(), nil)
	log.Printf("connected to %s", u.String())
	if err != nil {
		log.Fatal("dial:", err)
	}
	defer c.Close()

	go readMessages(c)
	if err := send(c, protocol.Register{}); err != nil {
		log.Fatal("register:", err)
	}
	go sendMoves(c)

	ebiten.SetRunnableOnUnfocused(true) // only for local debugging in order to run 2 clients
	local, err := match.New(sim.New(rand.Uint64()), nil)
	if err != nil {
		log.Fatal(err)
	}
	pong, err := ui.New(local)
	if err != nil {
		log.Fatal(err)
	}
	if err := pong.Run(context.Background()); err != nil {
		log.Fatal(err)
	}
}
