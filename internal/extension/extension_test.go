package extension

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/jbigler/railswitch/internal/attachments"
)

// The manifest parses, names the files it loads, and asks for no host but
// the dashboard's.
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
		Version    int      `json:"manifest_version"`
		Hosts      []string `json:"host_permissions"`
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
	for _, f := range append([]string{m.Background.Worker, m.Options.Page, "content.js", "options.js", "options.css"}, m.Background.Scripts...) {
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
