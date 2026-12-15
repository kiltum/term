package mcp

import (
	"bytes"
	"context"
	"fmt"
	"image/png"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/kiltum/term/internal/control"
	"github.com/kiltum/term/internal/protocol"
)

// sessionSummary is a JSON-friendly view of SessionSummary plus the optional
// session-metadata title and directory.
type sessionSummary struct {
	ID    uint64 `json:"id"`
	Name  string `json:"name,omitempty"`
	Title string `json:"title,omitempty"`
	CWD   string `json:"cwd,omitempty"`
	// Program status from OSC 7501, when the core supports it.
	ProgramState string `json:"program_state,omitempty"`
	ProgramKind  string `json:"program_kind,omitempty"`
	ProgramMsg   string `json:"program_msg,omitempty"`
	Tabs         uint16 `json:"tabs"`
	Panes        uint16 `json:"panes"`
	Controllers  uint16 `json:"controllers"`
}

// paneSummary is a JSON-friendly view of control.PaneInfo.
type paneSummary struct {
	ID       uint64 `json:"id"`
	Cols     int    `json:"cols"`
	Rows     int    `json:"rows"`
	Title    string `json:"title,omitempty"`
	CWD      string `json:"cwd,omitempty"`
	Alive    bool   `json:"alive"`
	Snapshot bool   `json:"snapshot"`
}

type emptyArgs struct{}

type sessionArgs struct {
	SessionID uint64 `json:"session_id" jsonschema:"session id from term_list_sessions or term_create_session"`
}

type createArgs struct {
	Name       string            `json:"name,omitempty" jsonschema:"session display name"`
	Command    string            `json:"command,omitempty" jsonschema:"shell command to run instead of the configured shell"`
	Argv       []string          `json:"argv,omitempty" jsonschema:"explicit argv; the first element is the program"`
	Cwd        string            `json:"cwd,omitempty" jsonschema:"initial working directory"`
	Env        map[string]string `json:"env,omitempty" jsonschema:"environment entries added to the MCP server environment; sending env replaces the core default"`
	Cols       int               `json:"cols,omitempty" jsonschema:"initial columns"`
	Rows       int               `json:"rows,omitempty" jsonschema:"initial rows"`
	Scrollback uint32            `json:"scrollback,omitempty" jsonschema:"retained scrollback lines; 0 uses the core default"`
}

type renameArgs struct {
	SessionID uint64 `json:"session_id" jsonschema:"session id from term_list_sessions or term_create_session"`
	Name      string `json:"name" jsonschema:"new display name"`
}

type sendArgs struct {
	SessionID uint64   `json:"session_id" jsonschema:"session id"`
	PaneID    uint64   `json:"pane_id" jsonschema:"pane id"`
	Text      string   `json:"text,omitempty" jsonschema:"text to type"`
	Enter     bool     `json:"enter,omitempty" jsonschema:"press Return after the text"`
	Keys      []string `json:"keys,omitempty" jsonschema:"named keys to send after the text, e.g. ctrl+c, escape, up, shift+tab, f5"`
}

// validate accepts a bare Enter: enter=true with no text is a useful press of
// Return, not an empty request.
func (a sendArgs) validate() error {
	if a.Text == "" && len(a.Keys) == 0 && !a.Enter {
		return fmt.Errorf("text, keys or enter is required")
	}
	return nil
}

type captureArgs struct {
	SessionID   uint64 `json:"session_id" jsonschema:"session id"`
	PaneID      uint64 `json:"pane_id" jsonschema:"pane id"`
	Scrollback  int    `json:"scrollback,omitempty" jsonschema:"include this many retained rows above the visible screen"`
	JoinWrapped bool   `json:"join_wrapped,omitempty" jsonschema:"join soft-wrapped rows without a newline"`
	MaxBytes    int    `json:"max_bytes,omitempty" jsonschema:"maximum returned text bytes"`
}

type screenshotArgs struct {
	SessionID uint64 `json:"session_id" jsonschema:"session id"`
	PaneID    uint64 `json:"pane_id,omitempty" jsonschema:"pane id; 0 uses the first pane"`
	FontSize  int    `json:"font_size,omitempty" jsonschema:"font size in pixels; 0 uses 14"`
}

type transferArgs struct {
	SessionID  uint64 `json:"session_id" jsonschema:"session id"`
	LocalPath  string `json:"local_path" jsonschema:"path on this machine"`
	RemotePath string `json:"remote_path,omitempty" jsonschema:"path on the session host; relative to the session cwd; empty uses the local basename"`
}

