// Package reporttest is a report.Handler that keeps what it would have sent,
// for the packages that may not import Sentry to say what they report.
package reporttest

import (
	"context"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/getsentry/sentry-go"

	"github.com/stratus-private-cloud/stratus-backend/internal/report"
)

// Sent is what has been reported so far.
type Sent struct{ tr *transport }

// Titles is the title of each event, in order.
func (s *Sent) Titles() []string {
	s.tr.mu.Lock()
	defer s.tr.mu.Unlock()
	return append([]string(nil), s.tr.titles...)
}

type transport struct {
	mu     sync.Mutex
	titles []string
}

func (t *transport) Configure(sentry.ClientOptions)        {}
func (t *transport) Flush(time.Duration) bool              { return true }
func (t *transport) FlushWithContext(context.Context) bool { return true }
func (t *transport) Close()                                {}
func (t *transport) SendEvent(e *sentry.Event) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.titles = append(t.titles, e.Exception[0].Type)
}

// New is a handler that logs nowhere and reports into what it returns.
func New(t *testing.T) (*report.Handler, *Sent) {
	t.Helper()
	sent := &Sent{tr: &transport{}}
	client, err := sentry.NewClient(sentry.ClientOptions{Dsn: "https://public@sentry.invalid/1", Transport: sent.tr})
	if err != nil {
		t.Fatal(err)
	}
	return report.New(slog.DiscardHandler, client), sent
}
