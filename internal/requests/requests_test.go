package requests

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func texts(rs []Request) string {
	var b strings.Builder
	for _, r := range rs {
		b.WriteString(r.Text)
	}
	return b.String()
}

func TestList(t *testing.T) {
	ws := t.TempDir()
	l, err := Read(ws, "feat")
	if err != nil || len(l.Requests) != 0 || l.Requests == nil {
		t.Fatalf("no list: %+v, %v", l, err)
	}
	add := func(id string) error {
		return Update(ws, "feat", func(l *List) error { return l.Add(Request{ID: id, Text: id}) })
	}
	for _, id := range []string{"a", "b", "c", "d"} {
		if err := add(id); err != nil {
			t.Fatal(err)
		}
	}
	if err := add("a"); err == nil {
		t.Error("the same id joined twice")
	}
	if err := Update(ws, "feat", func(l *List) error { l.Find("a").Status = InProgress; return nil }); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		id   string
		pos  int
		want string
	}{{"d", 1, "dbc"}, {"d", 2, "bdc"}, {"b", 3, "dcb"}, {"d", 99, "cbd"}, {"d", 3, "cbd"}} {
		if err := Update(ws, "feat", func(l *List) error { return l.Move(c.id, c.pos) }); err != nil {
			t.Fatal(err)
		}
		if l, _ = Read(ws, "feat"); texts(l.Waiting()) != c.want {
			t.Errorf("move %s to %d: %s, want %s", c.id, c.pos, texts(l.Waiting()), c.want)
		}
	}
	if l.Open() == nil || l.Open().ID != "a" {
		t.Errorf("open: %+v", l.Open())
	}
	if err := l.Move("a", 1); err == nil {
		t.Error("the open request moved")
	}
	for p, want := range map[string]os.FileMode{Dir(ws, "feat"): 0o700 | os.ModeDir, file(ws, "feat"): 0o600} {
		if fi, err := os.Stat(p); err != nil || fi.Mode() != want {
			t.Errorf("%s: %v %v; want %v", p, fi, err, want)
		}
	}
	if err := l.Add(Request{ID: "long", Text: strings.Repeat("x", MaxText+1)}); err == nil {
		t.Error("a text over MaxText joined")
	}
	for i := range MaxWaiting - 3 {
		if err := l.Add(Request{ID: fmt.Sprint(i)}); err != nil {
			t.Fatal(err)
		}
	}
	if err := l.Add(Request{ID: "over"}); err == nil || !strings.Contains(err.Error(), "wait already") {
		t.Errorf("past MaxWaiting: %v", err)
	}
	// a newer railswitch's list is refused, not rewritten
	if err := os.MkdirAll(Dir(ws, "new"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file(ws, "new"), []byte(`{"schema":2,"requests":[]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := Update(ws, "new", func(*List) error { return nil }); err == nil || !strings.Contains(err.Error(), "newer railswitch") {
		t.Errorf("schema 2: %v", err)
	}
}

// D308: the last MaxFinished finished requests stay; nothing else goes.
func TestFinishedKept(t *testing.T) {
	ws := t.TempDir()
	if err := Update(ws, "feat", func(l *List) error {
		l.Requests = []Request{{ID: "w", Status: Waiting}, {ID: "o", Status: InProgress}}
		for i := range MaxFinished + 2 {
			l.Requests = append(l.Requests, Request{ID: fmt.Sprint(i), Status: Done, Ended: int64(1000 - i)})
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	l, err := Read(ws, "feat")
	if err != nil || len(l.Requests) != MaxFinished+2 || l.Find("w") == nil || l.Find("o") == nil || l.Find("0") == nil || l.Find("100") != nil || l.Find("101") != nil {
		t.Fatalf("%d left, %v", len(l.Requests), err)
	}
}

// D300: what waited in the agent queue becomes waiting requests, in order,
// under the same ids each time it is read, and the old file goes at the
// first change.
func TestOldQueue(t *testing.T) {
	ws := t.TempDir()
	old := oldQueueFile(ws, "feat")
	if err := os.MkdirAll(filepath.Dir(old), 0o700); err != nil {
		t.Fatal(err)
	}
	const a, r = "20261220-150000-0001", "20261220-150000-0002"
	if err := os.WriteFile(old, []byte(`{"schema":1,"next":5,"delivered":9,"items":[
		{"id":2,"text":"one","added":1797750000},
		{"id":3,"text":"blue\n\n[Annotated request `+a+`: 1 annotation, details in x]","added":1797750001,"request":"`+a+`"},
		{"id":4,"text":"[Recorded request `+r+`: 0:12, timeline in x]","added":1797750002,"request":"`+r+`"}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	l, err := Read(ws, "feat")
	if err != nil || len(l.Waiting()) != 3 {
		t.Fatalf("%+v %v", l, err)
	}
	w := l.Waiting()
	if w[0].Text != "one" || w[0].Kind != KindText || !strings.HasSuffix(w[0].ID, "-0002") ||
		w[1].ID != a || w[1].Files != a || w[1].Text != "blue" || w[1].Kind != "annotated" ||
		w[2].ID != r || w[2].Text != "" || w[2].Kind != "recorded" {
		t.Errorf("converted: %+v", w)
	}
	if again, _ := Read(ws, "feat"); again.Requests[0].ID != w[0].ID {
		t.Error("an id changed between two reads")
	}
	if err := Update(ws, "feat", func(l *List) error { l.Remove(w[0].ID); return nil }); err != nil {
		t.Fatal(err)
	}
	if l, _ = Read(ws, "feat"); len(l.Requests) != 2 {
		t.Errorf("after a change: %+v", l)
	}
	if _, err := os.Stat(old); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the old queue is still there: %v", err)
	}
}

// Only one delivery at a time: a second TryDeliver says no at once.
func TestTryDeliver(t *testing.T) {
	ws := t.TempDir()
	unlock, ok, err := TryDeliver(ws, "feat")
	if err != nil || !ok {
		t.Fatal(ok, err)
	}
	if _, ok, err := TryDeliver(ws, "feat"); err != nil || ok {
		t.Fatalf("second: %v, %v", ok, err)
	}
	unlock()
	if u, ok, err := TryDeliver(ws, "feat"); err != nil || !ok {
		t.Fatalf("after unlock: %v, %v", ok, err)
	} else {
		u()
	}
}

// D301: a report is hostile: one that isn't is none, and an answer the user
// couldn't read in full on its button isn't offered.
func TestReadReport(t *testing.T) {
	path := filepath.Join(t.TempDir(), "bot.report.json")
	read := func(s string) *Report {
		t.Helper()
		if err := os.WriteFile(path, []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
		return ReadReport(path)
	}
	for _, bad := range []string{"", "x", "[]", `{"id":"r","state":"cancelled"}`, `{"id":1,"state":"done"}`} {
		if r := read(bad); r != nil {
			t.Errorf("%q: %+v", bad, r)
		}
	}
	long := strings.Repeat("y", MaxSuggestion+1)
	r := read(`{"id":"r","state":"needs-you","ts":5,"summary":"a\u001b[2J\n b` + strings.Repeat("c", 600) + `","suggestions":["ok","ok","two\nlines","\u202egnp","","` + long + `"," b ","c","d","e"]}`)
	if r == nil || !slices.Equal(r.Suggestions, []string{"ok", "b", "c", "d"}) || len([]rune(r.Summary)) != MaxSummary || !strings.HasPrefix(r.Summary, "a [2J bc") {
		t.Errorf("%+v", r)
	}
	if r := read(`{"id":"r","state":"done","suggestions":["x"]}`); r == nil || r.Suggestions != nil {
		t.Errorf("done: %+v", r)
	}
}