type waitArgs struct {
	SessionID   uint64 `json:"session_id" jsonschema:"session id"`
	PaneID      uint64 `json:"pane_id" jsonschema:"pane id"`
	Match       string `json:"match,omitempty" jsonschema:"text or regular expression to wait for"`
	Regex       bool   `json:"regex,omitempty" jsonschema:"treat match as a regular expression"`
	QuietMS     int    `json:"quiet_ms,omitempty" jsonschema:"return after this long without output; 0 disables"`
	TimeoutMS   int    `json:"timeout_ms,omitempty" jsonschema:"overall timeout in milliseconds; default 30000"`
	JoinWrapped bool   `json:"join_wrapped,omitempty" jsonschema:"join soft-wrapped rows in the returned capture"`
}

type resizeArgs struct {
	SessionID uint64 `json:"session_id" jsonschema:"session id"`
	PaneID    uint64 `json:"pane_id" jsonschema:"pane id"`
	Cols      int    `json:"cols" jsonschema:"columns"`
	Rows      int    `json:"rows" jsonschema:"rows"`
}

// register adds every terminal tool to the SDK server.
func (s *Server) register(srv *sdk.Server) {
	sdk.AddTool(srv, &sdk.Tool{
		Name:        "term_list_sessions",
		Description: "List live terminal sessions with id, tab/pane counts and whether a controller (UI window or agent) is attached.",
	}, s.listSessions)

	sdk.AddTool(srv, &sdk.Tool{
		Name: "term_create_session",
		Description: "Create a headless terminal session controlled by this MCP server. It keeps running between tool calls. " +
			"command is a shell command; argv overrides it with an explicit program and arguments.",
	}, s.createSession)

	sdk.AddTool(srv, &sdk.Tool{
		Name:        "term_list_panes",
		Description: "List a session's panes, their sizes, title, cwd and liveness. Attaches read-only.",
	}, s.listPanes)

	sdk.AddTool(srv, &sdk.Tool{
		Name: "term_send",
		Description: "Send text to a pane. Works when this server controls the session or the core supports shared sessions " +
			"(input-only attach); a UI-owned pane on an older core is read-only. Set enter to press Return.",
	}, s.send)

	sdk.AddTool(srv, &sdk.Tool{
		Name: "term_capture",
		Description: "Read a pane's text and metadata. scrollback includes up to that many retained rows above the visible screen. " +
			"The result is JSON with text, cursor and modes.",
	}, s.capture)

	sdk.AddTool(srv, &sdk.Tool{
		Name: "term_screenshot",
		Description: "Render a pane's visible screen to a PNG image. It uses the headless software renderer, " +
			"so no display server or macOS screen-recording permission is needed. Attaches read-only. " +
			"Returns MCP image content. Cursor is included; tab bar, padding, selection and scrollback are not.",
	}, s.screenshot)

	sdk.AddTool(srv, &sdk.Tool{
		Name: "term_wait",
		Description: "Wait for pane output. Returns when the visible text matches (substring or regex), or when output has been quiet " +
			"for quiet_ms. Use this after sending a command instead of polling.",
	}, s.wait)

	sdk.AddTool(srv, &sdk.Tool{
		Name:        "term_resize",
		Description: "Resize a controlled pane's grid.",
	}, s.resize)

	sdk.AddTool(srv, &sdk.Tool{
		Name:        "term_close_session",
		Description: "Destructive: close every pane and tab in a controlled session, ending its child processes.",
	}, s.closeSession)

	sdk.AddTool(srv, &sdk.Tool{
		Name:        "term_rename_session",
		Description: "Give a session a display name for listings and the picker. Metadata only; panes and child processes are untouched.",
	}, s.renameSession)

	sdk.AddTool(srv, &sdk.Tool{
		Name: "term_upload",
		Description: "Copy a local file into the session host. The remote path is relative to the session's working directory " +
			"(absolute paths are allowed). Uses the direct transfer connection, not the terminal stream.",
	}, s.upload)
	sdk.AddTool(srv, &sdk.Tool{
		Name: "term_download",
		Description: "Copy a file from the session host to this machine. The remote path is relative to the session's working directory " +
			"(absolute paths are allowed).",
	}, s.download)

	sdk.AddTool(srv, &sdk.Tool{
		Name:        "term_observe_session",
		Description: "Attach read-only to an existing session, including one a UI window controls. Use it to inspect the user's terminal without taking the keyboard.",
	}, s.observeSession)

	sdk.AddTool(srv, &sdk.Tool{
		Name:        "term_detach_session",
		Description: "Drop this server's connection to a session. Panes keep running.",
	}, s.detachSession)
}

