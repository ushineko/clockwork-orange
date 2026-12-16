package sdworker

import (
	"bufio"
	"errors"
	"image"
	"image/color"
	"io"
	"os"
	"os/exec"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ushineko/clockwork-orange/internal/sdgen"
)

// workerEnv selects what TestMain does when the test binary is started as a
// worker by the process tests.
const workerEnv = "SDWORKER_TEST_MODE"

func TestMain(m *testing.M) {
	switch os.Getenv(workerEnv) {
	case "":
		os.Exit(m.Run())
	case "fake":
		_, _ = os.Stderr.WriteString("ggml_vulkan: a line on stderr\n")
		serveAndExit(fakeOpen)
	case "crash":
		serveAndExit(func(o sdgen.Options) (sdgen.Session, error) {
			return &fakeSession{opts: o, onGenerate: func() { os.Exit(3) }}, nil
		})
	case "hang":
		serveAndExit(func(o sdgen.Options) (sdgen.Session, error) {
			return &fakeSession{opts: o, onClose: func() { select {} }}, nil
		})
	case "real":
		serveAndExit(sdgen.Open)
	}
}

func serveAndExit(open sdgen.Opener) {
	if err := Serve(os.Stdin, os.Stdout, open); err != nil {
		os.Exit(1)
	}
	os.Exit(0)
}

// pattern is an image every pixel of which differs, alpha included.
func pattern(w, h int) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.SetNRGBA(x, y, color.NRGBA{R: uint8(x), G: uint8(y), B: uint8(x ^ y), A: uint8(255 - x)}) //nolint:gosec // test pattern
		}
	}
	return img
}

type fakeSession struct {
	opts       sdgen.Options
	onGenerate func()
	onClose    func()
	closed     bool
}

func (f *fakeSession) Generate(req sdgen.Request) (image.Image, error) {
	if f.onGenerate != nil {
		f.onGenerate()
	}
	if req.Prompt == "fail" {
		return nil, errors.New("the sampler failed")
	}
	f.opts.OnLog(sdgen.LogInfo, "generating "+req.Prompt)
	f.opts.OnStep(1, 2)
	f.opts.OnStep(2, 2)
	return pattern(req.Width, req.Height), nil
}

func (f *fakeSession) Close() {
	if f.onClose != nil {
		f.onClose()
	}
	f.closed = true
}

func fakeOpen(o sdgen.Options) (sdgen.Session, error) {
	if o.ModelPath == "missing.safetensors" {
		return nil, errors.New("load model missing.safetensors: no such file")
	}
	return &fakeSession{opts: o}, nil
}

// recorder collects the parent-side callbacks.
type recorder struct {
	mu    sync.Mutex
	logs  []string
	steps [][2]int
}

func (r *recorder) options(model string) sdgen.Options {
	return sdgen.Options{
		LibDir: "/lib", ModelPath: model, Backend: "vulkan", Device: 1, Threads: 3,
		OnLog: func(_ sdgen.LogLevel, line string) {
			r.mu.Lock()
			defer r.mu.Unlock()
			r.logs = append(r.logs, line)
		},
		OnStep: func(step, steps int) {
			r.mu.Lock()
			defer r.mu.Unlock()
			r.steps = append(r.steps, [2]int{step, steps})
		},
	}
}

// pipeWorker runs Serve in a goroutine and connects to it over in-memory pipes.
func pipeWorker(open sdgen.Opener, opts sdgen.Options) (sdgen.Session, error) {
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	done := make(chan error, 1)
	go func() {
		err := Serve(inR, outW, open)
		_ = outW.Close()
		done <- err
	}()
	return connect(inW, outR, func() error { return <-done }, func() { _ = inR.Close() }, opts)
}

