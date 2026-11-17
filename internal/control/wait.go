package control

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"time"

	"github.com/kiltum/term/internal/protocol"
)

// WaitOptions controls a pane wait.
type WaitOptions struct {
	// Match returns as soon as the visible text contains this string.
	Match string
	// Regex treats Match as a Go regular expression.
	Regex bool
	// Quiet returns after this long without new output. Zero disables the
	// quiet condition.
	Quiet time.Duration
	// Timeout bounds the wait. Zero uses 30 seconds.
	Timeout time.Duration
	// JoinWrapped applies to the captured text returned with the result.
	JoinWrapped bool
	// MaxBytes bounds the returned text. Zero uses DefaultCaptureBytes.
	MaxBytes int
}

// WaitResult reports why a wait finished.
type WaitResult struct {
	// Matched reports that Match was found.
	Matched bool `json:"matched"`
	// Quiet reports that Quiet elapsed without new output.
	Quiet bool `json:"quiet"`
	// TimedOut reports that the deadline passed first.
	TimedOut bool `json:"timed_out"`
	// Elapsed is the time spent waiting.
	Elapsed time.Duration `json:"elapsed_ns"`
	// Capture is the pane text at the end of the wait.
	Capture Capture `json:"capture"`
}

// Wait blocks until the pane's visible text matches, goes quiet, or the
// timeout expires. The pane is captured between short ticks; output that
// arrives and disappears within one tick can be missed, so use Match for
// one-shot command output.
func (s *Session) Wait(ctx context.Context, id protocol.PaneID, opts WaitOptions) (WaitResult, error) {
	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	var re *regexp.Regexp
	if opts.Regex && opts.Match != "" {
		var err error
		re, err = regexp.Compile(opts.Match)
		if err != nil {
			return WaitResult{}, err
		}
	}
	start := time.Now()
	lastChange := start
	lastRev := s.paneRevision(id)
	for {
		snap, err := s.Capture(ctx, id, CaptureOptions{JoinWrapped: opts.JoinWrapped, MaxBytes: opts.MaxBytes})
		if err != nil {
			return WaitResult{}, err
		}
		if opts.Match != "" {
			hit := strings.Contains(snap.Text, opts.Match)
			if re != nil {
				hit = re.MatchString(snap.Text)
			}
			if hit {
				return WaitResult{Matched: true, Elapsed: time.Since(start), Capture: snap}, nil
			}
		}
		now := time.Now()
		rev := s.paneRevision(id)
		if rev != lastRev {
			lastRev = rev
			lastChange = now
		}
		if opts.Quiet > 0 && now.Sub(lastChange) >= opts.Quiet && now.Sub(start) >= opts.Quiet {
			return WaitResult{Quiet: true, Elapsed: now.Sub(start), Capture: snap}, nil
		}
		if now.Sub(start) >= timeout {
			return WaitResult{TimedOut: true, Elapsed: now.Sub(start), Capture: snap}, nil
		}
		wait := 100 * time.Millisecond
		if remaining := timeout - now.Sub(start); remaining < wait {
			wait = remaining
		}
		if opts.Quiet > 0 {
			if remaining := opts.Quiet - now.Sub(lastChange); remaining > 0 && remaining < wait {
				wait = remaining
			}
		}
		if wait <= 0 {
			wait = time.Millisecond
		}
		s.mu.Lock()
		ch := s.waitChanLocked()
		s.mu.Unlock()
		select {
		case <-ctx.Done():
			return WaitResult{}, ctx.Err()
		case <-ch:
		case <-time.After(wait):
		}
	}
}

// WaitForText waits until the visible text contains want.
func (s *Session) WaitForText(ctx context.Context, id protocol.PaneID, want string, timeout time.Duration) (Capture, error) {
	res, err := s.Wait(ctx, id, WaitOptions{Match: want, Timeout: timeout})
	if err != nil {
		return Capture{}, err
	}
	if !res.Matched {
		if res.TimedOut {
			return res.Capture, errors.New("control: timed out waiting for text")
		}
		return res.Capture, errors.New("control: wait ended without a match")
	}
	return res.Capture, nil
}

// paneRevision returns a counter that changes when the pane receives frames.
func (s *Session) paneRevision(id protocol.PaneID) uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	if p := s.panes[id]; p != nil {
		return p.rev
	}
	return 0
}
