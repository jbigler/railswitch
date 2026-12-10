package web

import (
	"io/fs"
	"regexp"
	"strings"
	"testing"
)

// adName is a class or id that ad blockers' generic filter lists hide on
// every site (D247): ad, ads, advert…, banner, sponsor…, promo…, alone or
// as the first or last word of a hyphenated name (ad-row, top-ad). Such
// an element vanishes without a word, as the agent config dialog's
// buttons did.
var adName = regexp.MustCompile(`^(?:ad|ads|adv|advert\w*|banner|sponsor\w*|promo\w*)(?:[-_].*)?$|[-_](?:ad|ads|advert\w*|sponsor\w*|promo\w*)$`)

var (
	htmlNames = regexp.MustCompile(`\b(?:class|id)="([^"{]*)"`)
	cssNames  = regexp.MustCompile(`[.#]([A-Za-z_][\w-]*)`)
	jsNames   = regexp.MustCompile(`classList\.(?:add|remove|toggle|contains)\(\s*["']([\w-]+)["']|getElementById\(\s*["']([\w-]+)["']|\$\(\s*'([\w-]+)'\s*\)`)
)

// TestNoAdBlockedNames: no template, stylesheet or script of the
// dashboard's own names a class or id that an ad blocker hides.
func TestNoAdBlockedNames(t *testing.T) {
	check := func(file, name string) {
		if adName.MatchString(name) {
			t.Errorf("%s: %q is a name ad blockers hide (D247); pick another", file, name)
		}
	}
	tpls, err := fs.Glob(templateFiles, "templates/*.tmpl")
	if err != nil || len(tpls) == 0 {
		t.Fatalf("templates: %v", err)
	}
	for _, p := range tpls {
		data, _ := fs.ReadFile(templateFiles, p)
		for _, m := range htmlNames.FindAllStringSubmatch(string(data), -1) {
			for _, n := range strings.Fields(m[1]) {
				check(p, n)
			}
		}
	}
	err = fs.WalkDir(staticFiles, "static", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		// Vendored code (xterm.js, Excalidraw) and the office kit's sets
		// are not the dashboard's own names.
		if strings.HasPrefix(p, "static/term/") || strings.HasPrefix(p, "static/whiteboard/") || strings.HasPrefix(p, "static/office/sets/") {
			return nil
		}
		data, _ := fs.ReadFile(staticFiles, p)
		s := string(data)
		switch {
		case strings.HasSuffix(p, ".css"):
			s = regexp.MustCompile(`(?s)/\*.*?\*/|url\([^)]*\)|#[0-9a-fA-F]{3,8}\b`).ReplaceAllString(s, "")
			for _, m := range cssNames.FindAllStringSubmatch(s, -1) {
				check(p, m[1])
			}
		case strings.HasSuffix(p, ".js"):
			for _, m := range jsNames.FindAllStringSubmatch(s, -1) {
				check(p, m[1]+m[2]+m[3])
			}
			for _, m := range htmlNames.FindAllStringSubmatch(s, -1) {
				for _, n := range strings.Fields(m[1]) {
					check(p, n)
				}
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestAdNamePattern(t *testing.T) {
	for _, n := range []string{"ad-row", "ad", "ads", "banner", "top-ad", "sponsored", "promo-box", "advert"} {
		if !adName.MatchString(n) {
			t.Errorf("%q not caught", n)
		}
	}
	for _, n := range []string{"agentdef-row", "msgbar", "add-row", "address", "hud-banner", "rv-banner", "head", "load", "badge", "shadow"} {
		if adName.MatchString(n) {
			t.Errorf("%q caught", n)
		}
	}
}
