// Package chaos breaks infrastructure on request. It doesn't know which game
// is asking: a game creates an Engine for its players, sends an Event whenever
// one of them messes up and shows the Status.
package chaos

import (
	"log/slog"
	"time"
)

// Result describes what an action did. A Stage fills in Target, Success and
// Message. The Engine sets the rest.
type Result struct {
	Provider  string
	Action    string
	Target    string
	Success   bool
	Message   string
	Duration  time.Duration
	Timestamp time.Time
}

// Failed returns an unsuccessful result for target. An empty target means
// that nothing was touched, so the Engine is free to try another action.
func Failed(target, message string) Result {
	return Result{Target: target, Message: message}
}

// Succeeded returns a successful result for target.
func Succeeded(target, message string) Result {
	return Result{Target: target, Success: true, Message: message}
}

// LogValue lists the fields that are set. Logged under an empty key, they end
// up on the top level of the line.
func (r Result) LogValue() slog.Value {
	var attrs []slog.Attr
	add := func(key, value string) {
		if value != "" {
			attrs = append(attrs, slog.String(key, value))
		}
	}
	add("provider", r.Provider)
	add("action", r.Action)
	add("target", r.Target)
	attrs = append(attrs, slog.Bool("success", r.Success))
	add("message", r.Message)
	if r.Duration > 0 {
		attrs = append(attrs, slog.Duration("duration", r.Duration))
	}
	return slog.GroupValue(attrs...)
}
