package web

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jbigler/railswitch/internal/dashconf"
	"github.com/jbigler/railswitch/internal/sys"
)

// TestLive serves the dashboard on test fixtures for a look in a browser:
// `make live` (RS_LIVE=1; RS_LIVE_ADDR, default 127.0.0.1:7799; RS_PRESET, default wall). It runs
// until stopped. Every request is given the guard's Host, cookie and
// Origin, so a plain browser on 127.0.0.1 gets through. The pages:
// /p/ftest/settings (Firewall: a log row, an enforce row with "Allow
// for", a data container), /p/ftest/b (the agent usage chart, and the
// usage card on its Agent tab, and its Requests tab, /p/ftest/b#requests),
// /p/ftest/review, /p/ftest/library, /p/ftest/orchestrator, and the office at
// /p/ftest/virtual-office/cyberpunk/#floor/b, whose camera holds still
// with ?cam=x,y,z&look=x,y,z. The binary embeds static files when it is
// built: rerun it after an edit.
func TestLive(t *testing.T) {
	if os.Getenv("RS_LIVE") == "" {
		t.Skip("RS_LIVE unset: run `make live`")
	}
	addr := os.Getenv("RS_LIVE_ADDR")
	if addr == "" {
		addr = "127.0.0.1:7799"
	}
	f := librariesFixture(t) // /p/ftest/library, with templates
	f.cli.set("--json template ls", templateLsJSON)
	f.cli.set("--json template show rails-pg@2", railsPgShow)
	f.cli.set("--json -C /ws/ftest project show", strings.Replace(projectShowJSON, `"options":[`, `"firewall":{"mode":"","default":"enforce","effective":"enforce","allow":{"app":["api.example.com"],"deps":[],"agent":[]}},"used":["web@1","kv@1","bot@1"],"pack":{"ref":"web@1","choices":["web@1","local:web@1"]},"nvim":{"config_repo":"https://github.com/me/nvim-config.git","config_ref":""},"tools":[{"service":"nvim","start":"on-demand"}],"hooks":{"deps":[],"start":["bin/rails db:test:prepare"],"create":[]},"agents":[{"name":"bot","setup":["gh extension install github/gh-stack"],"default":true}],"options":[`, 1))
	f.cli.set("--json -C /ws/ftest fw show", `{"containers":[
	 {"name":"ftest-main-web","firewall":"firewalled","profiles":["app"],"mode":"log","rejected":[{"addr":"1.2.3.4","proto":"tcp","port":"443","host":"pay.example.com"}]},
	 {"name":"ftest-b-web","firewall":"firewalled","profiles":["app"],"mode":"enforce","rejected":[{"addr":"1.2.3.5","proto":"tcp","port":"443","host":"api.stripe.com"}]},
	 {"name":"ftest-b-db","firewall":"firewalled","profiles":["none"],"mode":"enforce","rejected":[{"addr":"9.9.9.9","proto":"udp","port":"53","host":"dns.example"}]}]}`)
	// The usage views (D187): /p/ftest/b, its Agent tab; its w1 to w7 as the overview's worktrees.
	f.cli.set(usageCmd, strings.NewReplacer(`"w1"`, `"cart-drawer"`, `"w2"`, `"checkout-tax"`, `"w3"`, `"rails-8-1"`, `"w4"`, `"order-exports"`, `"w5"`, `"gift-cards"`, `"w6"`, `"webhooks"`, `"w7"`, `"seo-slugs"`).
		Replace(strings.ReplaceAll(ftestUsage(), `100000`, `1100000`)))
	f.cli.set(reviewKey, reviewJSON)                                                        // /p/ftest/review: chips and flagged notes
	f.cli.set("--json -C /ws/ftest proposal ls", `{"proposals":[`+cardNew+`,`+cardEnd+`]}`) // /p/ftest/orchestrator
	f.cli.set("-C /ws/ftest -w b agent request done 20261224-100000-0001", "")
	f.cli.set("--json -C /ws/ftest overview", strings.Replace(strings.TrimSuffix(ftestOverview("jb/b", "up", bRunning), "}")+`,"orchestrator":{"agent":"bot","running":true,"tools":true,"state":"idle"},"proposals":[{"id":1,"state":"waiting"}]}`, `"links":[{"label":"App","url":"http://b.`,
		`"requests":{"waiting":2,"open":{"id":"20261224-100000-0001","status":"needs_you","text":"Greet in a second language\nPick one that fits.","summary":"Which second language should greet.py use?","suggestions":["Spanish, most of our users after English","French, the translations already exist"],"reports":true,"judged":75}},"links":[{"label":"App","url":"http://b.`, 1))
	f.cli.set("--json -C /ws/ftest -w b agent request ls", `{"slug":"b","requests":[
	 {"id":"20261224-100000-0001","kind":"text","status":"needs_you","text":"Greet in a second language\nPick one that fits.","summary":"Which second language should greet.py use?","suggestions":["Spanish, most of our users after English","French, the translations already exist"],"created_ms":1798106400000},
	 {"id":"20261224-100100-0002","kind":"issue","status":"waiting","text":"Work on GitHub issue #323: How to implement a sql-tap container\nRead it first.","created_ms":1798106460000},
	 {"id":"20261224-100200-0003","files":"20261224-100200-0003","kind":"annotated","status":"waiting","text":"Make these match","annotations":2,"bytes":482113,"created_ms":1798106520000},
	 {"id":"20261224-100300-0004","files":"20261224-100300-0004","kind":"recorded","status":"failed","text":"","duration_ms":48000,"error":"nothing was said and there is no note","bytes":8123456,"created_ms":1798106580000},
	 {"id":"20261224-090000-0005","kind":"review","status":"done","text":"Address the review threads","summary":"Fixed both and answered them.","created_ms":1798102800000}]}`) // the Requests tab (D300)
	// More worktrees, for the wall, 14 in all: one waits for a reply, one failed, six stopped.
	f.cli.set("--json -C /ws/ftest overview", strings.Replace(f.cli.out["--json -C /ws/ftest overview"], `"worktrees":[`, `"worktrees":[`+
		liveWT("cart-drawer", 3, "up", agentJSON("done", "Which icon?", true))+liveWT("search-facets", 4, "failed", agentJSON("working", "busy", false))+
		liveWT("checkout-tax", 5, "up", agentJSON("working", "busy", false))+liveWT("gift-cards", 6, "up", "null")+liveWT("inventory-sync-retries", 7, "partial", agentJSON("idle", "", false))+
		liveWT("order-exports", 8, "up", agentJSON("done", "Done", false))+liveWT("seo-slugs", 9, "stopped", "null")+liveWT("rails-8-1", 10, "stopped", "null")+
		liveWT("admin-audit-log", 11, "stopped", "null")+liveWT("faster-images", 12, "stopped", "null")+liveWT("webhooks", 13, "stopped", "null")+liveWT("coupon-stacking", 14, "stopped", "null"), 1))
	preset := cmp.Or(os.Getenv("RS_PRESET"), "wall")
	df := &dashconf.File{Light: dashconf.Mode{Base: preset}, Dark: dashconf.Mode{Base: preset}}
	colours, err := json.Marshal(map[string]any{"light": map[string]any{"base": preset, "colors": df.Colors(false), "worktrees": df.Worktrees(false)}, "dark": map[string]any{"base": preset, "colors": df.Colors(true), "worktrees": df.Worktrees(true)}})
	if err != nil {
		t.Fatal(err)
	}
	f.cli.set("--json dashboard colors", string(colours))
	// Terminals: every kind runs this script, which prints what it was asked
	// to run and echoes what is typed. Never a shell: this server lets
	// every request in.
	exe := filepath.Join(t.TempDir(), "railswitch")
	if err := os.WriteFile(exe, []byte("#!/bin/sh\necho \"live fixture: railswitch $*\"\nexec cat\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	f.s.c.Exe, f.s.c.Run = exe, sys.Exec{}
	f.s.c.Env = func(context.Context) []string { return []string{"PATH=" + os.Getenv("PATH")} }
	go f.s.Run(t.Context()) // the pollers: the PRs and agent usage arrive with a page open
	h := f.s.Handler()
	t.Logf("serving http://%s/p/ftest (stop with Ctrl-C)", addr)
	err = http.ListenAndServe(addr, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Host = testHost
		r.AddCookie(&http.Cookie{Name: "railswitch_dashboard", Value: testToken})
		if r.Header.Get("Origin") != "" {
			r.Header.Set("Origin", "http://"+testHost)
		}
		h.ServeHTTP(w, r)
	}))
	t.Fatal(err)
}

// liveWT is a worktree of TestLive's overview, with a comma after it.
func liveWT(slug string, id int, state, agent string) string {
	svc := "active/running"
	if state == "stopped" {
		svc = "inactive/dead"
	}
	return fmt.Sprintf(`{"slug":%q,"id":%d,"branch":"jb/%s","base":false,"state":%q,"tests":{"state":"never","stale":false,"last":null},"services":[{"service":"web","role":"app","state":%q},{"service":"nvim","role":"tool","state":%q}],"agent":%s,"links":[{"label":"App","url":"http://%s.ftest.localhost/","group":"app"},{"label":"Mail","url":"http://mail.%s.ftest.localhost/","group":"pack"}]},`, slug, id, slug, state, svc, svc, agent, slug, slug)
}
