// Package transcribe is the machine's transcription image (D266,
// docs/recordings.md): its Containerfile and script, embedded, built the
// first time a recording is processed, and the two locked-down runs that
// turn a recording into a transcript, scene changes and frames. Nothing
// here trusts what the container writes: package attachments checks it.
package transcribe

import (
	"context"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/jbigler/railswitch/internal/podman"
	"github.com/jbigler/railswitch/internal/safefile"
	"github.com/jbigler/railswitch/internal/sys"
)

//go:embed files
var files embed.FS

// Base is the image the Containerfile builds on, pulled before the build
// (railswitch builds with --pull=never).
const Base = "docker.io/library/python:3.12-slim-bookworm"

// Timeout is how long one recording's processing may take (D266).
const Timeout = 10 * time.Minute

// Limits of a run.
const (
	memory    = "3g"
	pidsLimit = "256"
	threads   = "4"
)

// Tag is the image's tag: its files' hash, so a railswitch whose
// Containerfile or script changed builds a new one.
func Tag() string {
	h := sha256.New()
	_ = fs.WalkDir(files, "files", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := fs.ReadFile(files, p)
		if err != nil {
			return err
		}
		fmt.Fprintf(h, "%s %d\n", p, len(data))
		h.Write(data)
		return nil
	})
	return "localhost/railswitch-transcribe:" + hex.EncodeToString(h.Sum(nil))[:12]
}

// Built reports whether the image is there.
func Built(ctx context.Context, r sys.Runner) (bool, error) {
	return podman.Podman{R: r}.ImageExists(ctx, Tag())
}

// Ensure builds the image when it isn't there, writing the build's output
// to progress. The build downloads sherpa-onnx and the models, each
// checked against its pinned sha256 (the Containerfile).
func Ensure(ctx context.Context, r sys.Runner, progress io.Writer) error {
	p := podman.Podman{R: r}
	if ok, err := p.ImageExists(ctx, Tag()); err != nil || ok {
		return err
	}
	fmt.Fprintf(progress, "preparing transcription (first time only): building %s\n", Tag())
	if ok, err := p.ImageExists(ctx, Base); err != nil {
		return err
	} else if !ok {
		if err := p.PullOnly(ctx, Base); err != nil {
			return fmt.Errorf("pulling %s: %w", Base, err)
		}
	}
	dir, err := os.MkdirTemp("", "railswitch-transcribe-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	sub, err := fs.Sub(files, "files")
	if err != nil {
		return err
	}
	if err := os.CopyFS(dir, sub); err != nil {
		return err
	}
	return p.Build(ctx, podman.BuildArgs{File: filepath.Join(dir, "Containerfile"), Tag: Tag(), Context: dir, Progress: progress})
}

// Lock takes the machine's transcription lock in dataDir, waiting while
// another recording is processed (one at a time, D266); waiting is called
// once when it has to wait.
func Lock(ctx context.Context, dataDir string, waiting func()) (func(), error) {
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return nil, err
	}
	p := filepath.Join(dataDir, "transcribe.lock")
	f, err := os.OpenFile(p, os.O_RDWR|os.O_CREATE|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return nil, err
	}
	told := false
	for {
		err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			return func() { f.Close() }, nil
		}
		if !errors.Is(err, syscall.EWOULDBLOCK) && !errors.Is(err, syscall.EINTR) {
			f.Close()
			return nil, fmt.Errorf("lock %s: %w", p, err)
		}
		if !told && waiting != nil {
			waiting()
			told = true
		}
		select {
		case <-ctx.Done():
			f.Close()
			return nil, ctx.Err()
		case <-time.After(time.Second):
		}
	}
}

// Run is one locked-down run of the image for a recording: the video
// read-only at /in/video.webm, out (0700, the host user's) read-write at
// /out, no network, all capabilities dropped, memory and processes capped,
// as the host user. name is the container's, removed by exact name when
// the run is cut short.
type Run struct {
	R     sys.Runner
	Video string // the recording, on the host
	Out   string // an empty folder for what the run writes
	Name  string // the container's name
}

func (c Run) run(ctx context.Context, args ...string) error {
	deadline, ok := ctx.Deadline()
	secs := int(Timeout / time.Second)
	if ok {
		secs = max(1, int(time.Until(deadline)/time.Second))
	}
	argv := []string{"run", "--rm", "--name", c.Name, "--pull=never",
		"--network=none", "--cap-drop=all", "--security-opt", "no-new-privileges",
		"--memory=" + memory, "--memory-swap=" + memory, "--pids-limit=" + pidsLimit,
		"--read-only", "--tmpfs", "/tmp", "--userns=keep-id", "--user", strconv.Itoa(os.Getuid()) + ":" + strconv.Itoa(os.Getgid()),
		"--timeout", strconv.Itoa(secs),
		"-e", "OMP_NUM_THREADS=" + threads,
		"-v", c.Video + ":/in/video.webm:ro,Z", "-v", c.Out + ":/out:rw,Z",
		Tag()}
	argv = append(argv, args...)
	res, err := c.R.Run(ctx, sys.Cmd{Name: "podman", Args: argv, Timeout: time.Duration(secs+30) * time.Second, KillGrace: 5 * time.Second})
	if err != nil {
		// a run cut short can leave its container: remove it by name
		_ = podman.Podman{R: c.R}.RemoveContainer(context.WithoutCancel(ctx), c.Name)
		return fmt.Errorf("the transcriber failed: %w%s", err, tail(res.Stderr))
	}
	return nil
}

// tail is the end of the transcriber's stderr, made printable: it is about
// a hostile file.
func tail(b []byte) string {
	if len(b) > 400 {
		b = b[len(b)-400:]
	}
	s := strings.TrimSpace(safefile.Printable(strings.ToValidUTF8(string(b), "")))
	if s == "" {
		return ""
	}
	return ": " + s
}

// Analyze writes <out>/analysis.json and <out>/recording.webm.
func (c Run) Analyze(ctx context.Context) error {
	return c.run(ctx, "analyze", "/in/video.webm", "/out")
}

// Frames writes <out>/1.jpg … one per time, in ms.
func (c Run) Frames(ctx context.Context, times []int64) error {
	args := []string{"frames", "/in/video.webm", "/out"}
	for _, t := range slices.Clone(times) {
		args = append(args, strconv.FormatFloat(float64(t)/1000, 'f', 3, 64))
	}
	return c.run(ctx, args...)
}
