package chaos

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math/rand"
	"sync"
	"time"
)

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
	// Limit is the number of resources the match may destroy, 0 means no
	// limit. Used counts the actions that count towards it.
	Limit, Used int
}

// LimitReached reports whether the match may destroy anything else.
func (s Status) LimitReached() bool {
	return s.Limit > 0 && s.Used >= s.Limit
}

// Engine runs the chaos for one match. It is safe for concurrent use.
type Engine struct {
	mode           Mode
	infrastructure Infrastructure
	timeout        time.Duration
	limit          int // 0 means none
	players        map[string]*scope
	logger         *slog.Logger

	mu     sync.Mutex
	runs   map[string]*run // by event ID
	used   int             // of the limit
	scopes []*scope        // each one once, nil after Close
}

// scope is the infrastructure of one player, or of all of them if shared.
type scope struct {
	actions []stageAction
	stages  []Stage
}

type stageAction struct {
	provider string
	stage    Stage
	name     string
}

// run is an event that is being handled. result is set once done is closed.
type run struct {
	done   chan struct{}
	result Result
}

// NewEngine validates cfg and prepares a match. Cloud providers look up their
// resources here, so wrong credentials and missing tags show up before the
// first miss. The game picks the player names, they also decide which
// resources belong to whom. Close the engine after the match.
//
// The engine logs every event to cfg.Logger, failures as warnings.
func NewEngine(ctx context.Context, cfg *Config, players ...string) (*Engine, error) {
	if err := errors.Join(cfg.Validate(), validatePlayers(players)); err != nil {
		return nil, err
	}

	engine := &Engine{
		mode:           cfg.Mode,
		infrastructure: cfg.Infrastructure,
		timeout:        cfg.Timeout,
		limit:          cfg.Limit,
		players:        map[string]*scope{},
		runs:           map[string]*run{},
		logger:         cfg.logger().With("mode", string(cfg.Mode)),
	}
	if cfg.Infrastructure == Shared {
		shared, err := engine.open(ctx, "", cfg)
		if err != nil {
			return nil, err
		}
		for _, player := range players {
			engine.players[player] = shared
		}
		return engine, nil
	}
	for _, player := range players {
		own, err := engine.open(ctx, player, cfg)
		if err != nil {
			return nil, err
		}
		engine.players[player] = own
	}
	return engine, nil
}

// open adds the scope of a player to the engine. If that fails, it closes
// the ones that are already there.
func (e *Engine) open(ctx context.Context, player string, cfg *Config) (*scope, error) {
	scope, err := openScope(ctx, player, cfg, e.logger)
	if err != nil {
		_ = e.Close()
		return nil, err
	}
	e.scopes = append(e.scopes, scope)
	return scope, nil
}

// Close ends the match for all stages. The engine is of no use afterwards.
func (e *Engine) Close() error {
	e.mu.Lock()
	scopes := e.scopes
	e.scopes = nil
	e.mu.Unlock()

	var errs []error
	for _, scope := range scopes {
		errs = append(errs, scope.close())
	}
	return errors.Join(errs...)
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
		case seen[player]:
			return fmt.Errorf("player name %q is taken", player)
		}
		seen[player] = true
	}
	return nil
}

// openScope opens the stages of one player, or of all of them without a
// name. If one of them fails, it closes the others again.
func openScope(ctx context.Context, player string, cfg *Config, logger *slog.Logger) (_ *scope, err error) {
	ctx, cancel := context.WithTimeout(ctx, cfg.Timeout)
	defer cancel()

	opened := &scope{}
	defer func() {
		if err != nil {
			_ = opened.close()
		}
	}()
	env := Env{Player: player, DryRun: cfg.Mode == DryRun}
	owner := player
	if owner == "" {
		owner = "the shared stage"
	} else {
		logger = logger.With("player", player)
	}

	for _, name := range cfg.activeProviders() {
		provider := providers[name]
		stage, err := provider.Open(ctx, env, cfg.Providers[name])
		if err != nil {
			return nil, fmt.Errorf("chaos provider %s for %s: %w", name, owner, err)
		}
		opened.stages = append(opened.stages, stage)
		if !provider.Info().Simulated && stage.Total() == 0 {
			return nil, fmt.Errorf("chaos provider %s has nothing to destroy for %s, it looks for resources tagged %s",
				name, owner, env.Selector())
		}
		for _, action := range stage.Actions() {
			opened.actions = append(opened.actions, stageAction{provider: name, stage: stage, name: action})
		}
		logger.Debug("stage opened", "provider", name, "resources", stage.Total())
	}
	return opened, nil
}

