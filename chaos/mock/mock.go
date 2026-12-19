// Package mock is a chaos provider with made-up infrastructure. It needs no
// cloud account and can't break anything.
package mock

import (
	"context"
	"errors"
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
	chaos.RegisterProvider("mock", provider{})
}

type provider struct{}

func (provider) Info() chaos.Info {
	info := chaos.Info{Simulated: true}
	for _, kind := range kinds {
		info.Actions = append(info.Actions, kind.action)
		info.Options = append(info.Options, kind.option)
	}
	return info
}

func (provider) Check(cfg chaos.ProviderConfig) error {
	var errs []error
	for _, kind := range kinds {
		_, err := kind.count(cfg.Options)
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}

// Open makes up fresh resources, so every match starts with all of them. It
// skips resources that no configured action can destroy, or the health would
// never reach zero.
func (provider) Open(_ context.Context, _ chaos.Env, cfg chaos.ProviderConfig) (chaos.Stage, error) {
	opened := &stage{}
	for _, kind := range kinds {
		if !cfg.HasAction(kind.action) {
			continue
		}
		count, err := kind.count(cfg.Options)
		if err != nil {
			return nil, err
		}
		opened.pools = append(opened.pools, newPool(kind, count))
		opened.total += count
	}
	return opened, nil
}

// stage has one pool of resources for each of its actions.
type stage struct {
	pools []*pool
	total int
}

func (s *stage) Actions() []string {
	var actions []string
	for _, pool := range s.pools {
		actions = append(actions, pool.kind.action)
	}
	return actions
}

func (s *stage) Execute(_ context.Context, action string) chaos.Result {
	for _, pool := range s.pools {
		if pool.kind.action == action {
			return pool.destroy()
		}
	}
	return chaos.Failed("", "unknown action "+action)
}

func (s *stage) Total() int { return s.total }

func (s *stage) Remaining(context.Context) (int, error) {
	remaining := 0
	for _, pool := range s.pools {
		remaining += pool.remaining()
	}
	return remaining, nil
}

func (s *stage) Close() error { return nil }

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

// pool holds the surviving resources of one kind.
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

// destroy takes a random resource out of the pool.
func (p *pool) destroy() chaos.Result {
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
