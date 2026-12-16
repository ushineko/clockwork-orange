/*
Package sdworker runs Stable Diffusion generation in a child process (spec 035).

The native library and the GPU driver state it creates are loaded once per
process and never given back, so generating inside the daemon or the GUI left
those processes holding gigabytes after every run (issue #71). Open starts the
running executable again with Arg as its only argument; that copy loads the
library and the model, generates, and exits when the session is closed, taking
all of that memory with it.

The two sides speak newline-delimited JSON. The parent writes plain JSON lines
to the worker's stdin. The worker prefixes each of its lines with linePrefix,
so anything else on its stdout (text the native library printed itself) is
recognised and passed on as a log line instead of breaking the stream.
*/
package sdworker

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/draw"
	"io"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/ushineko/clockwork-orange/internal/sdgen"
)

// Arg is the only argument a worker is started with. Both mains check for it
// before anything else (MaybeRun), so it never reaches cobra or the GUI's flags.
const Arg = "--sd-worker"

// protocolVersion changes whenever a message changes shape.
const protocolVersion = 1

// linePrefix starts every line the worker writes. The record separator keeps
// it from appearing in ordinary log text.
const linePrefix = "\x1eCWO-SD "

// closeTimeout is how long Close waits for the worker to exit on its own. A
// variable so a test can shorten it.
var closeTimeout = 10 * time.Second

// Message types.
const (
	tOpen     = "open"
	tOpened   = "opened"
	tGenerate = "generate"
	tImage    = "image"
	tLog      = "log"
	tStep     = "step"
	tError    = "error"
)

// wireOptions are the sdgen.Options fields that cross the process boundary;
// the callbacks stay in the parent.
type wireOptions struct {
	LibDir    string `json:"lib_dir"`
	ModelPath string `json:"model_path"`
	Backend   string `json:"backend"`
	Device    int    `json:"device"`
	Threads   int    `json:"threads"`
}

type message struct {
	T       string         `json:"t"`
	Version int            `json:"v,omitempty"`
	Options *wireOptions   `json:"options,omitempty"`
	Request *sdgen.Request `json:"request,omitempty"`
	Level   sdgen.LogLevel `json:"level,omitempty"`
	Line    string         `json:"line,omitempty"`
	Step    int            `json:"step,omitempty"`
	Steps   int            `json:"steps,omitempty"`
	Width   int            `json:"width,omitempty"`
	Height  int            `json:"height,omitempty"`
	Pix     []byte         `json:"pix,omitempty"`
	Err     string         `json:"err,omitempty"`
}

// MaybeRun serves as a worker and exits when the process was started with Arg;
// otherwise it returns at once. Call it first in main.
func MaybeRun() {
	if len(os.Args) != 2 || os.Args[1] != Arg {
		return
	}
	if err := Serve(os.Stdin, os.Stdout, sdgen.Open); err != nil {
		fmt.Fprintln(os.Stderr, "clockwork-orange "+Arg+":", err)
		os.Exit(1)
	}
	os.Exit(0)
}

// lineWriter writes prefixed messages; the library's callbacks call it from
// its own threads while Serve writes results.
type lineWriter struct {
	mu sync.Mutex
	w  io.Writer
}

func (lw *lineWriter) send(m message) error {
	b, err := json.Marshal(m)
	if err != nil {
		return fmt.Errorf("encode %s message: %w", m.T, err)
	}
	lw.mu.Lock()
	defer lw.mu.Unlock()
	if _, err := io.WriteString(lw.w, linePrefix+string(b)+"\n"); err != nil {
		return fmt.Errorf("write %s message: %w", m.T, err)
	}
	return nil
}

