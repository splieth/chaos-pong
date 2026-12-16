package chaos

import (
	"context"
	"fmt"
	"maps"
	"math/rand"
	"slices"
	"time"
)

// Engine runs chaos actions within one scope. Players on shared
// infrastructure use the same Engine, so actions must be safe for
// concurrent use.
type Engine struct {
	timeout time.Duration
	actions []providerAction
}

type providerAction struct {
	provider string
	action   Action
}

// Engines holds the engine for each player. On shared infrastructure both
// point to the same one.
type Engines struct {
	Left, Right *Engine
}

// NewEngines validates cfg and builds the engines for a match.
func NewEngines(cfg *Config) (Engines, error) {
	if err := cfg.Validate(); err != nil {
		return Engines{}, err
	}

	if cfg.Infrastructure == Shared {
		shared, err := newEngine("shared", cfg)
		return Engines{Left: shared, Right: shared}, err
	}

	left, err := newEngine("left", cfg)
	if err != nil {
		return Engines{}, err
	}
	right, err := newEngine("right", cfg)
	return Engines{Left: left, Right: right}, err
}

func newEngine(scope string, cfg *Config) (*Engine, error) {
	engine := &Engine{timeout: cfg.Timeout}
	env := Env{Scope: scope, DryRun: cfg.Mode == DryRun}

	for _, name := range slices.Sorted(maps.Keys(cfg.Providers)) {
		provider, providerCfg := providers[name], cfg.Providers[name]
		if !cfg.uses(provider, providerCfg) {
			continue
		}
		actions, err := provider.New(env, providerCfg)
		if err != nil {
			return nil, fmt.Errorf("creating chaos provider %s: %w", name, err)
		}
		for _, action := range actions {
			engine.actions = append(engine.actions, providerAction{provider: name, action: action})
		}
	}
	return engine, nil
}

// Random executes a randomly chosen action and gives it the configured
// timeout. Without any actions, or with a context that is already done, it
// returns a failed result.
func (e *Engine) Random(ctx context.Context) Result {
	if len(e.actions) == 0 {
		result := Failed("", "no chaos actions available")
		result.Timestamp = time.Now()
		return result
	}

	ctx, cancel := context.WithTimeout(ctx, e.timeout)
	defer cancel()
	return e.actions[rand.Intn(len(e.actions))].execute(ctx)
}

func (p providerAction) execute(ctx context.Context) Result {
	start := time.Now()

	var result Result
	if err := ctx.Err(); err != nil {
		result = Failed("", err.Error())
	} else {
		result = p.action.Execute(ctx)
	}

	result.Provider = p.provider
	result.Action = p.action.Name()
	result.Timestamp = start
	result.Duration = time.Since(start)
	return result
}
