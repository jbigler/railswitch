package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"
	"time"
)

func serve(t *testing.T, in string) ([]string, error) {
	t.Helper()
	s := Server{Name: "railswitch", Version: "1", Instructions: "how", Tools: []Tool{{
		Name: "echo", Description: "d", Schema: `{"type":"object"}`, ReadOnly: true,
		Call: func(_ context.Context, args json.RawMessage) (string, error) {
			var a struct{ Text string }
			if err := Args(args, &a); err != nil {
				return "", err
			}
			if a.Text == "bad" {
				return "", errors.New("no good")
			}
			return a.Text, nil
		},
	}}}
	var out strings.Builder
	err := s.Serve(context.Background(), strings.NewReader(in), &out)
	return strings.Split(strings.TrimSuffix(out.String(), "\n"), "\n"), err
}

func TestServe(t *testing.T) {
	for _, c := range []struct{ name, in, want string }{
		{"a known version", `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18"}}`,
			`{"jsonrpc":"2.0","id":1,"result":{"capabilities":{"tools":{}},"instructions":"how","protocolVersion":"2025-06-18","serverInfo":{"name":"railswitch","version":"1"}}}`},
		{"an unknown one", `{"id":"a","method":"initialize","params":{"protocolVersion":"2099-01-01"}}`,
			`{"jsonrpc":"2.0","id":"a","result":{"capabilities":{"tools":{}},"instructions":"how","protocolVersion":"2025-11-25","serverInfo":{"name":"railswitch","version":"1"}}}`},
		{"ping", `{"id":2,"method":"ping"}`, `{"jsonrpc":"2.0","id":2,"result":{}}`},
		{"list", `{"id":3,"method":"tools/list"}`,
			`{"jsonrpc":"2.0","id":3,"result":{"tools":[{"annotations":{"readOnlyHint":true},"description":"d","inputSchema":{"type":"object"},"name":"echo"}]}}`},
		{"call", `{"id":4,"method":"tools/call","params":{"name":"echo","arguments":{"text":"a\nb"}}}`,
			`{"jsonrpc":"2.0","id":4,"result":{"content":[{"text":"a\nb","type":"text"}],"isError":false}}`},
		{"no arguments", `{"id":4,"method":"tools/call","params":{"name":"echo"}}`,
			`{"jsonrpc":"2.0","id":4,"result":{"content":[{"text":"","type":"text"}],"isError":false}}`},
		{"a tool's error", `{"id":5,"method":"tools/call","params":{"name":"echo","arguments":{"text":"bad"}}}`,
			`{"jsonrpc":"2.0","id":5,"result":{"content":[{"text":"no good","type":"text"}],"isError":true}}`},
		{"an unknown argument", `{"id":6,"method":"tools/call","params":{"name":"echo","arguments":{"x":1}}}`,
			`{"jsonrpc":"2.0","id":6,"result":{"content":[{"text":"arguments: json: unknown field \"x\"","type":"text"}],"isError":true}}`},
		{"no such tool", `{"id":7,"method":"tools/call","params":{"name":"rm"}}`,
			`{"jsonrpc":"2.0","id":7,"error":{"code":-32602,"message":"no tool \"rm\""}}`},
		{"no such method", `{"id":8,"method":"resources/list"}`,
			`{"jsonrpc":"2.0","id":8,"error":{"code":-32601,"message":"no method \"resources/list\""}}`},
		{"not JSON", `nope`, `{"jsonrpc":"2.0","id":null,"error":{"code":-32700,"message":"not a JSON-RPC message"}}`},
		{"a notification", `{"method":"notifications/initialized"}`, ``},
	} {
		// Each is followed by a ping: whatever came first, the next is answered.
		out, err := serve(t, "\n"+c.in+"\n"+`{"id":99,"method":"ping"}`+"\n")
		want := []string{c.want, `{"jsonrpc":"2.0","id":99,"result":{}}`}
		if c.want == "" {
			want = want[1:]
		}
		if err != nil || strings.Join(out, "\n") != strings.Join(want, "\n") {
			t.Errorf("%s: %v\n got %s\nwant %s", c.name, err, strings.Join(out, "\n"), strings.Join(want, "\n"))
		}
	}
	if _, err := serve(t, strings.Repeat("x", MaxLine+1)); err == nil {
		t.Error("an endless line was read")
	}
}

// A stop ends it while it waits for a message: it must not need SIGKILL.
func TestServeStops(t *testing.T) {
	in, w := io.Pipe()
	defer w.Close()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- Server{}.Serve(ctx, in, io.Discard) }()
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Error(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("still serving")
	}
}
