package cli

import (
	"encoding/json"
	"path/filepath"
	"slices"
	"testing"

	"github.com/jbigler/railswitch/internal/sys"
)

// fw show --json is firewall.sh's tab-separated lines as one document.
func TestFwShowJSON(t *testing.T) {
	ws, _ := lockedWS(t)
	mustRun(t, "-C", ws, "render")
	script := filepath.Join(ws, ".railswitch", "firewall", "firewall.sh")
	f := unitsFake()
	f.On([]string{script, "show"}, sys.Result{Stdout: []byte("C\tfilial-master-rails\tfirewalled\tapp\tlog\nR\tfilial-master-rails\t104.16.0.1\ttcp\t443\tapi.example.com\nR\tfilial-master-rails\t104.16.0.2\ttcp\t443\t\topen\nN\tfilial-master-rails\topen.example.com\t2\topen\nN\tfilial-master-rails\tshut.example.com\t1\t\nN\tfilial-master-rails\tproxy.individual.githubcopilot.com\t4\nL\tfilial-master-rails\t192.168.1.20\t443\tsearch.home.example.com\nN\tfilial-master-rails\tbad name\t1\nN\tfilial-master-rails\t10.0.0.0/8\t1\nC\tfilial-master-browser\tself\t\t\nC\tfilial-master-db\tfirewalled\tnone\tenforce\n")}, nil)
	code, out, errs := runWith(t, f, "-C", ws, "--json", "fw", "show")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errs)
	}
	var doc fwDoc
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatal(err)
	}
	if len(doc.Containers) != 3 {
		t.Fatalf("%+v", doc)
	}
	r := doc.Containers[0]
	if r.Name != "filial-master-rails" || r.Mode != "log" || len(r.Profiles) != 1 || r.Profiles[0] != "app" || len(r.Rejected) != 2 || r.Rejected[0] != (fwRejected{Addr: "104.16.0.1", Proto: "tcp", Port: "443", Host: "api.example.com"}) || !r.Rejected[1].Open {
		t.Errorf("rails = %+v", r)
	}
	// Refused names (D195), one of them allowed since (D316), one from an
	// older firewall.sh; one that isn't a host name is dropped.
	if want := []fwRefused{{Name: "open.example.com", Count: 2, Open: true}, {Name: "shut.example.com", Count: 1}, {Name: "proxy.individual.githubcopilot.com", Count: 4}}; !slices.Equal(r.Refused, want) {
		t.Errorf("rails refused = %+v", r.Refused)
	}
	if len(r.LAN) != 1 || r.LAN[0] != (fwLAN{Addr: "192.168.1.20", Port: "443", Host: "search.home.example.com"}) {
		t.Errorf("rails lan = %+v", r.LAN)
	}
	if b := doc.Containers[1]; b.Firewall != "self" || b.Profiles == nil || b.Rejected == nil || b.Refused == nil || b.LAN == nil {
		t.Errorf("browser = %+v", b)
	}
	var env []string
	for _, c := range f.Cmds {
		if c.Name == script {
			env = c.Env
		}
	}
	found := false
	for _, kv := range env {
		found = found || kv == "FW_FORMAT=tsv"
	}
	if !found {
		t.Error("firewall.sh ran without FW_FORMAT=tsv")
	}
}
