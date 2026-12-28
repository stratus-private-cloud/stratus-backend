package embed

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// ErrUnavailable is a tower that could not answer -- not started, killed,
// talking nonsense -- as opposed to one that answered with an error about
// the input. It says nothing about the picture or the query, so a pass that
// meets it tries again later rather than writing a verdict.
var ErrUnavailable = errors.New("embed: the helper is unavailable")

// LookupHelper finds stratus-embed. Unlike ffmpeg it is not required: without
// it, searching by content is the one thing missing, and the setting that
// turns it on says so.
func LookupHelper() string {
	path, err := exec.LookPath("stratus-embed")
	if err != nil {
		return ""
	}
	return path
}

// CallLimit is how long a tower is waited for (#678). A call is tens of
// milliseconds and a start about a second, so two minutes is a process that
// is not going to answer -- thrashing with the model mapped on a small
// machine -- and with no limit it held the one goroutine every background
// pass runs on, for good: nothing panicked, so nothing started it again.
const CallLimit = 2 * time.Minute

// tower is one of the model's halves in a process of its own, started by the
// first call and stopped after idle without one. One call at a time: the
// process runs one thread, and a second call could only queue inside it.
type tower struct {
	bin, model string
	idle       time.Duration
	// limit is how long one call may take, and CallLimit when it is zero.
	limit   time.Duration
	stopped func() // called with mu held when the process goes

	mu    sync.Mutex
	proc  *process
	timer *time.Timer
}

type process struct {
	cmd    *exec.Cmd
	in     io.WriteCloser
	out    *bufio.Reader
	stderr *tailBuffer
}

const (
	dtypeFloat32 = 1
	dtypeInt64   = 7
)

// run sends one tensor and reads the graph's outputs back, in its order.
func (t *tower) run(ctx context.Context, dtype byte, dims []uint32, data []byte) ([][]float32, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if t.proc == nil {
		p, err := start(t.bin, t.model) //nolint:contextcheck // outlives the call that starts it
		if err != nil {
			return nil, err
		}
		t.proc = p
	}
	if t.timer != nil {
		t.timer.Stop()
	}

	// Counted from here and not from the wait for the lock: what is limited
	// is the process, and whoever queues behind it is bounded by the same.
	limit := t.limit
	if limit <= 0 {
		limit = CallLimit
	}
	timed, cancel := context.WithTimeout(ctx, limit)
	defer cancel()

	// A call abandoned halfway leaves a frame half read, and there is nothing
	// in the protocol to find the next one by, so the process goes with it.
	p := t.proc
	unwatch := context.AfterFunc(timed, func() { _ = p.cmd.Process.Kill() })
	v, err := p.call(dtype, dims, data)
	unwatch()

	var answered *answerError
	switch {
	case err == nil, errors.As(err, &answered):
		t.timer = time.AfterFunc(t.idle, t.stopIdle)
		return v, err
	case ctx.Err() != nil:
		t.stopLocked()
		return nil, ctx.Err()
	case timed.Err() != nil:
		// The caller is still there, so this is the helper's failure and not
		// a cancellation: the passes put it off like any other.
		msg := strings.TrimSpace(p.stderr.String())
		t.stopLocked()
		return nil, fmt.Errorf("%w: %s: no answer in %s %s", ErrUnavailable, t.model, limit, msg)
	default:
		msg := strings.TrimSpace(p.stderr.String())
		t.stopLocked()
		return nil, fmt.Errorf("%w: %s: %w %s", ErrUnavailable, t.model, err, msg)
	}
}

// one is the output of a graph that has one, and a model with more is not the
// model asked for.
func one(outs [][]float32, err error) ([]float32, error) {
	if err != nil {
		return nil, err
	}
	if len(outs) != 1 {
		return nil, fmt.Errorf("%w: a graph of %d outputs", ErrUnavailable, len(outs))
	}
	return outs[0], nil
}

func (t *tower) stopIdle() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.stopLocked()
}

// stop ends the process now, which is also how the server shuts it down.
func (t *tower) stop() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.stopLocked()
}

