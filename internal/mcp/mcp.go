// Package mcp serves tools over the Model Context Protocol's stdio
// transport: JSON-RPC 2.0, one message a line (D274). It has tools only,
// which is all the orchestrator needs, and answers one request at a time.
package mcp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
)

// MaxLine is the longest message read: an issue's 64 KiB of text, every
// byte of it escaped, and some room.
const MaxLine = 1 << 20

// versions are the protocol revisions served; tools over stdio are the same
// in all of them. The last one answers a client that asks for another.
var versions = []string{"2024-11-05", "2025-03-26", "2025-06-18", "2025-11-25"}

// Tool is one tool. Call gets the arguments object as sent, checks it, and
// returns the text the agent reads; an error is text for the agent too.
type Tool struct {
	Name        string
	Description string
	Schema      string // the arguments' JSON schema
	ReadOnly    bool
	Call        func(ctx context.Context, args json.RawMessage) (string, error)
}

// Server is what Serve announces and runs.
type Server struct {
	Name, Version string
	Instructions  string // how to use the tools, for the agent
	Tools         []Tool
}

type message struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func (e *rpcError) Error() string { return e.Message }

// JSON-RPC's error codes.
const (
	codeParse   = -32700
	codeRequest = -32600
	codeMethod  = -32601
	codeParams  = -32602
)

// Serve answers in's messages on out until in ends or ctx does. Everything
// read is hostile: a line over MaxLine ends the connection.
func (s Server) Serve(ctx context.Context, in io.Reader, out io.Writer) error {
	lines, ended := make(chan []byte), make(chan error, 1)
	go func() { // apart, as a read of stdin can't be cancelled: a stop would hang
		sc := bufio.NewScanner(in)
		sc.Buffer(make([]byte, 0, 64<<10), MaxLine)
		for sc.Scan() {
			select {
			case lines <- bytes.Clone(sc.Bytes()):
			case <-ctx.Done():
				return
			}
		}
		err := sc.Err()
		if errors.Is(err, bufio.ErrTooLong) {
			err = fmt.Errorf("mcp: a message over %d bytes", MaxLine)
		}
		ended <- err
	}()
	enc := json.NewEncoder(out)
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case err := <-ended:
			return err
		case line := <-lines:
			if err := s.answer(ctx, enc, line); err != nil {
				return err
			}
		}
	}
}

// answer writes the reply to one line, if it gets one.
func (s Server) answer(ctx context.Context, enc *json.Encoder, line []byte) error {
	if len(bytes.TrimSpace(line)) == 0 {
		return nil
	}
	var m message
	if err := json.Unmarshal(line, &m); err != nil {
		return reply(enc, json.RawMessage("null"), nil, &rpcError{codeParse, "not a JSON-RPC message"})
	}
	if len(m.ID) == 0 { // a notification, which gets no answer
		return nil
	}
	res, err := s.handle(ctx, m)
	return reply(enc, m.ID, res, err)
}

func reply(enc *json.Encoder, id json.RawMessage, result any, err error) error {
	out := struct {
		JSONRPC string          `json:"jsonrpc"`
		ID      json.RawMessage `json:"id"`
		Result  any             `json:"result,omitempty"`
		Error   *rpcError       `json:"error,omitempty"`
	}{JSONRPC: "2.0", ID: id, Result: result}
	if err != nil {
		var re *rpcError
		if !errors.As(err, &re) {
			re = &rpcError{codeRequest, err.Error()}
		}
		out.Error = re
	}
	return enc.Encode(out)
}

func (s Server) handle(ctx context.Context, m message) (any, error) {
	switch m.Method {
	case "initialize":
		var p struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		_ = json.Unmarshal(m.Params, &p) // without one: the last version
		v := versions[len(versions)-1]
		if slices.Contains(versions, p.ProtocolVersion) {
			v = p.ProtocolVersion
		}
		return map[string]any{
			"protocolVersion": v,
			"capabilities":    map[string]any{"tools": map[string]any{}},
			"serverInfo":      map[string]any{"name": s.Name, "version": s.Version},
			"instructions":    s.Instructions,
		}, nil
	case "ping":
		return map[string]any{}, nil
	case "tools/list":
		tools := []any{}
		for _, t := range s.Tools {
			tools = append(tools, map[string]any{
				"name": t.Name, "description": t.Description, "inputSchema": json.RawMessage(t.Schema),
				"annotations": map[string]any{"readOnlyHint": t.ReadOnly},
			})
		}
		return map[string]any{"tools": tools}, nil
	case "tools/call":
		var p struct {
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
		}
		if err := json.Unmarshal(m.Params, &p); err != nil {
			return nil, &rpcError{codeParams, "tools/call: " + err.Error()}
		}
		i := slices.IndexFunc(s.Tools, func(t Tool) bool { return t.Name == p.Name })
		if i < 0 {
			return nil, &rpcError{codeParams, fmt.Sprintf("no tool %q", p.Name)}
		}
		text, err := s.Tools[i].Call(ctx, p.Arguments)
		if err != nil {
			text = err.Error()
		}
		return map[string]any{
			"content": []any{map[string]any{"type": "text", "text": text}},
			"isError": err != nil,
		}, nil
	}
	return nil, &rpcError{codeMethod, fmt.Sprintf("no method %q", m.Method)}
}

// Args decodes a tool's arguments into v, refusing a name v doesn't have.
// No arguments at all are an empty object.
func Args(args json.RawMessage, v any) error {
	if len(args) == 0 || string(args) == "null" {
		return nil
	}
	d := json.NewDecoder(bytes.NewReader(args))
	d.DisallowUnknownFields()
	if err := d.Decode(v); err != nil {
		return fmt.Errorf("arguments: %w", err)
	}
	return nil
}
