package mcp

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

func connectTest(t *testing.T) *sdk.ClientSession {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	srv := New(nil)
	serverTransport, clientTransport := sdk.NewInMemoryTransports()
	done := make(chan error, 1)
	go func() { done <- srv.RunTransport(ctx, serverTransport) }()
	client := sdk.NewClient(&sdk.Implementation{Name: "test", Version: "1"}, nil)
	cs, err := client.Connect(ctx, clientTransport, nil)
	if err != nil {
		t.Fatalf("Connect: %v", err)
	}
	t.Cleanup(func() {
		_ = cs.Close()
		select {
		case <-done:
		case <-time.After(2 * time.Second):
			t.Error("server did not stop")
		}
	})
	return cs
}

func TestToolsAreListed(t *testing.T) {
	ctx := context.Background()
	cs := connectTest(t)
	res, err := cs.ListTools(ctx, nil)
	if err != nil {
		t.Fatalf("ListTools: %v", err)
	}
	names := make(map[string]bool)
	for _, tool := range res.Tools {
		names[tool.Name] = true
	}
	for _, want := range []string{
		"term_list_sessions", "term_create_session", "term_list_panes", "term_send",
		"term_capture", "term_screenshot", "term_wait", "term_resize", "term_close_session",
		"term_rename_session", "term_upload", "term_download",
		"term_observe_session", "term_detach_session",
	} {
		if !names[want] {
			t.Errorf("tool %q is missing", want)
		}
	}
	// The generated schemas must require the ids a call needs.
	for _, tool := range res.Tools {
		if tool.Name != "term_send" {
			continue
		}
		schema, _ := json.Marshal(tool.InputSchema)
		if !strings.Contains(string(schema), `"session_id"`) || !strings.Contains(string(schema), `"pane_id"`) ||
			!strings.Contains(string(schema), `"required"`) {
			t.Fatalf("term_send schema = %s", schema)
		}
	}
}

func TestListSessionsWithoutCoreIsEmpty(t *testing.T) {
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())
	ctx := context.Background()
	cs := connectTest(t)
	res, err := cs.CallTool(ctx, &sdk.CallToolParams{Name: "term_list_sessions"})
	if err != nil {
		t.Fatalf("CallTool: %v", err)
	}
	if res.IsError {
		t.Fatalf("list sessions failed: %+v", res.Content)
	}
	text := res.Content[0].(*sdk.TextContent).Text
	if strings.TrimSpace(text) != "[]" {
		t.Fatalf("sessions = %q, want []", text)
	}
}

func TestCreateWithoutCoreReportsError(t *testing.T) {
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())
	ctx := context.Background()
	cs := connectTest(t)
	res, err := cs.CallTool(ctx, &sdk.CallToolParams{Name: "term_create_session", Arguments: map[string]any{"command": "true"}})
	if err != nil {
		t.Fatalf("CallTool: %v", err)
	}
	if !res.IsError {
		t.Fatal("create without a core was not an error")
	}
	text := res.Content[0].(*sdk.TextContent).Text
	if !strings.Contains(text, "dial") && !strings.Contains(text, "core") {
		t.Fatalf("create error = %q", text)
	}
}

func TestSendValidation(t *testing.T) {
	if err := (sendArgs{}).validate(); err == nil {
		t.Fatal("empty send accepted")
	}
	if err := (sendArgs{Enter: true}).validate(); err != nil {
		t.Fatalf("bare enter rejected: %v", err)
	}
	if err := (sendArgs{Keys: []string{"enter"}}).validate(); err != nil {
		t.Fatalf("keys rejected: %v", err)
	}
}

func TestCreateValidation(t *testing.T) {
	if _, err := buildCreateRequest(createArgs{Argv: []string{"  "}}); err == nil {
		t.Fatal("blank argv[0] accepted")
	}
	if _, err := buildCreateRequest(createArgs{Cols: -1}); err == nil {
		t.Fatal("negative cols accepted")
	}
	if _, err := buildCreateRequest(createArgs{Rows: 1 << 20}); err == nil {
		t.Fatal("oversized rows accepted")
	}
	req, err := buildCreateRequest(createArgs{Argv: []string{"sh", "-c", "true"}, Cols: 80, Rows: 24})
	if err != nil {
		t.Fatal(err)
	}
	if req.Command != "sh" || len(req.Args) != 2 || req.Grid.Cols != 80 || req.Grid.Rows != 24 {
		t.Fatalf("request = %+v", req)
	}
}
