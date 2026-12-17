// Package mock is a chaos provider with made-up infrastructure. It needs no
// cloud account and can't break anything.
package mock

import (
	"context"
	"fmt"
	"math/rand"
	"slices"
	"strconv"
	"sync"

	"github.com/splieth/chaos-pong/chaos"
)

// kind is a type of resource and the action that destroys it.
type kind struct {
	option   string // config option for the number of resources
	fallback int    // number of resources without that option
	idPrefix string
	action   string
	done     string // message after the action
}

var kinds = []kind{
	{option: "instances", fallback: 5, idPrefix: "i-", action: "instance-terminate", done: "Terminated instance"},
	{option: "volumes", fallback: 3, idPrefix: "vol-", action: "volume-destroy", done: "Destroyed volume"},
	{option: "databases", fallback: 2, idPrefix: "db-", action: "database-drop", done: "Dropped database"},
}

// maxResources keeps a typo in the config from eating all the memory.
const maxResources = 1000

func init() {
	var actions []string
	for _, kind := range kinds {
		actions = append(actions, kind.action)
	}
	chaos.RegisterProvider("mock", chaos.Provider{
		Simulated: true,
		Actions:   actions,
		New:       newStage,
	})
}

// newStage makes up fresh resources, so every match starts with all of them.
// It skips resources that no configured action can destroy, or the health
// would never reach zero.
func newStage(_ chaos.Env, cfg chaos.ProviderConfig) (chaos.Stage, error) {
	if err := checkOptions(cfg.Options); err != nil {
		return chaos.Stage{}, err
	}

	var stage chaos.Stage
	var pools []*pool
	total := 0
	for _, kind := range kinds {
		if !cfg.HasAction(kind.action) {
			continue
		}
		count, err := kind.count(cfg.Options)
		if err != nil {
			return chaos.Stage{}, err
		}
		pool := newPool(kind, count)
		pools = append(pools, pool)
		stage.Actions = append(stage.Actions, pool)
		total += count
	}

	stage.Resources = func(context.Context) (chaos.Resources, error) {
		resources := chaos.Resources{Total: total}
		for _, pool := range pools {
			resources.Remaining += pool.remaining()
		}
		return resources, nil
	}
	return stage, nil
}

func checkOptions(options map[string]string) error {
	for name := range options {
		if !slices.ContainsFunc(kinds, func(k kind) bool { return k.option == name }) {
			return fmt.Errorf("unknown option %q", name)
		}
	}
	return nil
}

func (k kind) count(options map[string]string) (int, error) {
	value, ok := options[k.option]
	if !ok {
		return k.fallback, nil
	}
	count, err := strconv.Atoi(value)
	if err != nil || count < 0 || count > maxResources {
		return 0, fmt.Errorf("%s must be a number from 0 to %d, got %q", k.option, maxResources, value)
	}
	return count, nil
}

// pool holds the surviving resources of one kind. It is also the action that
// destroys them.
type pool struct {
	kind kind

	mu  sync.Mutex
	ids []string
}

func newPool(kind kind, count int) *pool {
	p := &pool{kind: kind}
	for range count {
		p.ids = append(p.ids, fmt.Sprintf("%s0%016x", kind.idPrefix, rand.Uint64()))
	}
	return p
}

func (p *pool) Name() string { return p.kind.action }

func (p *pool) Execute(context.Context) chaos.Result {
	p.mu.Lock()
	defer p.mu.Unlock()

	if len(p.ids) == 0 {
		return chaos.Failed("", "no "+p.kind.option+" left")
	}
	i := rand.Intn(len(p.ids))
	id := p.ids[i]
	p.ids = slices.Delete(p.ids, i, i+1)
	return chaos.Succeeded(id, p.kind.done)
}

func (p *pool) remaining() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.ids)
}
