package report

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/getsentry/sentry-go"

	"github.com/stratus-private-cloud/stratus-backend/internal/config"
)

// transport keeps what would have been sent.
type transport struct {
	mu     sync.Mutex
	events []*sentry.Event
}

func (t *transport) Configure(sentry.ClientOptions)        {}
func (t *transport) Flush(time.Duration) bool              { return true }
func (t *transport) FlushWithContext(context.Context) bool { return true }
func (t *transport) Close()                                {}
func (t *transport) SendEvent(e *sentry.Event) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.events = append(t.events, e)
}

func (t *transport) sent() []*sentry.Event {
	t.mu.Lock()
	defer t.mu.Unlock()
	return append([]*sentry.Event(nil), t.events...)
}

func newLogger(t *testing.T, level slog.Level) (*slog.Logger, *transport, *bytes.Buffer) {
	t.Helper()
	tr := &transport{}
	client, err := sentry.NewClient(sentry.ClientOptions{
		Dsn:       "https://public@sentry.invalid/1",
		Transport: tr,
	})
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	next := slog.NewJSONHandler(&buf, &slog.HandlerOptions{Level: level})
	return slog.New(New(next, client)), tr, &buf
}

func TestAnErrorIsReportedAndStillLogged(t *testing.T) {
	t.Parallel()
	log, tr, buf := newLogger(t, slog.LevelInfo)

	log.With("task", "sweep").Error("collecting orphan blobs",
		"err", errors.New("bucket unreachable"), "dsn", config.Secret("s3://k:hunter2@x/b"))

	sent := tr.sent()
	if len(sent) != 1 {
		t.Fatalf("sent %d events, want 1", len(sent))
	}
	ex := sent[0].Exception[0]
	if ex.Type != "collecting orphan blobs" || ex.Value != "bucket unreachable" {
		t.Errorf("exception = %q / %q", ex.Type, ex.Value)
	}
	fields := sent[0].Contexts["log"]
	if fields["task"] != "sweep" {
		t.Errorf("an attribute added with With is missing: %v", fields)
	}
	if strings.Contains(fields["dsn"].(string), "hunter2") {
		t.Errorf("a secret reached the report: %v", fields["dsn"])
	}
	if !strings.Contains(buf.String(), "collecting orphan blobs") {
		t.Error("the error was reported but not logged")
	}

	// Grouping is on the stack, so its top has to be whoever logged and not
	// the logger: otherwise every error would be one issue.
	frames := ex.Stacktrace.Frames
	if top := frames[len(frames)-1]; top.Function != "TestAnErrorIsReportedAndStillLogged" {
		t.Errorf("the stack ends in %s.%s", top.Module, top.Function)
	}
}

func TestOnlyErrorsAreReported(t *testing.T) {
	t.Parallel()
	log, tr, _ := newLogger(t, slog.LevelDebug)

	log.Info("indexed media", "files", 3)
	log.Warn("skipped collecting orphan blobs")

	if n := len(tr.sent()); n != 0 {
		t.Errorf("sent %d events for lines below error", n)
	}
}

// A client hanging up is logged and not reported, and only when the error is
// the hang-up: a real failure logged under a cancelled request still is.
func TestAnAbandonedRequestIsNotReported(t *testing.T) {
	t.Parallel()
	log, tr, buf := newLogger(t, slog.LevelInfo)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	log.ErrorContext(ctx, "reading what has a picture", "err", fmt.Errorf("read media states: %w", ctx.Err()))
	if n := len(tr.sent()); n != 0 {
		t.Errorf("sent %d events for a request the client abandoned", n)
	}
	if !strings.Contains(buf.String(), "reading what has a picture") {
		t.Error("the abandoned request was not logged")
	}

	log.ErrorContext(ctx, "reading what has a picture", "err", errors.New("disk I/O error"))
	if n := len(tr.sent()); n != 1 {
		t.Errorf("sent %d events, want 1 for a failure that is not the hang-up", n)
	}
}

// A log level above error quiets the log, and must not quiet the report with it.
func TestAnErrorIsReportedWhenTheLogIsQuieter(t *testing.T) {
	t.Parallel()
	log, tr, buf := newLogger(t, slog.LevelError+4)

	log.Error("indexing media", "err", "boom")

	if n := len(tr.sent()); n != 1 {
		t.Errorf("sent %d events, want 1", n)
	}
	if buf.Len() != 0 {
		t.Errorf("logged below the configured level: %s", buf.String())
	}
}

