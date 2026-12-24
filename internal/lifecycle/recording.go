package lifecycle

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/jbigler/railswitch/internal/attachments"
	"github.com/jbigler/railswitch/internal/render"
	"github.com/jbigler/railswitch/internal/requests"
	"github.com/jbigler/railswitch/internal/safefile"
	"github.com/jbigler/railswitch/internal/transcribe"
)

// AgentRecording reads a recorded request from stdin (one JSON line, then
// the WebM, D265) of worktree page's app, checks it and writes it to
// worktree slug's attachments (as AgentRequest) with status Processing. It queues nothing: ProcessRequest does, once
// the timeline is written.
func (l *L) AgentRecording(ctx context.Context, page, slug string, stdin io.Reader) (attachments.Record, error) {
	_, in, err := l.load(ctx, page)
	if err != nil {
		return attachments.Record{}, err
	}
	rec, video, err := attachments.ReadRecordingStream(stdin, in.Values["worktree.host"])
	if err != nil {
		return attachments.Record{}, err
	}
	if err := l.checkAttachmentsMount(ctx, slug); err != nil {
		return attachments.Record{}, err
	}
	now := time.Now()
	return attachments.WriteRecording(l.WS.Root, slug, attachments.NewID(now), rec, video, now)
}

// ErrProcessed is ProcessRequest's answer for a request already queued or
// sent: someone else finished it.
var ErrProcessed = errors.New("already processed")

// ProcessRequest turns recorded request id into its timeline (D266,
// D268): it waits its turn on the machine, builds the transcription image
// the first time, runs the transcriber and the frames in locked-down
// containers, checks what they wrote, writes request.md and
// timeline.json, and sends the request (SendRequest). A failure
// marks it Failed with the reason; it can be processed again.
func (l *L) ProcessRequest(ctx context.Context, slug, id string) (attachments.Record, error) {
	ws := l.WS.Root
	r, err := attachments.Get(ws, slug, id)
	if err != nil {
		return attachments.Record{}, err
	}
	if r.Kind != attachments.KindRecorded {
		return r, fmt.Errorf("agent request: %s is not a recorded request", id)
	}
	// claimed under the requests' lock: a run that finished it just now
	// (queued) is never undone
	claimed := false
	if err := attachments.Update(ws, slug, id, func(r *attachments.Record) {
		if r.Status == attachments.Processing || r.Status == attachments.Failed {
			r.Status, r.Error, claimed = attachments.Processing, "", true
		}
	}); err != nil {
		return r, err
	}
	if !claimed {
		return r, ErrProcessed
	}
	// Stopped (a job cancelled, a signal): failed at once, before the
	// containers are cleaned up, so it never stays processing with nothing
	// on it, and Process again can run it.
	defer context.AfterFunc(ctx, func() {
		_ = attachments.Update(ws, slug, id, func(r *attachments.Record) {
			if r.Status == attachments.Processing {
				r.Status, r.Error = attachments.Failed, errStopped.Error()
			}
		})
	})()
	unlock, err := transcribe.Lock(ctx, l.WS.Dirs.Data, func() { fmt.Fprintln(l.Err, "waiting to process: another recording is being processed") })
	if err != nil {
		return r, l.failRecording(slug, id, err)
	}
	defer unlock()
	// a run started twice: the other finished it while this one waited,
	// which is what this one was for
	if r, err = attachments.Get(ws, slug, id); err != nil || r.Status != attachments.Processing {
		if err == nil && r.Status == attachments.Failed {
			err = fmt.Errorf("agent request %s failed: %s", id, r.Error)
		}
		return r, err
	}
	// before the work: a processed one that can't join the list would be lost
	if list, err := requests.Read(ws, slug); err != nil {
		return r, l.failRecording(slug, id, err)
	} else if len(list.Waiting()) >= requests.MaxWaiting {
		return r, l.failRecording(slug, id, fmt.Errorf("%d requests wait already", requests.MaxWaiting))
	}
	if err := transcribe.Ensure(ctx, l.R, l.Err); err != nil {
		return r, l.failRecording(slug, id, fmt.Errorf("preparing transcription: %w", err))
	}
	pctx, cancel := context.WithTimeout(ctx, transcribe.Timeout)
	defer cancel()
	done, err := l.processRecording(pctx, slug, id)
	if err != nil {
		switch {
		case ctx.Err() != nil:
			err = errStopped
		case errors.Is(pctx.Err(), context.DeadlineExceeded):
			err = fmt.Errorf("processing took more than %s", transcribe.Timeout)
		}
		return r, l.failRecording(slug, id, err)
	}
	return done, nil
}

// errStopped is why a recording whose processing was stopped failed.
var errStopped = errors.New("processing was stopped: process it again")

func (l *L) failRecording(slug, id string, err error) error {
	msg := safefile.Printable(strings.TrimSpace(err.Error()))
	if len(msg) > 500 {
		msg = msg[:500] + "…"
	}
	if uerr := attachments.Update(l.WS.Root, slug, id, func(r *attachments.Record) { r.Status, r.Error = attachments.Failed, msg }); uerr != nil {
		return errors.Join(err, uerr)
	}
	return fmt.Errorf("agent request %s failed: %w", id, err)
}

