// Package providers registers every provider that comes with the game.
package providers

import (
	_ "github.com/splieth/chaos-pong/chaos/aws"
	_ "github.com/splieth/chaos-pong/chaos/gcp"
	_ "github.com/splieth/chaos-pong/chaos/mock"
)