func (t *tower) stopLocked() {
	if t.timer != nil {
		t.timer.Stop()
		t.timer = nil
	}
	if t.proc == nil {
		return
	}
	// EOF is the helper's way out; Kill is for one that is not reading.
	_ = t.proc.in.Close()
	done := make(chan struct{})
	go func(p *process) {
		_ = p.cmd.Wait()
		close(done)
	}(t.proc)
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		_ = t.proc.cmd.Process.Kill()
		<-done
	}
	t.proc = nil
	if t.stopped != nil {
		t.stopped()
	}
}

func start(bin, model string) (*process, error) {
	if bin == "" {
		return nil, fmt.Errorf("%w: stratus-embed is not installed", ErrUnavailable)
	}
	// Not a request's context: the process lives as long as its tower decides,
	// and stop is what ends it.
	cmd := exec.CommandContext(context.Background(), bin, model) //nolint:gosec // the helper found on PATH and the model's own file
	cmd.Env = helperEnv(os.Environ(), runtime.GOMAXPROCS(0))
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	stderr := &tailBuffer{}
	cmd.Stderr = stderr
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	return &process{cmd: cmd, in: in, out: bufio.NewReader(out), stderr: stderr}, nil
}

// threadsEnv is how many threads the helper gives a model. It reads the
// variable itself and takes one thread without it.
const threadsEnv = "STRATUS_EMBED_THREADS"

// helperEnv is the environment the helper starts in: this process's, with a
// thread per CPU it may use unless somebody already said how many (#669).
// Without it a first pass over a library ran on one core whatever the machine
// had. GOMAXPROCS follows a container's limit, so the count is the one the
// decoders are sized by, and one CPU is one thread as before.
func helperEnv(env []string, cpus int) []string {
	for _, kv := range env {
		if strings.HasPrefix(kv, threadsEnv+"=") {
			return env
		}
	}
	return append(slices.Clip(env), threadsEnv+"="+strconv.Itoa(max(1, cpus)))
}

// answerError is the helper refusing an input, with the process still sound.
type answerError struct{ msg string }

func (e *answerError) Error() string { return "embed: " + e.msg }

// maxReply bounds the floats a reply may claim to carry, so a corrupt header
// is an error and not an allocation. YuNet's twelve outputs are 134,400.
const maxReply = 1 << 20

func (p *process) call(dtype byte, dims []uint32, data []byte) ([][]float32, error) {
	head := make([]byte, 2, 2+4*len(dims))
	head[0], head[1] = dtype, byte(len(dims)) //nolint:gosec // a rank of two
	for _, d := range dims {
		head = binary.LittleEndian.AppendUint32(head, d)
	}
	if _, err := p.in.Write(append(head, data...)); err != nil {
		return nil, err
	}

	var reply [8]byte
	if _, err := io.ReadFull(p.out, reply[:]); err != nil {
		return nil, err
	}
	status, n := binary.LittleEndian.Uint32(reply[:4]), binary.LittleEndian.Uint32(reply[4:])
	if status != 0 {
		if n > maxReply {
			return nil, fmt.Errorf("a message of %d", n)
		}
		msg := make([]byte, n)
		if _, err := io.ReadFull(p.out, msg); err != nil {
			return nil, err
		}
		return nil, &answerError{string(msg)}
	}
	if n == 0 || n > 64 {
		return nil, fmt.Errorf("a reply of %d outputs", n)
	}
	outs := make([][]float32, n)
	left := uint32(maxReply)
	for o := range outs {
		if _, err := io.ReadFull(p.out, reply[:4]); err != nil {
			return nil, err
		}
		count := binary.LittleEndian.Uint32(reply[:4])
		if count > left {
			return nil, fmt.Errorf("a reply of more than %d", maxReply)
		}
		left -= count
		raw := make([]byte, 4*count)
		if _, err := io.ReadFull(p.out, raw); err != nil {
			return nil, err
		}
		v := make([]float32, count)
		for i := range v {
			v[i] = math.Float32frombits(binary.LittleEndian.Uint32(raw[4*i:]))
		}
		outs[o] = v
	}
	return outs, nil
}

// tailBuffer keeps the last of what the helper said on stderr, for the error
// that explains why it went.
type tailBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

const stderrKept = 4 << 10

func (b *tailBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.buf.Write(p)
	if over := b.buf.Len() - stderrKept; over > 0 {
		b.buf.Next(over)
	}
	return len(p), nil
}

func (b *tailBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}
