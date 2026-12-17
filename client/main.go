package main

import (
	"context"
	"fmt"
	"github.com/gorilla/websocket"
	"github.com/hajimehoshi/ebiten/v2"
	"github.com/splieth/chaos-pong/match"
	"github.com/splieth/chaos-pong/sim"
	"github.com/splieth/chaos-pong/ui"
	"log"
	"math/rand/v2"
	"net/url"
	"os"
	"os/signal"
	"strconv"
	"strings"
)

var id string

func move(c *websocket.Conn) {
	if ebiten.IsKeyPressed(ebiten.KeyW) {
		_ = c.WriteMessage(websocket.TextMessage, []byte("m "+id+" "+strconv.Itoa(1)))
	}
	if ebiten.IsKeyPressed(ebiten.KeyS) {
		_ = c.WriteMessage(websocket.TextMessage, []byte("m "+id+" "+strconv.Itoa(2)))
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

	go func() {
		for {
			_, message, err := c.ReadMessage()
			if err == nil && len(message) > 0 {
				fmt.Println(message)
				parts := strings.Split(string(message), " ")
				id = parts[1]
				switch parts[0] {
				case "r":
					log.Println("Ich bims, dem " + id)
				case "s":
					side := parts[1]
					log.Println("I spuil auf der Seite " + side)
				}
				if err != nil {
					log.Println("read:", err)
					return
				}
			}
		}
	}()

	register := "r"
	_ = c.WriteMessage(websocket.TextMessage, []byte(register))

	go func() {
		for {
			move(c)
		}
	}()

	ebiten.SetRunnableOnUnfocused(true) // only for local debugging in order to run 2 clients
	local, err := match.New(sim.New(rand.Uint64()), nil)
	if err != nil {
		log.Fatal(err)
	}
	pong, err := ui.New(os.Getenv("PWD"), local)
	if err != nil {
		log.Fatal(err)
	}
	if err := pong.Run(context.Background()); err != nil {
		log.Fatal(err)
	}
}