func TestImageRoundTripAndCallbacks(t *testing.T) {
	var rec recorder
	var got sdgen.Options
	sess, err := pipeWorker(func(o sdgen.Options) (sdgen.Session, error) {
		got = o
		return fakeOpen(o)
	}, rec.options("model.safetensors"))
	require.NoError(t, err)

	img, err := sess.Generate(sdgen.Request{Prompt: "a lake", Width: 40, Height: 24, Steps: 2})
	require.NoError(t, err)
	sess.Close()

	assert.Equal(t, pattern(40, 24), img, "pixels survive the trip exactly")
	assert.Equal(t, []string{"generating a lake"}, rec.logs)
	assert.Equal(t, [][2]int{{1, 2}, {2, 2}}, rec.steps)
	assert.Equal(t, "/lib", got.LibDir)
	assert.Equal(t, "model.safetensors", got.ModelPath)
	assert.Equal(t, "vulkan", got.Backend)
	assert.Equal(t, 1, got.Device)
	assert.Equal(t, 3, got.Threads)
}

func TestOpenErrorIsReturned(t *testing.T) {
	var rec recorder
	_, err := pipeWorker(fakeOpen, rec.options("missing.safetensors"))
	require.ErrorContains(t, err, "load model missing.safetensors: no such file")
}

func TestGenerateErrorKeepsTheSession(t *testing.T) {
	var rec recorder
	sess, err := pipeWorker(fakeOpen, rec.options("model.safetensors"))
	require.NoError(t, err)
	defer sess.Close()

	_, err = sess.Generate(sdgen.Request{Prompt: "fail", Width: 8, Height: 8})
	require.ErrorContains(t, err, "the sampler failed")
	img, err := sess.Generate(sdgen.Request{Prompt: "again", Width: 8, Height: 8})
	require.NoError(t, err)
	assert.Equal(t, 8, img.Bounds().Dx())
}

func TestSessionIsClosedInTheWorker(t *testing.T) {
	var rec recorder
	var fake *fakeSession
	sess, err := pipeWorker(func(o sdgen.Options) (sdgen.Session, error) {
		fake = &fakeSession{opts: o}
		return fake, nil
	}, rec.options("model.safetensors"))
	require.NoError(t, err)
	sess.Close()
	assert.True(t, fake.closed)
}

// scriptedWorker reads the open message, writes lines verbatim and ends its
// output.
func scriptedWorker(lines ...string) (sdgen.Session, *recorder, error) {
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	go func() {
		_, _ = readMessage(bufio.NewReader(inR))
		for _, l := range lines {
			_, _ = io.WriteString(outW, l)
		}
		_ = outW.Close() // ended, as a worker's stdout does when it exits
		_, _ = io.Copy(io.Discard, inR)
	}()
	rec := &recorder{}
	sess, err := connect(inW, outR, func() error { return nil }, func() { _ = inR.Close() }, rec.options("m"))
	return sess, rec, err
}

func TestUnprefixedOutputBecomesLogLines(t *testing.T) {
	sess, rec, err := scriptedWorker(
		"ggml_vulkan: Found 1 Vulkan devices\n",
		"partial line without newline"+linePrefix+`{"t":"opened"}`+"\n",
	)
	require.NoError(t, err, "the stream continues past text the library printed")
	sess.Close()
	assert.Equal(t, []string{"ggml_vulkan: Found 1 Vulkan devices", "partial line without newline"}, rec.logs)
}

func TestVersionMismatchNamesBothVersions(t *testing.T) {
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	go func() {
		_, _ = io.WriteString(inW, `{"t":"open","v":99,"options":{}}`+"\n")
		_ = inW.Close()
	}()
	go func() {
		_ = Serve(inR, outW, fakeOpen)
		_ = outW.Close()
	}()
	out, err := io.ReadAll(outR)
	require.NoError(t, err)
	assert.Contains(t, string(out), "worker protocol 1, caller protocol 99")
}

func TestWorkerThatEndsWithoutAnsweringIsAnError(t *testing.T) {
	_, _, err := scriptedWorker()
	require.ErrorContains(t, err, "stopped without answering")
}

// processWorker starts this test binary as a worker in the given mode.
func processWorker(t *testing.T, mode string, opts sdgen.Options) (*exec.Cmd, sdgen.Session, error) {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), os.Args[0]) //nolint:gosec // the test binary
	cmd.Env = append(os.Environ(), workerEnv+"="+mode)
	sess, err := start(cmd, opts)
	return cmd, sess, err
}

