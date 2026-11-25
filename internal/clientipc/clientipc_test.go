package clientipc

import (
	"os"
	"testing"
)

func TestTryClaimsMatchingWindow(t *testing.T) {
	dir, err := os.MkdirTemp("/tmp", "term-ipc-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	t.Setenv("XDG_RUNTIME_DIR", dir)

	srv, err := Listen(func(req Request) Response {
		if req.SourceSession == 7 && req.SourcePane == 42 {
			return Response{Status: StatusOK}
		}
		return Response{Status: StatusNotMine}
	})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()

	resp, claimed := Try(Request{SourceSession: 7, SourcePane: 42, Target: Target{Session: 3}})
	if !claimed || resp.Status != StatusOK {
		t.Fatalf("Try = %+v, claimed=%t", resp, claimed)
	}
	if _, claimed := Try(Request{SourceSession: 8, SourcePane: 42}); claimed {
		t.Fatal("a request for another pane was claimed")
	}
}

func TestTryReportsHandlerError(t *testing.T) {
	dir, err := os.MkdirTemp("/tmp", "term-ipc-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	t.Setenv("XDG_RUNTIME_DIR", dir)

	srv, err := Listen(func(Request) Response {
		return Response{Status: StatusError, Error: "session 9 is not live"}
	})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()

	resp, claimed := Try(Request{SourceSession: 7, SourcePane: 42, Target: Target{Session: 9}})
	if !claimed || resp.Status != StatusError || resp.Error == "" {
		t.Fatalf("Try = %+v, claimed=%t", resp, claimed)
	}
}

func TestRequestCheck(t *testing.T) {
	if err := (Request{SourceSession: 1, SourcePane: 2}).Check(); err != nil {
		t.Fatal(err)
	}
	if err := (Request{SourcePane: 2}).Check(); err == nil {
		t.Fatal("zero source session was accepted")
	}
	if err := (Request{SourceSession: 1}).Check(); err == nil {
		t.Fatal("zero source pane was accepted")
	}
}
