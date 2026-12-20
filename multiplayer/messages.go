package multiplayer

import (
	"github.com/splieth/chaos-pong/chaos"
	"github.com/splieth/chaos-pong/match"
	"github.com/splieth/chaos-pong/protocol"
	"github.com/splieth/chaos-pong/sim"
)

func stateMessage(tick uint64, view sim.View) protocol.State {
	return protocol.State{
		Tick:  tick,
		Ball:  protocol.Point(view.Ball),
		Left:  protocol.Point(view.Left),
		Right: protocol.Point(view.Right),
		Score: protocol.Score(view.Score),
		Level: view.Level,
	}
}

func hitMessage(hit match.Hit, status chaos.Status) protocol.Hit {
	return protocol.Hit{
		Player:    hit.Player,
		Success:   hit.Result.Success,
		Target:    hit.Result.Target,
		Message:   hit.Result.Message,
		Repeated:  hit.Repeated,
		Resources: resources(status),
	}
}

func hitFrom(message protocol.Hit) match.Hit {
	return match.Hit{
		Player: message.Player,
		Result: chaos.Result{
			Success: message.Success,
			Target:  message.Target,
			Message: message.Message,
		},
		Repeated: message.Repeated,
	}
}

func resources(status chaos.Status) map[sim.Side]protocol.Resources {
	result := map[sim.Side]protocol.Resources{}
	for player, left := range status.Players {
		result[sim.Side(player)] = protocol.Resources(left)
	}
	return result
}

func playersFrom(resources map[sim.Side]protocol.Resources) map[string]chaos.Resources {
	result := map[string]chaos.Resources{}
	for side, left := range resources {
		result[string(side)] = chaos.Resources(left)
	}
	return result
}