func TestProcessWorkerGeneratesAndIsReaped(t *testing.T) {
	var rec recorder
	cmd, sess, err := processWorker(t, "fake", rec.options("model.safetensors"))
	require.NoError(t, err)
	img, err := sess.Generate(sdgen.Request{Prompt: "a lake", Width: 16, Height: 16})
	require.NoError(t, err)
	assert.Equal(t, pattern(16, 16), img)
	sess.Close()
	require.NotNil(t, cmd.ProcessState, "Close waited for the worker")
	assert.True(t, cmd.ProcessState.Success())
	assert.Contains(t, rec.logs, "ggml_vulkan: a line on stderr", "the worker's stderr reaches OnLog")
}

func TestProcessWorkerCrashIsAnErrorNotAHang(t *testing.T) {
	var rec recorder
	_, sess, err := processWorker(t, "crash", rec.options("model.safetensors"))
	require.NoError(t, err)
	defer sess.Close()

	done := make(chan error, 1)
	go func() {
		_, err := sess.Generate(sdgen.Request{Prompt: "a lake", Width: 8, Height: 8})
		done <- err
	}()
	select {
	case err := <-done:
		require.ErrorContains(t, err, "exit status 3")
	case <-time.After(30 * time.Second):
		t.Fatal("Generate hung on a dead worker")
	}
}

func TestCloseKillsAWorkerThatDoesNotExit(t *testing.T) {
	old := closeTimeout
	closeTimeout = 200 * time.Millisecond
	defer func() { closeTimeout = old }()

	var rec recorder
	cmd, sess, err := processWorker(t, "hang", rec.options("model.safetensors"))
	require.NoError(t, err)
	sess.Close()
	require.NotNil(t, cmd.ProcessState, "Close reaped the killed worker")
	assert.False(t, cmd.ProcessState.Success())
}

// TestLiveGenerateInWorker drives the real library and a real checkpoint in a
// worker process (spec 035, the integration-boundary criterion). Gated like
// sdgen's live test: CLOCKWORK_LIVE_SD=1, CLOCKWORK_SD_LIB, CLOCKWORK_SD_MODEL.
func TestLiveGenerateInWorker(t *testing.T) {
	if os.Getenv("CLOCKWORK_LIVE_SD") != "1" {
		t.Skip("set CLOCKWORK_LIVE_SD=1, CLOCKWORK_SD_LIB and CLOCKWORK_SD_MODEL to run")
	}
	lib, model := os.Getenv("CLOCKWORK_SD_LIB"), os.Getenv("CLOCKWORK_SD_MODEL")
	require.NotEmpty(t, lib, "CLOCKWORK_SD_LIB")
	require.NotEmpty(t, model, "CLOCKWORK_SD_MODEL")

	var rec recorder
	opts := rec.options(model)
	opts.LibDir, opts.Backend, opts.Device, opts.Threads = lib, "", -1, 0
	cmd, sess, err := processWorker(t, "real", opts)
	require.NoError(t, err)
	img, err := sess.Generate(sdgen.Request{Prompt: "a red apple on a table", Width: 256, Height: 256, Steps: 4, CFGScale: 7, Seed: 7})
	require.NoError(t, err)
	sess.Close()

	require.Equal(t, 256, img.Bounds().Dx())
	require.NotEmpty(t, rec.steps, "sampling progress reached the parent")
	require.NotEmpty(t, rec.logs, "library log lines reached the parent")
	require.NotNil(t, cmd.ProcessState)
	require.True(t, cmd.ProcessState.Success(), "the worker freed the model and exited cleanly")
	first, varied := img.At(0, 0), false
	for y := 0; y < 256 && !varied; y += 16 {
		for x := 0; x < 256; x += 16 {
			if img.At(x, y) != first {
				varied = true
			}
		}
	}
	require.True(t, varied, "the image is not flat")
}