func TestTheSameErrorIsSentOncePerWindow(t *testing.T) {
	t.Parallel()
	log, tr, _ := newLogger(t, slog.LevelInfo)

	for range 5 {
		log.Error("indexing media", "err", "store unreachable")
	}
	log.Error("indexing media", "err", "something else")

	if n := len(tr.sent()); n != 2 {
		t.Errorf("sent %d events, want one per distinct error", n)
	}
}

func TestTheBudgetCapsDistinctErrors(t *testing.T) {
	t.Parallel()
	b := &budget{seen: map[string]struct{}{}}
	now := time.Now()

	allowed := 0
	for i := range windowCap * 2 {
		if b.allow(strings.Repeat("x", i+1), now) {
			allowed++
		}
	}
	if allowed != windowCap {
		t.Errorf("allowed %d, want %d", allowed, windowCap)
	}
	if !b.allow("x", now.Add(window)) {
		t.Error("a new window did not reset the budget")
	}
}

func TestAPanicIsReportedFromWhereItHappened(t *testing.T) {
	t.Parallel()
	log, tr, _ := newLogger(t, slog.LevelInfo)

	func() {
		defer func() {
			if p := recover(); p != nil {
				log.Error("panic in the background", "err", p)
			}
		}()
		explode()
	}()

	frames := tr.sent()[0].Exception[0].Stacktrace.Frames
	if top := frames[len(frames)-1]; top.Function != "explode" {
		t.Errorf("the stack ends in %s, want the function that panicked", top.Function)
	}
}

func explode() { panic("boom") }

// A request whose handler logged why it failed is one event, not two, and the
// event is the handler's.
func TestARequestIsReportedOnce(t *testing.T) {
	t.Parallel()
	log, tr, buf := newLogger(t, slog.LevelInfo)
	ctx := Request(context.Background())

	log.ErrorContext(ctx, "web: cannot make a segment", "err", errors.New("no decoder"))
	log.ErrorContext(Summary(ctx), "request", "method", "GET", "path", "/files/a/b.mov", "status", 500)

	sent := tr.sent()
	if len(sent) != 1 || sent[0].Exception[0].Type != "web: cannot make a segment" {
		t.Fatalf("sent %d events, want the handler's alone", len(sent))
	}
	if !strings.Contains(buf.String(), `"msg":"request"`) {
		t.Error("the request line was not logged")
	}
}

// A 500 nobody logged a reason for has only its summary, which then says what
// was asked rather than "request", and groups by that rather than by a stack
// every request shares.
func TestASilentFailureIsReportedByItsSummary(t *testing.T) {
	t.Parallel()
	log, tr, _ := newLogger(t, slog.LevelInfo)

	log.ErrorContext(Summary(Request(context.Background())), "request",
		"method", "GET", "path", "/files/2004/holiday.mov", "status", 500)
	// The next request is its own: what the first reported says nothing of it.
	log.ErrorContext(Summary(Request(context.Background())), "request",
		"method", "PROPFIND", "path", "/", "status", 500)

	sent := tr.sent()
	if len(sent) != 2 {
		t.Fatalf("sent %d events, want 2", len(sent))
	}
	if ex := sent[0].Exception[0]; ex.Type != "500 GET /files" || len(sent[0].Fingerprint) != 1 || sent[0].Fingerprint[0] != "500 GET /files" {
		t.Errorf("titled %q, grouped by %v", ex.Type, sent[0].Fingerprint)
	}
	if ex := sent[1].Exception[0]; ex.Type != "500 PROPFIND /" {
		t.Errorf("titled %q", ex.Type)
	}
}

// An error the client's hang-up explains does not count as the report, so a
// real one after it still is.
func TestAnAbandonedErrorDoesNotStandForTheRequest(t *testing.T) {
	t.Parallel()
	log, tr, _ := newLogger(t, slog.LevelInfo)
	ctx, cancel := context.WithCancel(Request(context.Background()))
	cancel()

	log.ErrorContext(ctx, "listing", "err", ctx.Err())
	log.ErrorContext(Summary(ctx), "request", "method", "GET", "path", "/x", "status", 500)

	if n := len(tr.sent()); n != 1 {
		t.Errorf("sent %d events, want the summary", n)
	}
}
