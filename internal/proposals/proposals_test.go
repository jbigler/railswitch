package proposals

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func at(s int64) time.Time { return time.Unix(s, 0) }

// D275: the hash covers everything the card shows, and nothing that
// changes while a proposal waits or runs.
func TestHash(t *testing.T) {
	shown := map[string]bool{"ID": true, "Kind": true, "FromIssue": true, "FromPR": true, "Branch": true, "Base": true,
		"Worktree": true, "Answers": true, "Asked": true, "Title": true, "Text": true, "Request": true, "FollowUp": true, "Warnings": true}
	base := Proposal{ID: 1, Kind: Work}
	typ := reflect.TypeFor[Proposal]()
	for i := range typ.NumField() {
		p := base
		f := reflect.ValueOf(&p).Elem().Field(i)
		switch f.Interface().(type) {
		case string:
			f.SetString("x")
		case bool:
			f.SetBool(true)
		case int, int64:
			f.SetInt(99)
		case []string:
			f.Set(reflect.ValueOf([]string{"x"}))
		default:
			t.Fatalf("field %s: add its type here", typ.Field(i).Name)
		}
		if name := typ.Field(i).Name; (p.Hash() != base.Hash()) != shown[name] {
			t.Errorf("field %s: in the hash %v; want %v", name, !shown[name], shown[name])
		}
	}
	// A new worktree's name is what came of it.
	a, b := Proposal{ID: 1, Kind: Worktree}, Proposal{ID: 1, Kind: Worktree, Worktree: "feat"}
	if a.Hash() != b.Hash() {
		t.Error("adding the worktree changed the hash")
	}
}

func TestCreateReplacePrune(t *testing.T) {
	ws := t.TempDir()
	one, err := Create(ws, Proposal{Kind: Issue, Title: "one"}, 0, at(10))
	if err != nil || one.ID != 1 || one.State != Waiting || one.Created != 10 {
		t.Fatalf("%+v %v", one, err)
	}
	two, err := Create(ws, Proposal{Kind: Issue, Title: "two"}, 1, at(20))
	if err != nil || two.ID != 2 {
		t.Fatalf("%+v %v", two, err)
	}
	f, err := Read(ws)
	if err != nil {
		t.Fatal(err)
	}
	if old, _ := f.Get(1); old.State != Replaced || old.By != 2 || old.Ended != 20 {
		t.Errorf("replaced: %+v", old)
	}
	if _, err := Create(ws, Proposal{Kind: Issue}, 1, at(21)); err == nil || !strings.Contains(err.Error(), "replaced, not waiting") {
		t.Errorf("replacing a replaced one: %v", err)
	}
	if _, err := Create(ws, Proposal{Kind: Issue}, 9, at(21)); err == nil {
		t.Error("replaced a proposal that isn't there")
	}
	if fi, err := os.Stat(filepath.Join(Dir(ws), "proposals.json")); err != nil || fi.Mode().Perm() != 0o600 {
		t.Errorf("file %v %v", fi, err)
	}
	for i := range MaxWaiting - 1 {
		if _, err := Create(ws, Proposal{Kind: Issue}, 0, at(int64(30+i))); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := Create(ws, Proposal{Kind: Issue}, 0, at(60)); err == nil {
		t.Error("more than MaxWaiting wait")
	}
	if _, err := Create(ws, Proposal{Kind: Issue}, 2, at(60)); err != nil {
		t.Errorf("replacing at the limit: %v", err)
	}
	// End them all in the same second: the oldest go first.
	if err := Update(ws, func(f *File) error {
		for i := range f.Proposals {
			if f.Proposals[i].State == Waiting {
				f.Proposals[i].End(Cancelled, at(70))
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	f, err = Read(ws)
	if err != nil || len(f.Proposals) != KeepEnded || f.Proposals[0].ID != 3 {
		t.Errorf("kept %d from %d, %v; want %d from 3", len(f.Proposals), f.Proposals[0].ID, err, KeepEnded)
	}
	if n, err := Create(ws, Proposal{Kind: Issue}, 0, at(80)); err != nil || n.ID != 23 {
		t.Errorf("an ID came back: %+v %v", n, err)
	}
}

func TestNewerSchemaAndFail(t *testing.T) {
	ws := t.TempDir()
	if err := os.MkdirAll(Dir(ws), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(Dir(ws), "proposals.json"), []byte(`{"schema":2}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Read(ws); err == nil || !strings.Contains(err.Error(), "newer railswitch") {
		t.Errorf("schema 2: %v", err)
	}
	p := Proposal{Started: 5}
	p.Fail(errors.New("a\nb\x1b[2J" + strings.Repeat("é", maxError)))
	if p.Started != 0 || strings.ContainsAny(p.Error, "\n\x1b") || len(p.Error) > maxError+8 {
		t.Errorf("error %q", p.Error)
	}
}

func TestTryRun(t *testing.T) {
	ws := t.TempDir()
	unlock, ok, err := TryRun(ws, 1)
	if err != nil || !ok {
		t.Fatal(ok, err)
	}
	if _, ok, err := TryRun(ws, 1); err != nil || ok {
		t.Errorf("a second run got the lock: %v %v", ok, err)
	}
	unlock()
	unlock, ok, err = TryRun(ws, 1)
	if err != nil || !ok {
		t.Fatal("the lock stayed", ok, err)
	}
	unlock()
	if ents, _ := os.ReadDir(Dir(ws)); len(ents) != 0 {
		t.Errorf("left %v", ents)
	}
}
