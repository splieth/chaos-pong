package chaos

import (
	"context"
	"fmt"
	"math/rand"
	"time"
)

// Engine runs chaos actions within one scope. Players on shared
// infrastructure use the same Engine, so actions must be safe for
// concurrent use.
type Engine struct {
	actions []providerAction
}

type providerAction struct {
	provider string
	action   Action
}

// NewEngine builds the actions of all enabled providers for scope.
func NewEngine(scope string, cfg *Config) (*Engine, error) {
	engine := &Engine{}
	for name, providerCfg := range cfg.Providers {
		if !providerCfg.Enabled {
			continue
		}
		factory, ok := providers[name]
		if !ok {
			return nil, fmt.Errorf("unknown chaos provider: %s", name)
		}
		actions, err := factory(scope, providerCfg)
		if err != nil {
			return nil, fmt.Errorf("creating chaos provider %s: %w", name, err)
		}
		for _, action := range actions {
			engine.actions = append(engine.actions, providerAction{provider: name, action: action})
		}
	}
	return engine, nil
}

// Random executes a randomly chosen action. Without any actions, or with a
// context that is already done, it returns a failed result.
func (e *Engine) Random(ctx context.Context) Result {
	if len(e.actions) == 0 {
		result := Failed("", "no chaos actions available")
		result.Timestamp = time.Now()
		return result
	}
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
