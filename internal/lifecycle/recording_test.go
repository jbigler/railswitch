package lifecycle

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jbigler/railswitch/internal/attachments"
	"github.com/jbigler/railswitch/internal/requests"
	"github.com/jbigler/railswitch/internal/sys"
	"github.com/jbigler/railswitch/internal/transcribe"
)

func recordingStream(t *testing.T, host, text string) []byte {
	t.Helper()
	data, err := json.Marshal(attachments.Recording{V: 1, Text: text, URL: "http://" + host + "/", DurationMS: 12000, VideoBytes: 4100,
		Viewport: attachments.Viewport{W: 1280, H: 720, DPR: 1},
		Actions:  []attachments.Action{{TMS: 4000, Kind: "click", URL: "http://" + host + "/", Box: &attachments.Box{W: 5, H: 5}, Label: "button", Text: "Save"}}})
	if err != nil {
		t.Fatal(err)
	}
	video := append([]byte{0x1A, 0x45, 0xDF, 0xA3}, bytes.Repeat([]byte{7}, 4096)...)
	return append(append(data, '\n'), video...)
}

// fakeTranscriber answers the transcriber's runs as the image would: it
// writes into the folder mounted at /out, every frame but those in
// missing (1-based).
func fakeTranscriber(t *testing.T, analysis string, missing ...int) func([]string) {
	return func(argv []string) {
		if len(argv) < 2 || argv[1] != "run" {
			return
		}
		out := ""
		for i, a := range argv {
			if a == "-v" && strings.HasSuffix(argv[i+1], ":/out:rw,Z") {
				out = strings.TrimSuffix(argv[i+1], ":/out:rw,Z")
			}
		}
		img := transcribe.Tag()
		at := slices.Index(argv, img)
		switch argv[at+1] {
		case "analyze":
			os.WriteFile(filepath.Join(out, "analysis.json"), []byte(analysis), 0o600)
			os.WriteFile(filepath.Join(out, "recording.webm"), append([]byte{0x1A, 0x45, 0xDF, 0xA3}, 1, 2, 3), 0o600)
		case "frames":
			for i := range argv[at+4:] {
				if slices.Contains(missing, i+1) {
					continue
				}
				pic := image.NewRGBA(image.Rect(0, 0, 64, 36))
				for p := range pic.Pix {
					pic.Pix[p] = byte(i * 40)
				}
				pic.Set(0, 0, color.White)
				var b bytes.Buffer
				jpeg.Encode(&b, pic, nil)
				os.WriteFile(filepath.Join(out, fmt.Sprintf("%d.jpg", i+1)), b.Bytes(), 0o600)
			}
		}
	}
}

// D265–D268: a recording is written processing and queued only once
// processed; processing runs the transcriber locked down, checks what it
// wrote and writes the timeline; a failure is kept with its reason and
// can be processed again.
func TestProcessRecording(t *testing.T) {
	e := setup(t)
	e.editProject(t, func(s string) string {
		return strings.Replace(s, "use = \"local:probe@1\"\nrun = \"service\"", "use = \"local:probe@1\"\nrun = \"service\"\ndefault = true", 1)
	})
	_, in, err := e.l.load(ctx, "feat")
	if err != nil {
		t.Fatal(err)
	}
	host := in.Values["worktree.host"]
	ws := e.l.WS.Root

	rec, err := e.l.AgentRecording(ctx, "feat", "feat", bytes.NewReader(recordingStream(t, host, "")))
	if err != nil || rec.Status != attachments.Processing || rec.Kind != attachments.KindRecorded {
		t.Fatalf("recording: %+v %v", rec, err)
	}
	if l, _ := requests.Read(ws, "feat"); len(l.Requests) != 0 {
		t.Fatalf("in the list before processing: %+v", l)
	}

	// nothing said and no note: failed, with its reason
	e.f.Before = fakeTranscriber(t, `{"duration_ms":12000,"segments":[],"scenes_ms":[]}`)
	if _, err := e.l.ProcessRequest(ctx, "feat", rec.ID); err == nil {
		t.Fatal("a recording with nothing said and no note was processed")
	}
	got, _ := attachments.Get(ws, "feat", rec.ID)
	if got.Status != attachments.Failed || !strings.Contains(got.Error, "nothing was said") {
		t.Fatalf("failed record: %+v", got)
	}

	// processed again with speech: queued, with its timeline
	e.f.Before = fakeTranscriber(t, `{"duration_ms":12000,"segments":[{"start_ms":3000,"end_ms":5000,"text":"save should be green"}],"scenes_ms":[6000]}`)
	done, err := e.l.ProcessRequest(ctx, "feat", rec.ID)
	if err != nil || done.Status != attachments.Queued {
		t.Fatalf("processed: %+v %v", done, err)
	}
	dir := filepath.Join(attachments.Dir(ws, "feat"), rec.ID)
	md, err := os.ReadFile(filepath.Join(dir, "request.md"))
	if err != nil || !strings.Contains(string(md), "> save should be green") || !strings.Contains(string(md), `clicked "Save"`) {
		t.Fatalf("request.md: %s %v", md, err)
	}
	for _, f := range []string{"1.jpg", attachments.VideoFile, attachments.TimelineFile} {
		if _, err := os.Stat(filepath.Join(dir, f)); err != nil {
			t.Error(err)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, attachments.UploadFile)); err == nil {
		t.Error("the upload was kept after processing")
	}
	l, _ := requests.Read(ws, "feat")
	if len(l.Waiting()) != 1 || l.Requests[0].ID != rec.ID || l.Requests[0].Kind != attachments.KindRecorded {
		t.Fatalf("list: %+v", l)
	}
	if text, err := e.l.requestText("feat", l.Requests[0]); err != nil || !strings.Contains(text, "[Recorded request "+rec.ID+": 0:12") {
		t.Fatalf("typed as %q %v", text, err)
	}
	// locked down: no network, every capability dropped, the video read-only
	var runs [][]string
	for _, c := range e.f.Calls {
		if len(c) > 1 && c[0] == "podman" && c[1] == "run" {
			runs = append(runs, c)
		}
	}
	if len(runs) != 3 { // analyze; analyze and frames
		t.Fatalf("%d transcriber runs", len(runs))
	}
	for _, want := range []string{"--network=none", "--cap-drop=all", "no-new-privileges", "--read-only", "--memory=3g", "--userns=keep-id"} {
		if !slices.Contains(runs[2], want) {
			t.Errorf("a transcriber run lacks %s: %v", want, runs[2])
		}
	}
	if !slices.ContainsFunc(runs[2], func(a string) bool { return strings.HasSuffix(a, ":/in/video.webm:ro,Z") }) {
		t.Errorf("the video isn't read-only: %v", runs[2])
	}
	// done: processing it again is refused
	if _, err := e.l.ProcessRequest(ctx, "feat", rec.ID); !errors.Is(err, ErrProcessed) {
		t.Errorf("processed twice: %v", err)
	}

	// a transcriber that leaves something it shouldn't, or fails: failed
	rec2, err := e.l.AgentRecording(ctx, "feat", "feat", bytes.NewReader(recordingStream(t, host, "make it green")))
	if err != nil {
		t.Fatal(err)
	}
	e.f.Before = nil
	e.f.On([]string{"podman", "run"}, sys.Result{Stderr: []byte("ffmpeg: Invalid data")}, errors.New("exit status 1"))
	if _, err := e.l.ProcessRequest(ctx, "feat", rec2.ID); err == nil {
		t.Fatal("a failed transcriber was processed")
	}
	if got, _ := attachments.Get(ws, "feat", rec2.ID); got.Status != attachments.Failed || !strings.Contains(got.Error, "Invalid data") {
		t.Errorf("failed transcriber: %+v", got)
	}
	if !slices.ContainsFunc(e.f.Calls, func(c []string) bool {
		return slices.Equal(c, []string{"podman", "rm", "-f", "--ignore", "railswitch-transcribe-" + rec2.ID})
	}) {
		t.Error("a failed run's container wasn't removed by name")
	}
}

