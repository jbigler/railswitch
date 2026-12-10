// Package prstest fakes the GitHub reads of package prs for tests.
package prstest

import (
	"encoding/json"
	"fmt"
)

// List is the argv prefix of prs.List's query, for systest.Fake.On.
var List = []string{"gh", "api", "graphql", "--input", "-"}

// Answer is prs.List's GraphQL answer holding the PRs of lists, each a
// JSON array of PRs as `gh pr list --json` prints them (statusCheckRollup
// a flat list of checks, a check's workflow in workflowName and its
// event in event). Every PR is under every alias: prs.List keeps
// only those whose headRefName is the alias's branch, so one answer serves
// any branches asked about, in any order.
func Answer(lists ...string) string {
	nodes := []map[string]any{}
	for i, l := range lists {
		var prs []map[string]any
		if err := json.Unmarshal([]byte(l), &prs); err != nil {
			panic(fmt.Sprintf("prstest: list %d: %v", i, err))
		}
		for _, p := range prs {
			var rollup any // gh's null for no checks
			if cs, ok := p["statusCheckRollup"].([]any); ok && len(cs) > 0 {
				for _, c := range cs {
					nest(c.(map[string]any))
				}
				rollup = map[string]any{"contexts": map[string]any{"nodes": cs}}
			}
			delete(p, "statusCheckRollup")
			p["commits"] = map[string]any{"nodes": []any{map[string]any{"commit": map[string]any{"statusCheckRollup": rollup}}}}
			nodes = append(nodes, p)
		}
	}
	repo := map[string]any{}
	for i := range aliases {
		repo[fmt.Sprintf("b%d", i)] = map[string]any{"nodes": nodes}
	}
	out, err := json.Marshal(map[string]any{"data": map[string]any{"repository": repo}})
	if err != nil {
		panic(err)
	}
	return string(out)
}

// aliases is how many aliases Answer fills: at least prs.List's chunk.
const aliases = 50

// nest moves check c's workflowName and event where the GraphQL query
// reads them: checkSuite.workflowRun.
func nest(c map[string]any) {
	wf, hasWF := c["workflowName"]
	ev, hasEv := c["event"]
	if !hasWF && !hasEv {
		return
	}
	delete(c, "workflowName")
	delete(c, "event")
	c["checkSuite"] = map[string]any{"workflowRun": map[string]any{"event": ev, "workflow": map[string]any{"name": wf}}}
}
