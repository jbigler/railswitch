package attachments

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func dataURL(t *testing.T, format string) string {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 4, 3))
	var b bytes.Buffer
	var err error
	if format == "png" {
		err = png.Encode(&b, img)
	} else {
		err = jpeg.Encode(&b, img, nil)
	}
	if err != nil {
		t.Fatal(err)
	}
	return "data:image/" + format + ";base64," + base64.StdEncoding.EncodeToString(b.Bytes())
}

func request(t *testing.T) Request {
	return Request{V: 1, Text: "Make these match", Annotations: []Annotation{{
		Kind: "element", Note: "too much padding", URL: "http://feat.shop.localhost/products/3",
		Viewport: Viewport{1440, 900, 2}, Box: Box{120, 340, 480, 96},
		HTML: "<div class=\"card\">```oops````</div>", Comments: []string{"BEGIN app/views/products/_card.html.erb"},
		Styles: map[string]string{"padding": "32px"}, Screenshot: dataURL(t, "png"), Context: dataURL(t, "jpeg"),
	}}}
}

func encode(t *testing.T, r Request) []byte {
	data, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestParse(t *testing.T) {
	if _, err := Parse(encode(t, request(t)), "FEAT.shop.localhost"); err != nil {
		t.Fatalf("a good request: %v", err)
	}
	cases := map[string]func(*Request){
		"other host":     func(r *Request) { r.Annotations[0].URL = "http://evil.localhost/" },
		"file url":       func(r *Request) { r.Annotations[0].URL = "file:///etc/passwd" },
		"control":        func(r *Request) { r.Text = "hi\x1b[2J" },
		"no text":        func(r *Request) { r.Text = " \n" },
		"none":           func(r *Request) { r.Annotations = nil },
		"kind":           func(r *Request) { r.Annotations[0].Kind = "page" },
		"style key":      func(r *Request) { r.Annotations[0].Styles = map[string]string{"behavior": "x"} },
		"jpeg as png":    func(r *Request) { r.Annotations[0].Screenshot = strings.Replace(dataURL(t, "jpeg"), "jpeg", "png", 1) },
		"not base64":     func(r *Request) { r.Annotations[0].Screenshot = "data:image/png;base64,@@@" },
		"version":        func(r *Request) { r.V = 2 },
		"negative size":  func(r *Request) { r.Annotations[0].Box.W = -1 },
		"control in url": func(r *Request) { r.Annotations[0].URL = "http://feat.shop.localhost/\n" },
	}
	for name, mod := range cases {
		r := request(t)
		mod(&r)
		if _, err := Parse(encode(t, r), "feat.shop.localhost"); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if _, err := Parse([]byte(`{"v":1,"text":"x","annotations":[],"extra":1}`), "h"); err == nil {
		t.Error("an unknown field was accepted")
	}
}

func TestMarkdownFences(t *testing.T) {
	c, err := Parse(encode(t, request(t)), "feat.shop.localhost")
	if err != nil {
		t.Fatal(err)
	}
	md := Markdown(c, "20261220-153012-a3f9", "/home/appuser/attachments")
	if !strings.Contains(md, "`````html\n") {
		t.Errorf("the HTML's fence is not longer than its four backticks:\n%s", md)
	}
	for _, want := range []string{"## Request\n\nMake these match", "## Annotation 1 (element)", "/home/appuser/attachments/20261220-153012-a3f9/1.png", "1-context.jpg", "padding: 32px", "BEGIN app/views/products/_card.html.erb"} {
		if !strings.Contains(md, want) {
			t.Errorf("request.md lacks %q", want)
		}
	}
	if m := Message("Fix it\n", "20261220-153012-a3f9", 1, "~/attachments"); m != "Fix it\n\n[Annotated request 20261220-153012-a3f9: 1 annotation, details in ~/attachments/20261220-153012-a3f9/request.md]" {
		t.Errorf("Message = %q", m)
	}
}

func TestWriteListRemove(t *testing.T) {
	ws := t.TempDir()
	c, err := Parse(encode(t, request(t)), "feat.shop.localhost")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 20, 15, 30, 12, 0, time.UTC)
	ids := []string{"20261220-153012-0001", "20261220-153013-0002"}
	for i, id := range ids {
		if _, err := Write(ws, "feat", id, c, "~/attachments", now.Add(time.Duration(i)*time.Second)); err != nil {
			t.Fatal(err)
		}
	}
	for _, f := range []string{"request.md", "request.json", "1.png", "1-context.jpg"} {
		fi, err := os.Stat(filepath.Join(Dir(ws, "feat"), ids[0], f))
		if err != nil || fi.Mode().Perm() != 0o600 {
			t.Errorf("%s: %v %v", f, fi, err)
		}
	}
	if fi, err := os.Stat(Dir(ws, "feat")); err != nil || fi.Mode().Perm() != 0o700 {
		t.Errorf("folder: %v %v", fi, err)
	}
	recs, err := List(ws, "feat")
	if err != nil || len(recs) != 2 || recs[0].ID != ids[1] || recs[0].Status != Queued || recs[0].Annotations != 1 {
		t.Fatalf("List = %+v, %v", recs, err)
	}
	if err := Update(ws, "feat", ids[0], func(r *Record) { r.Status = Sent }); err != nil {
		t.Fatal(err)
	}
	if err := Update(ws, "feat", "20261220-000000-ffff", func(r *Record) { t.Error("ran for a missing request") }); err != nil {
		t.Errorf("Update of a missing request: %v", err)
	}
	if err := Remove(ws, "feat", ids[1], false); err != nil {
		t.Fatal(err)
	}
	if err := Remove(ws, "feat", ids[1], false); err == nil {
		t.Error("removing a missing request is no error")
	}
	if err := Remove(ws, "feat", "../x", true); err == nil {
		t.Error("a path was accepted as an id")
	}
	recs, _ = List(ws, "feat")
	if len(recs) != 1 || recs[0].Status != Sent {
		t.Errorf("after Remove: %+v", recs)
	}
}

func TestCap(t *testing.T) {
	ws := t.TempDir()
	c, err := Parse(encode(t, request(t)), "feat.shop.localhost")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	first, err := Write(ws, "feat", "20261220-153012-0001", c, "~", now)
	if err != nil {
		t.Fatal(err)
	}
	old := capBytes
	defer func() { capBytes = old }()
	capBytes = first.Bytes * 2
	// Queued requests stay: a third can't fit next to two queued ones.
	if _, err := Write(ws, "feat", "20261220-153013-0002", c, "~", now); err != nil {
		t.Fatal(err)
	}
	if _, err := Write(ws, "feat", "20261220-153014-0003", c, "~", now); err == nil {
		t.Fatal("a request past the cap was written though every other is queued")
	}
	// A sent one goes, oldest first.
	if err := Update(ws, "feat", "20261220-153012-0001", func(r *Record) { r.Status = Sent }); err != nil {
		t.Fatal(err)
	}
	if _, err := Write(ws, "feat", "20261220-153014-0003", c, "~", now); err != nil {
		t.Fatal(err)
	}
	recs, _ := List(ws, "feat")
	if len(recs) != 2 || recs[1].ID != "20261220-153013-0002" {
		t.Errorf("after eviction: %+v", recs)
	}
}

// D282: a request goes to another worktree with its files; the first keeps
// it until it is moved, and giving it again changes nothing.
func TestHand(t *testing.T) {
	ws, now := t.TempDir(), time.Now()
	c, err := Parse(encode(t, request(t)), "feat.shop.localhost")
	if err != nil {
		t.Fatal(err)
	}
	const id = "20261220-150000-0001"
	if _, err := Write(ws, "from", id, c, "~/attachments", now); err != nil {
		t.Fatal(err)
	}
	if err := Update(ws, "from", id, func(r *Record) { r.Status = Sent }); err != nil {
		t.Fatal(err)
	}
	has := func(slug string) bool {
		_, err := os.Stat(filepath.Join(Dir(ws, slug), id, "1.png"))
		return err == nil
	}
	if r, err := Hand(ws, "from", "a", id, false); err != nil || r.ID != id || r.Status != Sent || !has("a") || !has("from") {
		t.Fatalf("copy: %+v %v", r, err)
	}
	// one worktree's status is not the other's
	if err := Update(ws, "a", id, func(r *Record) { r.Status = Queued }); err != nil {
		t.Fatal(err)
	}
	if r, _ := Get(ws, "from", id); r.Status != Sent {
		t.Errorf("the first's record changed: %+v", r)
	}
	if _, err := Hand(ws, "from", "b", id, true); err != nil || !has("b") || has("from") {
		t.Fatalf("move: %v", err)
	}
	if r, err := Hand(ws, "from", "b", id, true); err != nil || r.ID != id {
		t.Errorf("again: %+v %v", r, err)
	}
	if _, err := Hand(ws, "from", "c", id, true); err == nil || !strings.Contains(err.Error(), "is gone") {
		t.Errorf("gone: %v", err)
	}
}