func (s *Server) listSessions(ctx context.Context, _ *sdk.CallToolRequest, _ emptyArgs) (*sdk.CallToolResult, any, error) {
	sessions, metas, err := s.manager().ListMeta(ctx)
	if err != nil {
		return nil, nil, err
	}
	programs, _ := s.manager().ListProgram(ctx)
	metaByID := make(map[protocol.SessionID]protocol.SessionMeta, len(metas))
	for _, meta := range metas {
		metaByID[meta.Summary.ID] = meta
	}
	programByID := make(map[protocol.SessionID]protocol.SessionProgram, len(programs))
	for _, prog := range programs {
		programByID[prog.SessionID] = prog
	}
	out := make([]sessionSummary, 0, len(sessions))
	for _, sum := range sessions {
		meta := metaByID[sum.ID]
		prog := programByID[sum.ID]
		row := sessionSummary{
			ID: uint64(sum.ID), Name: sum.Name, Title: meta.Title, CWD: meta.CWD,
			Tabs: sum.Tabs, Panes: sum.Panes, Controllers: sum.Controllers,
		}
		if prog.HasState {
			row.ProgramState = prog.State.String()
			row.ProgramKind = prog.Kind
			row.ProgramMsg = prog.Msg
		}
		out = append(out, row)
	}
	return jsonResult(out)
}

// renameSession sets a session's display name. It is not a write to a pane, so
// it is allowed for any session the manager can see, and it logs only ids and
// a length.
func (s *Server) renameSession(ctx context.Context, _ *sdk.CallToolRequest, args renameArgs) (*sdk.CallToolResult, any, error) {
	if args.Name == "" {
		return nil, nil, fmt.Errorf("name is required")
	}
	slog.Info("mcp: rename", "session", args.SessionID, "name_len", len(args.Name))
	if err := s.manager().Rename(ctx, protocol.SessionID(args.SessionID), args.Name); err != nil {
		return nil, nil, err
	}
	return textResult("renamed")
}

func buildCreateRequest(args createArgs) (control.CreateRequest, error) {
	req := control.CreateRequest{
		Name:       args.Name,
		Command:    args.Command,
		Dir:        args.Cwd,
		Scrollback: args.Scrollback,
	}
	if args.Argv != nil {
		if len(args.Argv) == 0 || strings.TrimSpace(args.Argv[0]) == "" {
			return req, fmt.Errorf("argv must name a program")
		}
		req.Command = args.Argv[0]
		req.Args = args.Argv[1:]
	}
	if len(args.Env) > 0 {
		env := os.Environ()
		for k, v := range args.Env {
			env = append(env, k+"="+v)
		}
		req.Env = env
	}
	if args.Cols < 0 || args.Cols > protocol.MaxGridCols || args.Rows < 0 || args.Rows > protocol.MaxGridRows {
		return req, fmt.Errorf("cols/rows out of range")
	}
	if args.Cols > 0 || args.Rows > 0 {
		// Zero means unset; the core defaults and clamps each side.
		req.Grid = protocol.GridSize{Cols: uint16(args.Cols), Rows: uint16(args.Rows)}
	}
	return req, nil
}

func (s *Server) createSession(ctx context.Context, _ *sdk.CallToolRequest, args createArgs) (*sdk.CallToolResult, any, error) {
	req, err := buildCreateRequest(args)
	if err != nil {
		return nil, nil, err
	}
	if err := s.readyCore(); err != nil {
		return nil, nil, fmt.Errorf("start core: %w", err)
	}
	slog.Info("mcp: create session", "name_len", len(req.Name), "command", req.Command != "", "argv", req.Args != nil)
	sess, err := s.manager().Create(ctx, req)
	if err != nil {
		return nil, nil, err
	}
	panes := sess.Panes()
	result := map[string]any{"session_id": sess.ID()}
	if len(panes) > 0 {
		result["pane_id"] = panes[0].ID
		result["cols"] = panes[0].Cols
		result["rows"] = panes[0].Rows
	}
	return jsonResult(result)
}

