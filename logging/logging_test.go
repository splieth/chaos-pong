package logging

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"io"
	"regexp"
	"testing"

	"github.com/splieth/chaos-pong/logging/logtest"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func parse(args ...string) (*Options, error) {
	flags := flag.NewFlagSet("test", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	options := Flags(flags)
	return options, flags.Parse(args)
}

func TestFlags_Defaults(t *testing.T) {
	options, err := parse()
	require.NoError(t, err)
	var out bytes.Buffer
	logger := options.Logger(&out)

	logger.Debug("too quiet")
	logger.Info("hello", "player", "left")

	assert.NotContains(t, out.String(), "too quiet")
	assert.Contains(t, out.String(), "level=INFO msg=hello player=left\n")
}

func TestFlags_Level(t *testing.T) {
	tests := map[string][]string{
		"debug": {"debug", "info", "warn", "error"},
		"info":  {"info", "warn", "error"},
		"warn":  {"warn", "error"},
		"error": {"error"},
	}
	for level, want := range tests {
		t.Run(level, func(t *testing.T) {
			options, err := parse("-log-level", level, "-log-format", "text")
			require.NoError(t, err)
			var out bytes.Buffer
			logger := options.Logger(&out)

			logger.Debug("debug")
			logger.Info("info")
			logger.Warn("warn")
			logger.Error("error")

			var got []string
			for _, match := range regexp.MustCompile(`msg=(\w+)`).FindAllStringSubmatch(out.String(), -1) {
				got = append(got, match[1])
			}
			assert.Equal(t, want, got)
		})
	}
}

func TestFlags_JSON(t *testing.T) {
	options, err := parse("-log-format", "json")
	require.NoError(t, err)
	var out bytes.Buffer

	options.Logger(&out).Info("hello", "player", "left")

	assert.Regexp(t, `^\{"time":"[^"]+","level":"INFO","msg":"hello","player":"left"\}\n$`, out.String())
}

func TestFlags_Invalid(t *testing.T) {
	_, err := parse("-log-level", "loud")
	assert.ErrorContains(t, err, "use debug, info, warn or error")

	_, err = parse("-log-format", "xml")
	assert.ErrorContains(t, err, "use text or json")
}

func TestID(t *testing.T) {
	seen := map[string]bool{}
	for range 100 {
		id := ID()
		assert.Regexp(t, `^[0-9a-f]{8}$`, id)
		seen[id] = true
	}
	assert.Greater(t, len(seen), 90)
}

func TestReport(t *testing.T) {
	tests := map[string]struct {
		err  error
		want []any
	}{
		"one error": {errors.New("no config"), []any{"no config"}},
		"wrapped":   {fmt.Errorf("reading: %w", errors.New("no config")), []any{"reading: no config"}},
		"joined":    {errors.Join(errors.New("first"), errors.New("second")), []any{"first", "second"}},
		"nested": {
			errors.Join(errors.Join(errors.New("first"), errors.New("second")), errors.New("third")),
			[]any{"first", "second", "third"},
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			logger, log := logtest.New()

			Report(logger, "the chaos can't start", tt.err)

			var got []any
			for _, line := range log.Find("the chaos can't start") {
				assert.Equal(t, "ERROR", line["level"])
				got = append(got, line["err"])
			}
			assert.Equal(t, tt.want, got)
		})
	}
}
