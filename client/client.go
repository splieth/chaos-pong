package main

import (
	"context"
	"fmt"
	"log"
	"time"

	"github.com/hajimehoshi/ebiten/v2"
	"github.com/splieth/chaos-pong/protocol"
	"github.com/splieth/chaos-pong/sim"
)

// inputInterval is how often sendMoves looks at the keys.
const inputInterval = time.Second / 60

// register asks for a place in the match and returns the side to play.
func register(conn *protocol.Conn) (sim.Side, error) {
	conn.Send(protocol.Register{})
	message, err := conn.Read()
	if err != nil {
		return "", err
	}
	registered, ok := message.(protocol.Registered)
	if !ok {
		return "", fmt.Errorf("the server answered with %T", message)
	}
	return registered.Side, nil
}

// listen logs what the server says until the connection breaks.
func listen(conn *protocol.Conn) {
	for {
		message, err := conn.Read()
		if err != nil {
			log.Println("disconnected:", err)
			return
		}
		switch message.(type) {
		case protocol.Start:
			log.Println("The match starts")
		case protocol.End:
			log.Println("The other player left, waiting for a new one")
		default:
			log.Printf("Unexpected %T", message)
		}
	}
}

// sendMoves tells the server whenever the player changes their move.
func sendMoves(ctx context.Context, conn *protocol.Conn, read func() sim.Move) {
	ticker := time.NewTicker(inputInterval)
	defer ticker.Stop()
	last := sim.Stay
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		if move := read(); move != last {
			conn.Send(protocol.Input{Move: move})
			last = move
		}
	}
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