func (s *Server) listPanes(ctx context.Context, _ *sdk.CallToolRequest, args sessionArgs) (*sdk.CallToolResult, any, error) {
	sess, err := s.sessionFor(ctx, protocol.SessionID(args.SessionID), false)
	if err != nil {
		return nil, nil, err
	}
	return jsonResult(paneSummaries(sess))
}

func (s *Server) send(ctx context.Context, _ *sdk.CallToolRequest, args sendArgs) (*sdk.CallToolResult, any, error) {
	if err := args.validate(); err != nil {
		return nil, nil, err
	}
	sess, err := s.sessionForMode(ctx, protocol.SessionID(args.SessionID), protocol.AttachInput)
	if err != nil {
		return nil, nil, err
	}
	slog.Info("mcp: send", "session", args.SessionID, "pane", args.PaneID, "bytes", len(args.Text), "keys", len(args.Keys))
	if args.Text != "" || args.Enter {
		if err := sess.SendText(protocol.PaneID(args.PaneID), args.Text, args.Enter); err != nil {
			return nil, nil, err
		}
	}
	if len(args.Keys) > 0 {
		if err := sess.SendKeys(protocol.PaneID(args.PaneID), args.Keys); err != nil {
			return nil, nil, err
		}
	}
	return textResult("sent")
}

func (s *Server) capture(ctx context.Context, _ *sdk.CallToolRequest, args captureArgs) (*sdk.CallToolResult, any, error) {
	sess, err := s.sessionFor(ctx, protocol.SessionID(args.SessionID), false)
	if err != nil {
		return nil, nil, err
	}
	snap, err := sess.Capture(ctx, protocol.PaneID(args.PaneID), control.CaptureOptions{
		Scrollback: args.Scrollback, JoinWrapped: args.JoinWrapped, MaxBytes: args.MaxBytes,
	})
	if err != nil {
		return nil, nil, err
	}
	return jsonResult(snap)
}

func (s *Server) screenshot(ctx context.Context, _ *sdk.CallToolRequest, args screenshotArgs) (*sdk.CallToolResult, any, error) {
	sess, err := s.sessionFor(ctx, protocol.SessionID(args.SessionID), false)
	if err != nil {
		return nil, nil, err
	}
	pane := protocol.PaneID(args.PaneID)
	if pane == 0 {
		panes := sess.Panes()
		if len(panes) == 0 {
			return nil, nil, control.ErrNoPane
		}
		pane = panes[0].ID
	}
	img, err := sess.Screenshot(pane, args.FontSize)
	if err != nil {
		return nil, nil, err
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return nil, nil, fmt.Errorf("mcp: encode screenshot: %w", err)
	}
	info, _ := sess.Pane(pane)
	return screenshotResult(pane, info.Cols, info.Rows, buf.Bytes()), nil, nil
}

// screenshotResult builds the MCP content for a rendered pane. ImageContent
// data is raw PNG bytes; the SDK base64-encodes it when marshaling (the data
// field is documented as base64-encoded, but passing pre-encoded text would
// encode it twice).
func screenshotResult(pane protocol.PaneID, cols, rows int, pngData []byte) *sdk.CallToolResult {
	return &sdk.CallToolResult{Content: []sdk.Content{
		&sdk.TextContent{Text: fmt.Sprintf("pane %d: %dx%d cells", pane, cols, rows)},
		&sdk.ImageContent{MIMEType: "image/png", Data: pngData},
	}}
}

func (s *Server) wait(ctx context.Context, _ *sdk.CallToolRequest, args waitArgs) (*sdk.CallToolResult, any, error) {
	sess, err := s.sessionFor(ctx, protocol.SessionID(args.SessionID), false)
	if err != nil {
		return nil, nil, err
	}
	quiet := time.Duration(args.QuietMS) * time.Millisecond
	if args.Match == "" && args.QuietMS == 0 {
		quiet = 500 * time.Millisecond
	}
	timeout := time.Duration(args.TimeoutMS) * time.Millisecond
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	res, err := sess.Wait(ctx, protocol.PaneID(args.PaneID), control.WaitOptions{
		Match: args.Match, Regex: args.Regex, Quiet: quiet, Timeout: timeout, JoinWrapped: args.JoinWrapped,
	})
	if err != nil {
		return nil, nil, err
	}
	if res.TimedOut {
		return nil, nil, fmt.Errorf("wait timed out after %s", res.Elapsed.Round(time.Millisecond))
	}
	return jsonResult(res)
}