/*
Serve is the worker side: read an open message from in, load the model with
open, then answer generate messages until in ends, and close the session.
A failure to load or to generate is reported to the parent as an error
message; Serve itself returns an error only when the stream is unusable.
*/
func Serve(in io.Reader, out io.Writer, open sdgen.Opener) error {
	r := bufio.NewReader(in)
	w := &lineWriter{w: out}

	first, err := readMessage(r)
	if err != nil {
		return fmt.Errorf("read open: %w", err)
	}
	if first.T != tOpen || first.Options == nil {
		return w.send(message{T: tError, Err: fmt.Sprintf("expected %q, got %q", tOpen, first.T)})
	}
	if first.Version != protocolVersion {
		return w.send(message{T: tError, Err: fmt.Sprintf(
			"worker protocol %d, caller protocol %d: the program was upgraded while running; restart it",
			protocolVersion, first.Version)})
	}
	o := first.Options
	sess, err := open(sdgen.Options{
		LibDir: o.LibDir, ModelPath: o.ModelPath, Backend: o.Backend, Device: o.Device, Threads: o.Threads,
		OnLog: func(level sdgen.LogLevel, line string) {
			_ = w.send(message{T: tLog, Level: level, Line: line})
		},
		OnStep: func(step, steps int) {
			_ = w.send(message{T: tStep, Step: step, Steps: steps})
		},
	})
	if err != nil {
		return w.send(message{T: tError, Err: err.Error()})
	}
	defer sess.Close()
	if err := w.send(message{T: tOpened}); err != nil {
		return err
	}

	for {
		m, err := readMessage(r)
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("read request: %w", err)
		}
		if m.T != tGenerate || m.Request == nil {
			return w.send(message{T: tError, Err: fmt.Sprintf("expected %q, got %q", tGenerate, m.T)})
		}
		img, err := sess.Generate(*m.Request)
		if err != nil {
			if err := w.send(message{T: tError, Err: err.Error()}); err != nil {
				return err
			}
			continue
		}
		n := toNRGBA(img)
		if err := w.send(message{T: tImage, Width: n.Rect.Dx(), Height: n.Rect.Dy(), Pix: n.Pix}); err != nil {
			return err
		}
	}
}

func readMessage(r *bufio.Reader) (message, error) {
	line, err := r.ReadBytes('\n')
	if len(bytes.TrimSpace(line)) == 0 {
		if err == nil {
			err = errors.New("empty line")
		}
		return message{}, err
	}
	var m message
	if jerr := json.Unmarshal(line, &m); jerr != nil {
		return message{}, fmt.Errorf("decode: %w", jerr)
	}
	return m, nil
}

// toNRGBA returns img as a tightly packed NRGBA at the origin.
func toNRGBA(img image.Image) *image.NRGBA {
	if n, ok := img.(*image.NRGBA); ok && n.Rect.Min == (image.Point{}) && n.Stride == 4*n.Rect.Dx() {
		return n
	}
	b := img.Bounds()
	n := image.NewNRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	draw.Draw(n, n.Rect, img, b.Min, draw.Src)
	return n
}

// Open is an sdgen.Opener that generates in a worker process: the running
// executable started again with Arg.
func Open(opts sdgen.Options) (sdgen.Session, error) {
	exe, err := selfPath()
	if err != nil {
		return nil, fmt.Errorf("start the Stable Diffusion worker: %w", err)
	}
	// No context: the session's lifetime is Close, which ends or kills the worker.
	return start(exec.CommandContext(context.Background(), exe, Arg), opts) //nolint:gosec // the running program itself
}

// selfPath is the running program. On Linux /proc/self/exe still names this
// build after an upgrade replaced the file on disk.
func selfPath() (string, error) {
	if runtime.GOOS == "linux" {
		if _, err := os.Stat("/proc/self/exe"); err == nil {
			return "/proc/self/exe", nil
		}
	}
	exe, err := os.Executable()
	if err != nil {
		return "", fmt.Errorf("locate the running program: %w", err)
	}
	return exe, nil
}

// client is the parent's side of one worker.
type client struct {
	stdin io.WriteCloser
	enc   *json.Encoder
	wait  func() error // reaps the worker once its output has ended
	kill  func()
	msgs  chan message // results; closed after the worker has exited
	exit  error        // the worker's exit status, set before msgs closes
	opts  sdgen.Options
}

// start runs cmd as a worker and loads the model in it.
func start(cmd *exec.Cmd, opts sdgen.Options) (sdgen.Session, error) {
	// Not os.Stderr: in the Windows GUI that is no usable handle. Whatever
	// the library prints there joins its other log lines instead.
	cmd.Stderr = &logWriter{log: opts.OnLog}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, fmt.Errorf("worker stdin: %w", err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, fmt.Errorf("worker stdout: %w", err)
	}
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("start the Stable Diffusion worker: %w", err)
	}
	return connect(stdin, stdout, cmd.Wait, func() { _ = cmd.Process.Kill() }, opts)
}

// logWriter passes each line written to it to log as a debug line. exec
// copies the worker's stderr into it and waits for the copy before Wait
// returns.
type logWriter struct {
	log     func(sdgen.LogLevel, string)
	partial []byte
}

