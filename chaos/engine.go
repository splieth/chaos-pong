package chaos

import (
	"context"
	"errors"
	"fmt"
	"math/rand"
	"sync"
	"time"
)

// sharedScope is the scope of all players on shared infrastructure.
const sharedScope = "shared"

// Event asks for chaos. Games send one whenever a player messes up.
type Event struct {
	// ID has to be unique within a match. The engine runs each ID only once.
	ID string
	// Player is the one whose infrastructure gets hit.
	Player string
}

// Status describes the infrastructure during a match.
type Status struct {
	Mode           Mode
	Infrastructure Infrastructure
	// Players maps each player to what is left of their resources. On shared
	// infrastructure everybody has the same ones.
	Players map[string]Resources
}

// Engine runs the chaos for one match. It is safe for concurrent use.
type Engine struct {
	mode           Mode
	infrastructure Infrastructure
	timeout        time.Duration
	players        map[string]*scope

	mu   sync.Mutex
	runs map[string]*run // by event ID
}

// scope is the infrastructure of one player, or of all of them if shared.
type scope struct {
	actions []providerAction
	stages  []Stage
}

type providerAction struct {
	provider string
	action   Action
}

// run is an event that is being handled. result is set once done is closed.
type run struct {
	done   chan struct{}
	result Result
}

// NewEngine validates cfg and prepares a match. The game picks the player
// names, they also decide which resources belong to whom.
func NewEngine(cfg *Config, players ...string) (*Engine, error) {
	if err := errors.Join(cfg.Validate(), validatePlayers(players)); err != nil {
		return nil, err
	}

	engine := &Engine{
		mode:           cfg.Mode,
		infrastructure: cfg.Infrastructure,
		timeout:        cfg.Timeout,
		players:        map[string]*scope{},
		runs:           map[string]*run{},
	}
	if cfg.Infrastructure == Shared {
		shared, err := newScope(sharedScope, cfg)
		if err != nil {
			return nil, err
		}
		for _, player := range players {
			engine.players[player] = shared
		}
		return engine, nil
	}
	for _, player := range players {
		own, err := newScope(player, cfg)
		if err != nil {
			return nil, err
		}
		engine.players[player] = own
	}
	return engine, nil
}

func validatePlayers(players []string) error {
	if len(players) == 0 {
		return errors.New("a match needs at least one player")
	}
	seen := map[string]bool{}
	for _, player := range players {
		switch {
		case player == "":
			return errors.New("player names must not be empty")
		case player == sharedScope:
			return fmt.Errorf("player name %q is reserved for shared infrastructure", player)
		case seen[player]:
			return fmt.Errorf("player name %q is taken", player)
		}
		seen[player] = true
	}
	return nil
}

func newScope(name string, cfg *Config) (*scope, error) {
	result := &scope{}
	env := Env{Scope: name, DryRun: cfg.Mode == DryRun}

	for _, providerName := range cfg.activeProviders() {
		stage, err := providers[providerName].New(env, cfg.Providers[providerName])
		if err != nil {
			return nil, fmt.Errorf("creating chaos provider %s: %w", providerName, err)
		}
		result.stages = append(result.stages, stage)
		for _, action := range stage.Actions {
			result.actions = append(result.actions, providerAction{provider: providerName, action: action})
		}
	}
	return result, nil
}

// Trigger runs a random action against the player's infrastructure. If that
// one finds nothing to hit, it tries the others. It reports every problem as a
// failed result.
//
// Sending the same event again is safe: it returns the first result, even if
// that was a failure. After a timeout nobody knows whether the resource
// survived, so another try could destroy a second one.
func (e *Engine) Trigger(ctx context.Context, event Event) Result {
	scope, ok := e.players[event.Player]
	if !ok {
		return rejected(fmt.Sprintf("unknown player %q", event.Player))
	}
	if event.ID == "" {
		return rejected("event without an ID")
	}
	if err := ctx.Err(); err != nil {
		return rejected(err.Error())
	}

	e.mu.Lock()
	current, repeated := e.runs[event.ID]
	if !repeated {
		current = &run{done: make(chan struct{})}
		e.runs[event.ID] = current
	}
	e.mu.Unlock()

	if repeated {
		select {
		case <-current.done:
			return current.result
		case <-ctx.Done():
			return rejected(ctx.Err().Error())
		}
	}

	defer close(current.done)
	current.result = e.runRandom(ctx, scope)
	return current.result
}

// Status reports the mode and what is left of everybody's resources.
func (e *Engine) Status(ctx context.Context) (Status, error) {
	ctx, cancel := context.WithTimeout(ctx, e.timeout)
	defer cancel()

	status := Status{
		Mode:           e.mode,
		Infrastructure: e.infrastructure,
		Players:        map[string]Resources{},
	}
	counted := map[*scope]Resources{}
	for player, scope := range e.players {
		resources, ok := counted[scope]
		if !ok {
			var err error
			if resources, err = scope.resources(ctx); err != nil {
				return Status{}, fmt.Errorf("counting resources of %s: %w", player, err)
			}
			counted[scope] = resources
		}
		status.Players[player] = resources
	}
	return status, nil
}

func (s *scope) resources(ctx context.Context) (Resources, error) {
	var sum Resources
	for _, stage := range s.stages {
		if stage.Resources == nil {
			continue
		}
		resources, err := stage.Resources(ctx)
		if err != nil {
			return Resources{}, err
		}
		sum.Total += resources.Total
		sum.Remaining += resources.Remaining
	}
	return sum, nil
}

// runRandom tries the actions in random order until one of them hits
// something.
func (e *Engine) runRandom(ctx context.Context, scope *scope) Result {
	ctx, cancel := context.WithTimeout(ctx, e.timeout)
	defer cancel()

	result := rejected("no chaos actions available")
	for _, i := range rand.Perm(len(scope.actions)) {
		result = scope.actions[i].execute(ctx)
		if result.Success || result.Target != "" || ctx.Err() != nil {
			break
		}
	}
	return result
}

func (p providerAction) execute(ctx context.Context) Result {
	start := time.Now()
	result := p.action.Execute(ctx)
	result.Provider = p.provider
	result.Action = p.action.Name()
	result.Timestamp = start
	result.Duration = time.Since(start)
	return result
}

// rejected is the result of an event that never reached an action.
func rejected(message string) Result {
	result := Failed("", message)
	result.Timestamp = time.Now()
	return result
}