// D267: processing stopped (its job cancelled) leaves the request failed,
// not processing with nothing on it.
func TestProcessRecordingStopped(t *testing.T) {
	e := setup(t)
	e.editProject(t, func(s string) string {
		return strings.Replace(s, "use = \"local:probe@1\"\nrun = \"service\"", "use = \"local:probe@1\"\nrun = \"service\"\ndefault = true", 1)
	})
	_, in, err := e.l.load(ctx, "feat")
	if err != nil {
		t.Fatal(err)
	}
	rec, err := e.l.AgentRecording(ctx, "feat", "feat", bytes.NewReader(recordingStream(t, in.Values["worktree.host"], "note")))
	if err != nil {
		t.Fatal(err)
	}
	stop, cancel := context.WithCancel(ctx)
	e.f.Before = func(argv []string) {
		if len(argv) > 1 && argv[1] == "run" {
			cancel()
			// the record says so before the container is cleaned up
			deadline := time.Now().Add(2 * time.Second)
			for {
				if got, _ := attachments.Get(e.l.WS.Root, "feat", rec.ID); got.Status == attachments.Failed || time.Now().After(deadline) {
					return
				}
				time.Sleep(5 * time.Millisecond)
			}
		}
	}
	e.f.On([]string{"podman", "run"}, sys.Result{}, context.Canceled)
	if _, err := e.l.ProcessRequest(stop, "feat", rec.ID); err == nil {
		t.Fatal("a stopped run succeeded")
	}
	if got, _ := attachments.Get(e.l.WS.Root, "feat", rec.ID); got.Status != attachments.Failed || !strings.Contains(got.Error, "stopped") {
		t.Errorf("stopped: %+v", got)
	}
}

// A moment the video has no picture for (a recording of snapshots can
// end on one) is one frame fewer, not a failed recording.
func TestProcessRecordingMissingFrame(t *testing.T) {
	e := setup(t)
	e.editProject(t, func(s string) string {
		return strings.Replace(s, "use = \"local:probe@1\"\nrun = \"service\"", "use = \"local:probe@1\"\nrun = \"service\"\ndefault = true", 1)
	})
	_, in, err := e.l.load(ctx, "feat")
	if err != nil {
		t.Fatal(err)
	}
	rec, err := e.l.AgentRecording(ctx, "feat", "feat", bytes.NewReader(recordingStream(t, in.Values["worktree.host"], "make it green")))
	if err != nil {
		t.Fatal(err)
	}
	analysis := `{"duration_ms":12000,"segments":[],"scenes_ms":[]}`
	shots := attachments.PlanFrames(12000, []attachments.Action{{TMS: 4000, Kind: "click"}}, nil)
	e.f.Before = fakeTranscriber(t, analysis, len(shots))
	done, err := e.l.ProcessRequest(ctx, "feat", rec.ID)
	if err != nil || done.Status != attachments.Queued {
		t.Fatalf("processed: %+v %v", done, err)
	}
	tl, err := attachments.ReadTimeline(e.l.WS.Root, "feat", rec.ID)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, en := range tl.Entries {
		n += len(en.Frames)
	}
	if n == 0 || n >= len(shots) {
		t.Errorf("%d frames of %d planned, one missing", n, len(shots))
	}
}