func (w *logWriter) Write(p []byte) (int, error) {
	w.partial = append(w.partial, p...)
	for {
		i := bytes.IndexByte(w.partial, '\n')
		if i < 0 {
			return len(p), nil
		}
		if line := strings.TrimRight(string(w.partial[:i]), "\r"); line != "" && w.log != nil {
			w.log(sdgen.LogDebug, line)
		}
		w.partial = w.partial[i+1:]
	}
}

// connect speaks to a started worker and loads the model in it.
func connect(stdin io.WriteCloser, stdout io.Reader, wait func() error, kill func(), opts sdgen.Options,
) (sdgen.Session, error) {
	c := &client{
		stdin: stdin, enc: json.NewEncoder(stdin), wait: wait, kill: kill,
		msgs: make(chan message, 4), opts: opts,
	}
	go c.read(stdout)

	err := c.send(message{T: tOpen, Version: protocolVersion, Options: &wireOptions{
		LibDir: opts.LibDir, ModelPath: opts.ModelPath, Backend: opts.Backend,
		Device: opts.Device, Threads: opts.Threads,
	}})
	var m message
	if err == nil {
		m, err = c.await()
	}
	if err == nil && m.T != tOpened {
		err = fmt.Errorf("stable diffusion worker answered %q to open", m.T)
	}
	if err != nil {
		c.Close()
		return nil, err
	}
	return c, nil
}

// read hands log and step messages to the callbacks, results to msgs, and any
// other line to OnLog; at the end of the stream it reaps the worker.
func (c *client) read(stdout io.Reader) {
	r := bufio.NewReader(stdout)
	for {
		line, err := r.ReadString('\n')
		if text := strings.TrimRight(line, "\r\n"); text != "" {
			c.dispatch(text)
		}
		if err != nil {
			break
		}
	}
	c.exit = c.wait()
	close(c.msgs)
}

func (c *client) dispatch(text string) {
	i := strings.Index(text, linePrefix)
	if i < 0 {
		c.log(sdgen.LogDebug, text)
		return
	}
	if i > 0 { // the library printed without a newline before our line
		c.log(sdgen.LogDebug, text[:i])
	}
	var m message
	if err := json.Unmarshal([]byte(text[i+len(linePrefix):]), &m); err != nil {
		c.log(sdgen.LogWarn, "unreadable worker message: "+err.Error())
		return
	}
	switch m.T {
	case tLog:
		c.log(m.Level, m.Line)
	case tStep:
		if c.opts.OnStep != nil {
			c.opts.OnStep(m.Step, m.Steps)
		}
	default:
		c.msgs <- m
	}
}

func (c *client) log(level sdgen.LogLevel, line string) {
	if c.opts.OnLog != nil {
		c.opts.OnLog(level, line)
	}
}

func (c *client) send(m message) error {
	if err := c.enc.Encode(m); err != nil {
		return fmt.Errorf("write to the Stable Diffusion worker: %w", err)
	}
	return nil
}

// await returns the next result. An error message becomes an error, and so
// does a worker that exits instead of answering.
func (c *client) await() (message, error) {
	m, ok := <-c.msgs
	if !ok {
		status := "it exited"
		if c.exit != nil {
			status = c.exit.Error()
		}
		return message{}, fmt.Errorf("stable diffusion worker stopped without answering: %s", status)
	}
	if m.T == tError {
		return message{}, errors.New(m.Err)
	}
	return m, nil
}

func (c *client) Generate(req sdgen.Request) (image.Image, error) {
	if err := c.send(message{T: tGenerate, Request: &req}); err != nil {
		return nil, err
	}
	m, err := c.await()
	if err != nil {
		return nil, err
	}
	if m.T != tImage {
		return nil, fmt.Errorf("stable diffusion worker answered %q to generate", m.T)
	}
	if m.Width <= 0 || m.Height <= 0 || len(m.Pix) != 4*m.Width*m.Height {
		return nil, fmt.Errorf("stable diffusion worker sent %d bytes for a %dx%d image", len(m.Pix), m.Width, m.Height)
	}
	n := image.NewNRGBA(image.Rect(0, 0, m.Width, m.Height))
	copy(n.Pix, m.Pix)
	return n, nil
}

// Close ends the worker's input so it frees the model and exits, and waits
// for that; a worker still running after closeTimeout is killed.
func (c *client) Close() {
	_ = c.stdin.Close()
	timer := time.NewTimer(closeTimeout)
	defer timer.Stop()
	for {
		select {
		case _, ok := <-c.msgs:
			if !ok {
				return
			}
		case <-timer.C:
			c.kill()
			for range c.msgs { //nolint:revive // drain until the reader has reaped the worker
			}
			return
		}
	}
}