func (l *L) processRecording(ctx context.Context, slug, id string) (attachments.Record, error) {
	ws := l.WS.Root
	rec, err := attachments.ReadRecording(ws, slug, id)
	if err != nil {
		return attachments.Record{}, err
	}
	dir := filepath.Join(attachments.Dir(ws, slug), id)
	video := filepath.Join(dir, attachments.UploadFile)
	if _, err := os.Stat(video); err != nil {
		video = filepath.Join(dir, attachments.VideoFile) // processed before: its remuxed copy
	}
	// The work folder sits beside the attachments, out of the agents' view.
	if err := attachments.Sweep(ws, slug, time.Now()); err != nil {
		return attachments.Record{}, err
	}
	work, err := attachments.Scratch(ws, slug, "work-"+id)
	if err != nil {
		return attachments.Record{}, err
	}
	analysisDir, framesDir, staged := filepath.Join(work, "analysis"), filepath.Join(work, "frames"), filepath.Join(work, "staged")
	for _, d := range []string{analysisDir, framesDir, staged} {
		if err := os.Mkdir(d, 0o700); err != nil {
			return attachments.Record{}, err
		}
	}
	defer os.RemoveAll(work)

	fmt.Fprintf(l.Err, "transcribing %s\n", id)
	run := transcribe.Run{R: l.R, Video: video, Out: analysisDir, Name: "railswitch-transcribe-" + id}
	if err := run.Analyze(ctx); err != nil {
		return attachments.Record{}, err
	}
	data, err := safefile.Read(filepath.Join(analysisDir, "analysis.json"), attachments.MaxAnalysis)
	if err != nil {
		return attachments.Record{}, fmt.Errorf("the transcriber wrote no analysis: %w", err)
	}
	an, err := attachments.ParseAnalysis(data)
	if err != nil {
		return attachments.Record{}, err
	}
	if len(an.Segments) == 0 && strings.TrimSpace(rec.Text) == "" {
		return attachments.Record{}, errors.New("nothing was said and there is no note")
	}
	if err := checkVideo(filepath.Join(analysisDir, attachments.VideoFile)); err != nil {
		return attachments.Record{}, err
	}

	shots := attachments.PlanFrames(an.DurationMS, rec.Actions, an.ScenesMS)
	times := make([]int64, len(shots))
	for i, s := range shots {
		times[i] = s.TMS
	}
	fmt.Fprintf(l.Err, "taking %d frames\n", len(shots))
	// frames from the remuxed copy: checked, and it seeks
	run.Video, run.Out, run.Name = filepath.Join(analysisDir, attachments.VideoFile), framesDir, run.Name+"-frames"
	if err := run.Frames(ctx, times); err != nil {
		return attachments.Record{}, err
	}
	var frames []attachments.Frame
	var prev image.Image
	for i, s := range shots {
		data, err := safefile.Read(filepath.Join(framesDir, strconv.Itoa(i+1)+".jpg"), attachments.MaxFrameBytes)
		if errors.Is(err, fs.ErrNotExist) {
			// a moment the video has no picture for: one frame fewer
			fmt.Fprintf(l.Err, "frame %d (%s): no picture there\n", i+1, attachments.Clock(s.TMS))
			continue
		}
		if err != nil {
			return attachments.Record{}, fmt.Errorf("frame %d: %w", i+1, err)
		}
		pic, err := attachments.DecodeFrame(data)
		if err != nil {
			return attachments.Record{}, fmt.Errorf("frame %d: %w", i+1, err)
		}
		if !attachments.KeepFrame(s, pic, prev) {
			continue
		}
		prev = pic
		name := strconv.Itoa(len(frames)+1) + ".jpg"
		if err := os.WriteFile(filepath.Join(staged, name), data, 0o600); err != nil {
			return attachments.Record{}, err
		}
		frames = append(frames, attachments.Frame{Name: name, TMS: s.TMS, Why: s.Why})
	}
	if err := os.Chmod(filepath.Join(analysisDir, attachments.VideoFile), 0o600); err != nil {
		return attachments.Record{}, err
	}
	if err := os.Rename(filepath.Join(analysisDir, attachments.VideoFile), filepath.Join(staged, attachments.VideoFile)); err != nil {
		return attachments.Record{}, err
	}
	tl := attachments.BuildTimeline(rec, an, frames)
	tlData, err := json.Marshal(tl)
	if err != nil {
		return attachments.Record{}, err
	}
	if err := os.WriteFile(filepath.Join(staged, attachments.TimelineFile), tlData, 0o600); err != nil {
		return attachments.Record{}, err
	}
	md := attachments.TimelineMarkdown(rec, tl, id, render.AttachmentsMount)
	if err := os.WriteFile(filepath.Join(staged, "request.md"), []byte(md), 0o600); err != nil {
		return attachments.Record{}, err
	}
	done, err := attachments.Finish(ws, slug, id, staged, an.DurationMS)
	if err != nil {
		return attachments.Record{}, err
	}
	if _, err := l.sendRecord(ctx, slug, done); err != nil {
		return done, err
	}
	fmt.Fprintf(l.Err, "processed %s: %d frames, %s\n", id, len(frames), attachments.Clock(an.DurationMS))
	return done, nil
}

// checkVideo checks the remuxed video the transcriber wrote: a WebM no
// larger than an upload may be.
func checkVideo(p string) error {
	fi, err := os.Lstat(p)
	if err != nil || !fi.Mode().IsRegular() {
		return errors.New("the transcriber wrote no video")
	}
	if fi.Size() > attachments.MaxVideo+(1<<20) {
		return errors.New("the transcriber's video is too large")
	}
	f, err := os.Open(p)
	if err != nil {
		return err
	}
	defer f.Close()
	head := make([]byte, 4)
	if _, err := io.ReadFull(f, head); err != nil || string(head) != "\x1a\x45\xdf\xa3" {
		return errors.New("the transcriber's video is not a WebM")
	}
	return nil
}