func (s *Server) resize(ctx context.Context, _ *sdk.CallToolRequest, args resizeArgs) (*sdk.CallToolResult, any, error) {
	sess, err := s.sessionForMode(ctx, protocol.SessionID(args.SessionID), protocol.AttachInteractive)
	if err != nil {
		return nil, nil, err
	}
	slog.Info("mcp: resize", "session", args.SessionID, "pane", args.PaneID, "cols", args.Cols, "rows", args.Rows)
	if err := sess.Resize(protocol.PaneID(args.PaneID), args.Cols, args.Rows, protocol.CellSize{W: 8, H: 16}); err != nil {
		return nil, nil, err
	}
	return textResult("resized")
}

func (s *Server) closeSession(ctx context.Context, _ *sdk.CallToolRequest, args sessionArgs) (*sdk.CallToolResult, any, error) {
	sess, err := s.sessionForMode(ctx, protocol.SessionID(args.SessionID), protocol.AttachInteractive)
	if err != nil {
		return nil, nil, err
	}
	slog.Info("mcp: close session", "session", args.SessionID)
	if err := sess.CloseSession(); err != nil {
		return nil, nil, err
	}
	if err := sess.WaitClosedErr(ctx, 2*time.Second); err != nil {
		return nil, nil, err
	}
	return textResult(fmt.Sprintf("closing session %d", args.SessionID))
}

func (s *Server) upload(ctx context.Context, _ *sdk.CallToolRequest, args transferArgs) (*sdk.CallToolResult, any, error) {
	if args.LocalPath == "" {
		return nil, nil, fmt.Errorf("local_path is required")
	}
	// Enforce the same control policy as other writes before opening the
	// transfer connection.
	if _, err := s.sessionFor(ctx, protocol.SessionID(args.SessionID), true); err != nil {
		return nil, nil, err
	}
	remote := args.RemotePath
	if remote == "" {
		remote = filepath.Base(args.LocalPath)
	}
	slog.Info("mcp: upload", "session", args.SessionID, "name", filepath.Base(args.LocalPath))
	n, err := s.manager().Upload(ctx, protocol.SessionID(args.SessionID), args.LocalPath, remote)
	if err != nil {
		return nil, nil, err
	}
	return textResult(fmt.Sprintf("uploaded %d bytes", n))
}

func (s *Server) download(ctx context.Context, _ *sdk.CallToolRequest, args transferArgs) (*sdk.CallToolResult, any, error) {
	if args.LocalPath == "" || args.RemotePath == "" {
		return nil, nil, fmt.Errorf("local_path and remote_path are required")
	}
	if _, err := s.sessionFor(ctx, protocol.SessionID(args.SessionID), true); err != nil {
		return nil, nil, err
	}
	slog.Info("mcp: download", "session", args.SessionID, "name", filepath.Base(args.RemotePath))
	n, err := s.manager().Download(ctx, protocol.SessionID(args.SessionID), args.RemotePath, args.LocalPath)
	if err != nil {
		return nil, nil, err
	}
	return textResult(fmt.Sprintf("downloaded %d bytes", n))
}

func (s *Server) observeSession(ctx context.Context, _ *sdk.CallToolRequest, args sessionArgs) (*sdk.CallToolResult, any, error) {
	sess, err := s.sessionFor(ctx, protocol.SessionID(args.SessionID), false)
	if err != nil {
		return nil, nil, err
	}
	return jsonResult(paneSummaries(sess))
}

func (s *Server) detachSession(_ context.Context, _ *sdk.CallToolRequest, args sessionArgs) (*sdk.CallToolResult, any, error) {
	if sess, ok := s.manager().Session(protocol.SessionID(args.SessionID)); ok {
		_ = sess.Close()
		return textResult(fmt.Sprintf("detached from session %d", args.SessionID))
	}
	return textResult(fmt.Sprintf("no connection to session %d", args.SessionID))
}

func paneSummaries(sess *control.Session) []paneSummary {
	panes := sess.Panes()
	out := make([]paneSummary, 0, len(panes))
	for _, p := range panes {
		out = append(out, paneSummary{
			ID: uint64(p.ID), Cols: p.Cols, Rows: p.Rows, Title: p.Title, CWD: p.CWD, Alive: p.Alive, Snapshot: p.Snapshot,
		})
	}
	return out
}
