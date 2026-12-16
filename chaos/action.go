package chaos

import (
	"context"
	"time"
)

// Action is a single kind of chaos, such as terminating an instance.
// Execute fills in Target, Success and Message. The Engine sets the rest.
type Action interface {
	Name() string
	Execute(ctx context.Context) Result
}

// Result describes what an action did.
type Result struct {
	Provider  string
	Action    string
	Target    string
	Success   bool
	Message   string
	Duration  time.Duration
	Timestamp time.Time
}

// Failed returns an unsuccessful result for target, which may be empty.
func Failed(target, message string) Result {
	return Result{Target: target, Message: message}
}

// Succeeded returns a successful result for target.
func Succeeded(target, message string) Result {
	return Result{Target: target, Success: true, Message: message}
}
