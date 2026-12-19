// Package logtest captures what a test logs.
package logtest

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"sync"
)

// Line is a log line with its attributes. Groups are nested maps.
type Line map[string]any

// Log collects lines. It is safe for concurrent use.
type Log struct {
	mu  sync.Mutex
	raw bytes.Buffer
}

// New returns a logger that keeps everything, down to debug.
func New() (*slog.Logger, *Log) {
	log := &Log{}
	return slog.New(slog.NewJSONHandler(log, &slog.HandlerOptions{Level: slog.LevelDebug})), log
}

func (l *Log) Write(line []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.raw.Write(line)
}

// Lines returns all lines so far, oldest first.
func (l *Log) Lines() []Line {
	l.mu.Lock()
	defer l.mu.Unlock()

	var lines []Line
	decoder := json.NewDecoder(bytes.NewReader(l.raw.Bytes()))
	for decoder.More() {
		var line Line
		if err := decoder.Decode(&line); err != nil {
			panic(err) // the handler only writes JSON
		}
		lines = append(lines, line)
	}
	return lines
}

// Find returns the lines with the given message.
func (l *Log) Find(message string) []Line {
	var found []Line
	for _, line := range l.Lines() {
		if line[slog.MessageKey] == message {
			found = append(found, line)
		}
	}
	return found
}

// Attrs returns the line without its time, level and message.
func (l Line) Attrs() map[string]any {
	attrs := map[string]any{}
	for key, value := range l {
		if key != slog.TimeKey && key != slog.LevelKey && key != slog.MessageKey {
			attrs[key] = value
		}
	}
	return attrs
}
