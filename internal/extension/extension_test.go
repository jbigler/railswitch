package extension

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jbigler/railswitch/internal/attachments"
)

// The manifest parses, names the files it loads, and asks for no host but
// the dashboard's, beside recording's optional <all_urls> (D271).
func TestManifest(t *testing.T) {
	dir := t.TempDir()
	if err := Write(dir); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(dir, "manifest.json"))
	if err != nil {
		t.Fatal(err)
	}
	var m struct {
		Version  int      `json:"manifest_version"`
		Hosts    []string `json:"host_permissions"`
		Optional []string `json:"optional_host_permissions"`
		Action   struct {
			Popup string `json:"default_popup"`
		} `json:"action"`
		Perms      []string `json:"permissions"`
		Background struct {
			Scripts []string `json:"scripts"`
			Worker  string   `json:"service_worker"`
		} `json:"background"`
		Settings struct {
			Gecko struct {
				ID string `json:"id"`
			} `json:"gecko"`
		} `json:"browser_specific_settings"`
		Options struct {
			Page string `json:"page"`
		} `json:"options_ui"`
	}
	if err := json.Unmarshal(data, &m); err != nil {
		t.Fatal(err)
	}
	if id := m.Settings.Gecko.ID; id != "railswitch@jbigler.github.io" {
		t.Errorf("gecko id %q: it never changes once signed (D261)", id)
	}
	if m.Version != 3 {
		t.Errorf("manifest_version %d", m.Version)
	}
	for _, h := range m.Hosts {
		switch h {
		case "http://railswitch.localhost/*", "http://localhost/*", "http://127.0.0.1/*": // Firefox takes no port in a pattern; none means any
		default:
			t.Errorf("host permission %q: the extension may reach only the dashboard", h)
		}
	}
	// D271: recording asks for every site, and only when it starts
	if len(m.Optional) != 1 || m.Optional[0] != "<all_urls>" {
		t.Errorf("optional host permissions %q: only <all_urls>, which recording asks for", m.Optional)
	}
	for _, f := range append([]string{m.Background.Worker, m.Options.Page, m.Action.Popup, "content.js", "options.js", "options.css",
		"popup.js", "popup.css", "recorder.html", "recorder.js", "recorder.css", "log.js", "dash.js"}, m.Background.Scripts...) {
		if _, err := os.Stat(filepath.Join(dir, f)); err != nil {
			t.Errorf("%s: %v", f, err)
		}
	}
}

// The request the extension builds from testdata/input.json (its node
// test checks testdata/request.json is it) is one agent request takes.
func TestRequestParses(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("testdata", "request.json"))
	if err != nil {
		t.Fatal(err)
	}
	c, err := attachments.Parse(data, "feat.shop.localhost")
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Annotations) != 2 || c.Text != "Make 1 match 2\nplease" {
		t.Errorf("parsed %+v", c.Request)
	}
}

// The recording the recorder builds from testdata/recording-input.json
// (its node test checks testdata/recording.json is it) is one agent
// request --recording takes.
func TestRecordingParses(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("testdata", "recording.json"))
	if err != nil {
		t.Fatal(err)
	}
	r, err := attachments.ParseRecording(bytes.TrimSpace(data), "feat.shop.localhost")
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Actions) != 5 || r.Text != "Make the\nheader blue" || r.VideoBytes != 4096 {
		t.Errorf("parsed %+v", r)
	}
}

var update = flag.Bool("update", false, "rewrite testdata/version.txt")

// D262: Mozilla signs a version once, so a change to the extension's
// files needs a new manifest version. testdata/version.txt pairs the
// version with the files' hash (the version itself left out); -update
// rewrites it after a bump.
func TestVersionBumped(t *testing.T) {
	h := sha256.New()
	var version string
	err := fs.WalkDir(Files(), ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := fs.ReadFile(Files(), p)
		if err != nil {
			return err
		}
		if p == "manifest.json" {
			var m struct {
				Version string `json:"version"`
			}
			if err := json.Unmarshal(data, &m); err != nil {
				return err
			}
			version = m.Version
			data = bytes.Replace(data, []byte(`"version": "`+version+`"`), nil, 1)
		}
		fmt.Fprintf(h, "%s %d\n", p, len(data))
		h.Write(data)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	got := fmt.Sprintf("%s %x\n", version, h.Sum(nil))
	file := filepath.Join("testdata", "version.txt")
	if *update {
		if err := os.WriteFile(file, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	wv, wh, _ := strings.Cut(strings.TrimSpace(string(want)), " ")
	gv, gh, _ := strings.Cut(strings.TrimSpace(got), " ")
	switch {
	case gh != wh && gv == wv:
		t.Errorf("the extension's files changed but its version is still %s: raise \"version\" in files/manifest.json (a version is signed once), then go test ./internal/extension -update", gv)
	case got != string(want):
		t.Errorf("testdata/version.txt is %q, the extension is %q: go test ./internal/extension -update", strings.TrimSpace(string(want)), strings.TrimSpace(got))
	}
}
