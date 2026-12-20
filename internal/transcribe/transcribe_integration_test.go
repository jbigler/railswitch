//go:build integration

package transcribe

import (
	"context"
	"image"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/jbigler/railswitch/internal/attachments"
	"github.com/jbigler/railswitch/internal/sys"
)

// TestTranscribe builds the image and runs both steps on a recording:
// RAILSWITCH_TEST_RECORDING names a WebM with speech in it, or with none
// when RAILSWITCH_TEST_SILENT is set.
func TestTranscribe(t *testing.T) {
	video := os.Getenv("RAILSWITCH_TEST_RECORDING")
	if video == "" {
		t.Skip("RAILSWITCH_TEST_RECORDING names no recording")
	}
	ctx := context.Background()
	r := sys.Exec{}
	if err := Ensure(ctx, r, os.Stderr); err != nil {
		t.Fatal(err)
	}
	out := t.TempDir()
	run := Run{R: r, Video: video, Out: out, Name: "railswitch-transcribe-test"}
	if err := run.Analyze(ctx); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(out, "analysis.json"))
	if err != nil {
		t.Fatal(err)
	}
	an, err := attachments.ParseAnalysis(data)
	if err != nil {
		t.Fatal(err)
	}
	if len(an.Segments) == 0 && os.Getenv("RAILSWITCH_TEST_SILENT") == "" {
		t.Fatalf("nothing transcribed: %s", data)
	}
	t.Logf("%d ms, segments %+v, scenes %v", an.DurationMS, an.Segments, an.ScenesMS)
	// the whole pipeline: plan, take, keep, then the timeline
	rec := &attachments.Recording{V: 1, URL: "http://feat.shop.localhost/", DurationMS: an.DurationMS,
		Actions: []attachments.Action{{TMS: 9000, Kind: "click", URL: "http://feat.shop.localhost/", Box: &attachments.Box{W: 1, H: 1}, Label: "a.btn", Text: "Next"}}}
	shots := attachments.PlanFrames(an.DurationMS, rec.Actions, an.ScenesMS)
	times := make([]int64, len(shots))
	for i, s := range shots {
		times[i] = s.TMS
	}
	frames := t.TempDir()
	run.Video, run.Out, run.Name = filepath.Join(out, "recording.webm"), frames, "railswitch-transcribe-test-frames"
	if err := run.Frames(ctx, times); err != nil {
		t.Fatal(err)
	}
	var kept []attachments.Frame
	var prev image.Image
	for i, s := range shots {
		b, err := os.ReadFile(filepath.Join(frames, strconv.Itoa(i+1)+".jpg"))
		if err != nil {
			t.Fatal(err)
		}
		pic, err := attachments.DecodeFrame(b)
		if err != nil {
			t.Fatal(err)
		}
		if attachments.KeepFrame(s, pic, prev) {
			prev = pic
			kept = append(kept, attachments.Frame{Name: strconv.Itoa(len(kept)+1) + ".jpg", TMS: s.TMS, Why: s.Why})
		}
	}
	t.Logf("%d frames planned, %d kept", len(shots), len(kept))
	t.Log("\n" + attachments.TimelineMarkdown(rec, attachments.BuildTimeline(rec, an, kept), "20261221-101500-a3f9", "/home/appuser/attachments"))
}