func (s *scope) close() error {
	var errs []error
	for _, stage := range s.stages {
		errs = append(errs, stage.Close())
	}
	return errors.Join(errs...)
}

// Trigger runs a random action against the player's infrastructure. If that
// one finds nothing to hit, it tries the others. It reports every problem as a
// failed result.
//
// Sending the same event again is safe: it returns the first result, even if
// that was a failure. After a timeout nobody knows whether the resource
// survived, so another try could destroy a second one.
//
// For the same reason every action that got as far as picking a target counts
// towards the limit of the match. Once that is used up, events are rejected.
func (e *Engine) Trigger(ctx context.Context, event Event) Result {
	result, repeated := e.trigger(ctx, event)
	if !repeated {
		level := slog.LevelInfo
		if !result.Success {
			level = slog.LevelWarn
		}
		e.logger.LogAttrs(ctx, level, "chaos",
			slog.String("event", event.ID), slog.String("player", event.Player), slog.Any("", result))
	}
	return result
}

// trigger also reports whether the event was sent before.
func (e *Engine) trigger(ctx context.Context, event Event) (_ Result, repeated bool) {
	scope, ok := e.players[event.Player]
	if !ok {
		return rejected(fmt.Sprintf("unknown player %q", event.Player)), false
	}
	if event.ID == "" {
		return rejected("event without an ID"), false
	}
	if err := ctx.Err(); err != nil {
		return rejected(err.Error()), false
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
			return current.result, true
		case <-ctx.Done():
			return rejected(ctx.Err().Error()), true
		}
	}

	defer close(current.done)
	current.result = e.runWithinLimit(ctx, scope)
	return current.result, false
}

func (e *Engine) runWithinLimit(ctx context.Context, scope *scope) Result {
	if !e.spend(1) {
		return rejected(fmt.Sprintf("the match has reached its limit of %d resources", e.limit))
	}
	result := e.runRandom(ctx, scope)
	if result.Target == "" {
		e.spend(-1) // nothing was touched
	}
	return result
}

// spend takes n from the limit, or gives it back if n is negative. It reports
// whether there was enough left.
func (e *Engine) spend(n int) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.limit > 0 && e.used+n > e.limit {
		return false
	}
	e.used += n
	return true
}

// Status reports the mode and what is left of everybody's resources.
func (e *Engine) Status(ctx context.Context) (Status, error) {
	ctx, cancel := context.WithTimeout(ctx, e.timeout)
	defer cancel()

	status := Status{
		Mode:           e.mode,
		Infrastructure: e.infrastructure,
		Players:        map[string]Resources{},
		Limit:          e.limit,
	}
	e.mu.Lock()
	status.Used = e.used
	e.mu.Unlock()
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
		remaining, err := stage.Remaining(ctx)
		if err != nil {
			return Resources{}, err
		}
		sum.Total += stage.Total()
		// Somebody may have added resources during the match.
		sum.Remaining += min(remaining, stage.Total())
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
		e.logger.LogAttrs(ctx, slog.LevelDebug, "nothing to hit, trying another action", slog.Any("", result))
	}
	return result
}

func (a stageAction) execute(ctx context.Context) Result {
	start := time.Now()
	result := a.stage.Execute(ctx, a.name)
	result.Provider = a.provider
	result.Action = a.name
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
