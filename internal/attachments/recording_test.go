package attachments

import (
	"bytes"
	"encoding/json"
	"image"
	"image/color"
	"image/jpeg"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const recHost = "feat.shop.localhost"

func recordingJSON(t *testing.T, mod func(*Recording)) []byte {
	t.Helper()
	r := Recording{V: 1, Text: "Make it pop", URL: "http://feat.shop.localhost/products", DurationMS: 30000, VideoBytes: 4100,
		Viewport: Viewport{W: 1440, H: 900, DPR: 2},
		Actions: []Action{
			{TMS: 12000, Kind: "click", URL: "http://feat.shop.localhost/products", Box: &Box{X: 1, Y: 2, W: 3, H: 4}, Label: "button.btn", Text: "Buy",
				HTML: "<button class=\"btn\">Buy ``` </button>", Comments: []string{"BEGIN app/views/products/_buy.html.erb"}},
			{TMS: 15500, Kind: "navigate", URL: "http://feat.shop.localhost/cart?x=1"},
			{TMS: 21000, Kind: "scroll", URL: "http://feat.shop.localhost/cart?x=1", Y: 840},
			{TMS: 26000, Kind: "focus", URL: "http://feat.shop.localhost/cart?x=1", Field: "Coupon code"},
		}}
	if mod != nil {
		mod(&r)
	}
	data, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestParseRecording(t *testing.T) {
	if _, err := ParseRecording(recordingJSON(t, nil), recHost); err != nil {
		t.Fatal(err)
	}
	for name, mod := range map[string]func(*Recording){
		"another host":      func(r *Recording) { r.Actions[1].URL = "http://evil.localhost/" },
		"too long":          func(r *Recording) { r.DurationMS = MaxDuration + 1 },
		"out of order":      func(r *Recording) { r.Actions[2].TMS = 1 },
		"after the end":     func(r *Recording) { r.Actions[3].TMS = 40000 },
		"unknown kind":      func(r *Recording) { r.Actions[0].Kind = "keypress" },
		"click without box": func(r *Recording) { r.Actions[0].Box = nil },
		"focus no field":    func(r *Recording) { r.Actions[3].Field = "" },
		"control in label":  func(r *Recording) { r.Actions[0].Label = "a\x1b[2J" },
		"html too long":     func(r *Recording) { r.Actions[0].HTML = strings.Repeat("x", MaxActionHTML+1) },
		"version":           func(r *Recording) { r.V = 2 },
	} {
		if _, err := ParseRecording(recordingJSON(t, mod), recHost); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	// a key press or value has no field to arrive in
	data := bytes.Replace(recordingJSON(t, nil), []byte(`"field":"Coupon code"`), []byte(`"field":"Coupon code","value":"hunter2"`), 1)
	if _, err := ParseRecording(data, recHost); err == nil {
		t.Error("a field's value was accepted")
	}
}

func webm(n int) []byte {
	return append(append([]byte{}, webmMagic...), bytes.Repeat([]byte{1}, n)...)
}

func TestWriteRecording(t *testing.T) {
	ws := t.TempDir()
	stream := append(append(recordingJSON(t, nil), '\n'), webm(4096)...)
	rec, video, err := ReadRecordingStream(bytes.NewReader(stream), recHost)
	if err != nil {
		t.Fatal(err)
	}
	r, err := WriteRecording(ws, "feat", "20261221-101500-a3f9", rec, video, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if r.Kind != KindRecorded || r.Status != Processing || r.DurationMS != 30000 {
		t.Errorf("record %+v", r)
	}
	got, err := os.ReadFile(filepath.Join(Dir(ws, "feat"), r.ID, UploadFile))
	if err != nil || len(got) != 4100 {
		t.Fatalf("video: %d %v", len(got), err)
	}
	back, err := ReadRecording(ws, "feat", r.ID)
	if err != nil || len(back.Actions) != 4 {
		t.Fatalf("recording.json: %+v %v", back, err)
	}
	// cut off: shorter than its request says
	if _, err := WriteRecording(ws, "feat", "20261221-101503-0000", rec, bytes.NewReader(webm(2048)), time.Now()); err == nil || !strings.Contains(err.Error(), "cut off") {
		t.Errorf("a cut-off upload: %v", err)
	}
	// not a WebM
	if _, err := WriteRecording(ws, "feat", "20261221-101501-0000", rec, bytes.NewReader([]byte("<html>")), time.Now()); err == nil || !strings.Contains(err.Error(), "WebM") {
		t.Errorf("a non-WebM: %v", err)
	}
	if ents, _ := os.ReadDir(WorkDir(ws, "feat")); len(ents) != 0 {
		t.Errorf("a refused recording left files: %v", ents)
	}
	// what a killed upload left is swept once it is stale
	left, err := Scratch(ws, "feat", "tmp-20261221-090000-0000")
	if err != nil {
		t.Fatal(err)
	}
	if err := Sweep(ws, "feat", time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(left); err != nil {
		t.Error("a fresh scratch folder was swept")
	}
	if err := Sweep(ws, "feat", time.Now().Add(2*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(left); err == nil {
		t.Error("a stale scratch folder was kept")
	}
	// a request being processed is never evicted
	old := capBytes
	t.Cleanup(func() { capBytes = old })
	capBytes = 10 << 10
	if _, err := WriteRecording(ws, "feat", "20261221-101502-0000", rec, bytes.NewReader(webm(4096)), time.Now()); err == nil || !strings.Contains(err.Error(), "MB of the") {
		t.Error("room was made by evicting a request being processed")
	}
	// a record written before kinds reads as annotated
	if err := Update(ws, "feat", r.ID, func(r *Record) { r.Kind = "" }); err != nil {
		t.Fatal(err)
	}
	if g, _ := Get(ws, "feat", r.ID); g.Kind != KindAnnotated {
		t.Errorf("kind of an old record: %q", g.Kind)
	}
}

func TestPlanFrames(t *testing.T) {
	rec, err := ParseRecording(recordingJSON(t, nil), recHost)
	if err != nil {
		t.Fatal(err)
	}
	shots := PlanFrames(30000, rec.Actions, []int64{8000, 8100, 16000})
	var whys []string
	for i, s := range shots {
		if i > 0 && s.TMS-shots[i-1].TMS < 300 {
			t.Errorf("frames %d and %d are %d ms apart", i, i+1, s.TMS-shots[i-1].TMS)
		}
		whys = append(whys, s.Why)
	}
	got := strings.Join(whys, "|")
	for _, want := range []string{"the start", "before the click", "after the click", "after the page changed", "the picture changed", "nothing happened for a while"} {
		if !strings.Contains(got, want) {
			t.Errorf("no %q frame: %s", want, got)
		}
	}
	// the cap keeps the clicks' frames, after ones first, to the end
	var many []Action
	for i := range 60 {
		many = append(many, Action{TMS: int64(i) * 4000, Kind: "click"})
	}
	shots = PlanFrames(MaxDuration, many, []int64{1000, 2000})
	if len(shots) != MaxFrames {
		t.Fatalf("%d frames", len(shots))
	}
	afters := 0
	for _, s := range shots {
		if s.prio > prioBefore {
			t.Errorf("a %q frame kept over a click's", s.Why)
		}
		if s.prio == prioClick {
			afters++
		}
	}
	if afters != MaxFrames {
		t.Errorf("%d after-click frames of 40", afters)
	}
	if last := shots[len(shots)-1].TMS; last < 220000 {
		t.Errorf("the last frame is at %d ms: the end of the recording has none", last)
	}
}

func TestKeepFrame(t *testing.T) {
	solid := func(c color.Color) image.Image {
		img := image.NewRGBA(image.Rect(0, 0, 64, 36))
		for y := range 36 {
			for x := range 64 {
				img.Set(x, y, c)
			}
		}
		return img
	}
	red, red2, blue := solid(color.RGBA{200, 0, 0, 255}), solid(color.RGBA{201, 1, 0, 255}), solid(color.RGBA{0, 0, 200, 255})
	scene := Shot{prio: prioScene}
	if KeepFrame(scene, red2, red) {
		t.Error("a near-identical frame was kept")
	}
	if !KeepFrame(scene, blue, red) || !KeepFrame(Shot{prio: prioClick}, red2, red) || !KeepFrame(scene, red, nil) {
		t.Error("a frame that counts was dropped")
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, blue, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := DecodeFrame(buf.Bytes()); err != nil {
		t.Error(err)
	}
	if _, err := DecodeFrame([]byte("GIF89a")); err == nil {
		t.Error("a non-JPEG frame was accepted")
	}
}

func TestTimeline(t *testing.T) {
	rec, err := ParseRecording(recordingJSON(t, nil), recHost)
	if err != nil {
		t.Fatal(err)
	}
	an, err := ParseAnalysis([]byte(`{"duration_ms":30000,"segments":[
		{"start_ms":11000,"end_ms":14000,"text":"this button should be bigger\u001b[2J"},
		{"start_ms":25500,"end_ms":27000,"text":"  "}],"scenes_ms":[16000,99999]}`))
	if err != nil {
		t.Fatal(err)
	}
	if len(an.Segments) != 1 || strings.ContainsRune(an.Segments[0].Text, 0x1b) || len(an.ScenesMS) != 1 {
		t.Fatalf("analysis %+v", an)
	}
	frames := []Frame{{"1.jpg", 500, "the start"}, {"2.jpg", 11850, "before the click"}, {"3.jpg", 12500, "after the click"}, {"4.jpg", 16500, "after the page changed"}}
	tl := BuildTimeline(rec, an, frames)
	if !tl.Narrated || len(tl.Entries) != 4 {
		t.Fatalf("entries %+v", tl.Entries)
	}
	e := tl.Entries[0]
	if e.Said == "" || len(e.Steps) != 1 || e.Path != "/products" || len(e.Frames) != 3 {
		t.Errorf("first entry %+v", e)
	}
	md := TimelineMarkdown(rec, tl, "20261221-101500-a3f9", "~/attachments")
	for _, want := range []string{
		"# Recorded request 20261221-101500-a3f9",
		"open only the frames you need",
		"Make it pop",
		"### 00:11–00:14 · /products",
		"> this button should be bigger",
		`- 00:12 clicked "Buy" (button.btn, app/views/products/_buy.html.erb)`,
		"2.jpg (before the click, 00:11)",
		"- 00:15 went to /cart?x=1",
		"scrolled to 840 px down",
		`moved to the field "Coupon code"`,
		"````html\n<button class=\"btn\">Buy ``` </button>\n````",
		"~/attachments/20261221-101500-a3f9/recording.webm",
	} {
		if !strings.Contains(md, want) {
			t.Errorf("request.md lacks %q:\n%s", want, md)
		}
	}
	// no speech and no actions: one entry, said to be unnarrated
	quiet := BuildTimeline(&Recording{URL: rec.URL}, &Analysis{DurationMS: 5000}, []Frame{{"1.jpg", 500, "the start"}})
	if quiet.Narrated || len(quiet.Entries) != 1 || len(quiet.Entries[0].Frames) != 1 {
		t.Errorf("quiet timeline %+v", quiet)
	}
	if md := TimelineMarkdown(&Recording{URL: rec.URL}, quiet, "20261221-101500-a3f9", "~/attachments"); !strings.Contains(md, "No narration") {
		t.Error("an unnarrated timeline doesn't say so")
	}
	if got := RecordedMessage("", "20261221-101500-a3f9", 83000, "~/attachments"); got != "[Recorded request 20261221-101500-a3f9: 1:23, timeline in ~/attachments/20261221-101500-a3f9/request.md]" {
		t.Errorf("message %q", got)
	}
}

// wt rm while a recording is processed: finishing or failing it makes
// nothing again in the removed worktree's place.
func TestRemovedWhileProcessing(t *testing.T) {
	ws := t.TempDir()
	rec, err := ParseRecording(recordingJSON(t, nil), recHost)
	if err != nil {
		t.Fatal(err)
	}
	r, err := WriteRecording(ws, "feat", "20261221-101500-a3f9", rec, bytes.NewReader(webm(4096)), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	staged, err := Scratch(ws, "feat", "work-"+r.ID)
	if err != nil {
		t.Fatal(err)
	}
	// what wt rm removes
	for _, p := range []string{Dir(ws, "feat"), Dir(ws, "feat") + ".lock", WorkDir(ws, "feat")} {
		if err := os.RemoveAll(p); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := Finish(ws, "feat", r.ID, staged, 1000); err == nil {
		t.Error("finished a request whose worktree is gone")
	}
	if err := Update(ws, "feat", r.ID, func(r *Record) { r.Status = Failed }); err != nil {
		t.Error(err)
	}
	if ents, _ := os.ReadDir(filepath.Dir(Dir(ws, "feat"))); len(ents) != 0 {
		t.Errorf("made again after wt rm: %v", ents)
	}
}
