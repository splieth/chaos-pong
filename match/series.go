package match

import (
	"log/slog"

	"github.com/splieth/chaos-pong/sim"
)

// Round is a match that Series can play. *Match is one.
type Round interface {
	Step(in sim.Input) []Hit
	View() View
	Close() []Hit
}

// Series plays one match after the other on this computer. It isn't safe for
// concurrent use.
type Series struct {
	start  func() (Round, error)
	logger *slog.Logger

	current Round
	fresh   []Hit        // not yet returned by Step
	next    chan started // nil unless a match is starting
	notice  string
}

type started struct {
	round Round
	err   error
}

// NewSeries starts the first match. start has to create a new one every time.
// The logger is for matches that can't start.
func NewSeries(start func() (Round, error), logger *slog.Logger) (*Series, error) {
	first, err := start()
	if err != nil {
		return nil, err
	}
	return &Series{start: start, logger: logger, current: first}, nil
}

// Step plays the current match. It never waits for the next one.
func (s *Series) Step(in sim.Input) []Hit {
	if s.next != nil {
		select {
		case next := <-s.next:
			s.next = nil
			s.begin(next)
		default:
		}
	}
	fresh := s.fresh
	s.fresh = nil
	if s.next != nil {
		return fresh
	}
	return append(fresh, s.current.Step(in)...)
}

func (s *Series) begin(next started) {
	if next.err != nil {
		s.logger.Error("the next match can't start", "err", next.err)
		s.notice = "The next match can't start, try again"
		return
	}
	s.current = next.round
	s.notice = ""
}

// View shows the current match, or the last one until the next one starts.
func (s *Series) View() View {
	view := s.current.View()
	if s.notice != "" {
		view.Notice = s.notice
	}
	return view
}

// Rematch closes the match if it is over and starts the next one in the
// background. Otherwise it does nothing.
func (s *Series) Rematch() {
	if s.next != nil || !s.current.View().Over() {
		return
	}
	s.fresh = append(s.fresh, s.current.Close()...)
	s.notice = "Starting the next match"
	next := make(chan started, 1)
	s.next = next
	go func() {
		round, err := s.start()
		next <- started{round: round, err: err}
	}()
}

// Close waits for a match that is starting and closes the current one. It
// returns the hits that Step hasn't returned yet.
func (s *Series) Close() []Hit {
	if s.next != nil {
		next := <-s.next
		s.next = nil
		if next.err == nil {
			s.current = next.round
		}
	}
	fresh := s.fresh
	s.fresh = nil
	return append(fresh, s.current.Close()...)
}
