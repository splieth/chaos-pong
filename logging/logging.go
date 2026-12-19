// Package logging sets up slog the same way for the game, the server and the
// client.
package logging

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"math/rand/v2"
	"os"
)

// Options are what the flags say about the log.
type Options struct {
	Level slog.Level
	JSON  bool
}

// Flags adds -log-level and -log-format to flags.
func Flags(flags *flag.FlagSet) *Options {
	options := &Options{Level: slog.LevelInfo}
	flags.Func("log-level", "debug, info, warn or error (default info)", func(level string) error {
		if options.Level.UnmarshalText([]byte(level)) != nil {
			return errors.New("use debug, info, warn or error")
		}
		return nil
	})
	flags.Func("log-format", "text or json (default text)", func(format string) error {
		switch format {
		case "text":
			options.JSON = false
		case "json":
			options.JSON = true
		default:
			return errors.New("use text or json")
		}
		return nil
	})
	return options
}

// Logger returns a logger that writes to w.
func (o *Options) Logger(w io.Writer) *slog.Logger {
	handler := &slog.HandlerOptions{Level: o.Level}
	if o.JSON {
		return slog.New(slog.NewJSONHandler(w, handler))
	}
	return slog.New(slog.NewTextHandler(w, handler))
}

// ID returns a short random ID for a match or a connection.
func ID() string {
	return fmt.Sprintf("%08x", rand.Uint32())
}

// Fatal logs err and ends the program.
func Fatal(logger *slog.Logger, message string, err error) {
	Report(logger, message, err)
	os.Exit(1)
}

// Report logs err with a line for each of the errors joined in it. That keeps
// a list of config problems readable.
func Report(logger *slog.Logger, message string, err error) {
	for _, err := range flatten(err) {
		logger.Error(message, "err", err)
	}
}

func flatten(err error) []error {
	joined, ok := err.(interface{ Unwrap() []error })
	if !ok {
		return []error{err}
	}
	var all []error
	for _, err := range joined.Unwrap() {
		all = append(all, flatten(err)...)
	}
	return all
}
