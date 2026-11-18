package vt

import (
	"encoding/base64"
	"strconv"
	"strings"
	"testing"
)

func b64(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }

func programEvent(t *testing.T, tm *term) *ProgramStatus {
	t.Helper()
	events := tm.s.DrainEvents()
	for i := len(events) - 1; i >= 0; i-- {
		if events[i].Kind == EventProgramStatus {
			if events[i].Program == nil {
				t.Fatal("program status event has no payload")
			}
			return events[i].Program
		}
	}
	t.Fatalf("no program status event in %+v", events)
	return nil
}

func TestProgramStatusReportAndQuery(t *testing.T) {
	tm := newTerm(20, 5)
	tm.write("\x1b]7501;state=working:app=brew:progress=40:msg=" + b64("Installing updates") + "\x1b\\")
	ev := programEvent(t, tm)
	if ev.Cleared || ev.State != ProgramWorking || ev.App != "brew" || ev.Progress != 40 || ev.Msg != "Installing updates" {
		t.Fatalf("event = %+v", ev)
	}
	st, ok := tm.s.ProgramStatus("")
	if !ok || st.State != ProgramWorking || st.App != "brew" || st.Msg != "Installing updates" {
		t.Fatalf("root record = %+v, %v", st, ok)
	}

	tm.write("\x1b]7501;?\x1b\\")
	want := "\x1b]7501;?:states=idle,working,done,blocked,error:kinds=permission,question,auth\x1b\\"
	if got := string(tm.replies); !strings.Contains(got, want) {
		t.Fatalf("detection reply = %q, want %q", got, want)
	}
}

func TestProgramStatusReplacesRecordAndIgnoresBadPairs(t *testing.T) {
	tm := newTerm(20, 5)
	tm.write("\x1b]7501;state=blocked:kind=auth:title=" + b64("Build") + ":msg=" + b64("Password required") + "\x1b\\")
	tm.s.DrainEvents()
	// A new report replaces the record: kind, title and msg are gone.
	tm.write("\x1b]7501;state=done:app=cargo:unknown=x:bogus\x1b\\")
	st, ok := tm.s.ProgramStatus("")
	if !ok || st.State != ProgramDone || st.App != "cargo" {
		t.Fatalf("record = %+v, %v", st, ok)
	}
	if st.Kind != "" || st.Title != "" || st.Msg != "" || st.Progress != ProgressUnset {
		t.Fatalf("record kept stale fields: %+v", st)
	}
}

func TestProgramStatusRecordsClearAndInheritance(t *testing.T) {
	tm := newTerm(20, 5)
	tm.write("\x1b]7501;state=working:app=deploy:msg=" + b64("Deploying") + "\x1b\\")
	tm.write("\x1b]7501;state=working:id=us-east:progress=40:msg=" + b64("Pushing") + "\x1b\\")
	tm.write("\x1b]7501;state=done:id=us-east/health:msg=" + b64("Healthy") + "\x1b\\")
	tm.write("\x1b]7501;state=idle:id=other\x1b\\")
	tm.s.DrainEvents()

	statuses := tm.s.ProgramStatuses()
	if len(statuses) != 4 {
		t.Fatalf("records = %d, want 4", len(statuses))
	}
	if st, _ := tm.s.ProgramStatus("us-east"); st.App != "deploy" {
		t.Fatalf("child app = %q, want inherited deploy", st.App)
	}
	if st, _ := tm.s.ProgramStatus("us-east/health"); st.App != "deploy" {
		t.Fatalf("grandchild app = %q, want inherited deploy", st.App)
	}

	tm.write("\x1b]7501;state=clear:id=us-east\x1b\\")
	cleared := programEvent(t, tm)
	if !cleared.Cleared || cleared.ID != "us-east" {
		t.Fatalf("clear event = %+v", cleared)
	}
	for _, id := range []string{"us-east", "us-east/health"} {
		if _, ok := tm.s.ProgramStatus(id); ok {
			t.Fatalf("record %q survived subtree clear", id)
		}
	}
	if _, ok := tm.s.ProgramStatus("other"); !ok {
		t.Fatal("unrelated record was cleared")
	}

	tm.write("\x1b]7501;state=clear\x1b\\")
	if got := tm.s.ProgramStatuses(); len(got) != 0 {
		t.Fatalf("root clear left records: %+v", got)
	}
}

func TestProgramStatusLimitsAndValidation(t *testing.T) {
	cases := map[string]string{
		"unknown state":    "\x1b]7501;state=exploded\x1b\\",
		"missing state":    "\x1b]7501;msg=" + b64("hi") + "\x1b\\",
		"bad id":           "\x1b]7501;state=idle:id=bad//id\x1b\\",
		"bad base64":       "\x1b]7501;state=idle:msg=a\x1b\\",
		"control in msg":   "\x1b]7501;state=idle:msg=" + b64("a\nb") + "\x1b\\",
		"control in title": "\x1b]7501;state=idle:title=" + b64("a\x1b") + "\x1b\\",
		"oversized msg":    "\x1b]7501;state=idle:msg=" + b64(strings.Repeat("x", 2049)) + "\x1b\\",
		"oversized title":  "\x1b]7501;state=idle:title=" + b64(strings.Repeat("x", 193)) + "\x1b\\",

		"oversized id":      "\x1b]7501;state=idle:id=" + strings.Repeat("a", 129) + "\x1b\\",
		"too many segments": "\x1b]7501;state=idle:id=a/b/c/d/e/f/g/h/i\x1b\\",
	}
	for name, seq := range cases {
		tm := newTerm(20, 5)
		tm.write(seq)
		if got := tm.s.ProgramStatuses(); len(got) != 0 {
			t.Errorf("%s: record = %+v, want none", name, got)
		}
		for _, ev := range tm.s.DrainEvents() {
			if ev.Kind == EventProgramStatus {
				t.Errorf("%s: emitted %+v", name, ev.Program)
			}
		}
	}

	// An invalid app is treated as absent, not as a reason to drop the report.
	tm := newTerm(20, 5)
	tm.write("\x1b]7501;state=idle:app=" + strings.Repeat("a", 33) + "\x1b\\")
	if st, ok := tm.s.ProgramStatus(""); !ok || st.App != "" {
		t.Fatalf("oversized app record = %+v, %v", st, ok)
	}

	// A report larger than the whole-sequence cap is discarded.
	tm = newTerm(20, 5)
	tm.write("\x1b]7501;state=idle:msg=" + strings.Repeat("A", programMaxReport) + "\x1b\\")
	if got := tm.s.ProgramStatuses(); len(got) != 0 {
		t.Fatalf("oversized report stored %+v", got)
	}
}

func TestProgramStatusLifetimes(t *testing.T) {
	tm := newTerm(20, 5)
	tm.write("\x1b]7501;state=working:id=work\x1b\\")
	tm.write("\x1b]7501;state=blocked:id=block:kind=question\x1b\\")
	tm.write("\x1b]7501;state=done:id=finished\x1b\\")
	tm.write("\x1b]7501;state=error:id=failed\x1b\\")
	tm.s.DrainEvents()

	// A new shell prompt drops working and blocked but keeps done and error.
	tm.write("\x1b]133;A\x1b\\")
	if _, ok := tm.s.ProgramStatus("work"); ok {
		t.Fatal("working record survived the prompt")
	}
	if _, ok := tm.s.ProgramStatus("block"); ok {
		t.Fatal("blocked record survived the prompt")
	}
	for _, id := range []string{"finished", "failed"} {
		if _, ok := tm.s.ProgramStatus(id); !ok {
			t.Fatalf("%s did not survive the prompt", id)
		}
	}

	// DECSTR keeps records.
	tm.write("\x1b[!p")
	if _, ok := tm.s.ProgramStatus("finished"); !ok {
		t.Fatal("DECSTR removed a record")
	}

	// RIS clears them and emits one all-clear event.
	tm.write("\x1bc")
	if got := tm.s.ProgramStatuses(); len(got) != 0 {
		t.Fatalf("RIS left records: %+v", got)
	}
	found := false
	for _, ev := range tm.s.DrainEvents() {
		if ev.Kind == EventProgramStatus && ev.Program.Cleared && ev.Program.ID == "" {
			found = true
		}
	}
	if !found {
		t.Fatal("RIS did not emit an all-clear program status event")
	}
}

func TestProgramStatusProcessExitDropsActive(t *testing.T) {
	tm := newTerm(20, 5)
	tm.write("\x1b]7501;state=working\x1b\\")
	tm.write("\x1b]7501;state=done:id=done\x1b\\")
	tm.s.DrainEvents()
	tm.s.ProgramStatusProcessExit()
	if _, ok := tm.s.ProgramStatus(""); ok {
		t.Fatal("working root survived process exit")
	}
	if _, ok := tm.s.ProgramStatus("done"); !ok {
		t.Fatal("done record did not survive process exit")
	}
	ev := programEvent(t, tm)
	if !ev.Cleared || ev.ID != "" {
		t.Fatalf("process exit event = %+v", ev)
	}
}

func TestProgramStatusRecordCap(t *testing.T) {
	tm := newTerm(20, 5)
	for i := 0; i < programMaxRecords+5; i++ {
		tm.write("\x1b]7501;state=idle:id=r" + strconv.Itoa(i) + "\x1b\\")
	}
	if got := len(tm.s.ProgramStatuses()); got != programMaxRecords {
		t.Fatalf("records = %d, want %d", got, programMaxRecords)
	}
	if _, ok := tm.s.ProgramStatus("r0"); ok {
		t.Fatal("least recently updated record was not evicted")
	}
	if _, ok := tm.s.ProgramStatus("r" + strconv.Itoa(programMaxRecords+4)); !ok {
		t.Fatal("newest record is missing")
	}
}

func FuzzProgramStatus(f *testing.F) {
	f.Add([]byte("state=working:app=brew:msg=SGVsbG8="))
	f.Add([]byte("state=blocked:kind=permission:id=a/b:progress=40"))
	f.Add([]byte("state=clear:id=a"))
	f.Add([]byte("?"))
	f.Add([]byte("state=idle:msg="))
	f.Fuzz(func(t *testing.T, data []byte) {
		s := New(fuzzCols, fuzzRows)
		s.SetScrollback(fuzzScrollback)
		reply := s.Write(fuzzStringSequence("\x1b]7501;", data))
		fuzzCheckScreen(t, s, reply)
		if n := len(s.ProgramStatuses()); n > programMaxRecords {
			t.Fatalf("record count = %d, want <= %d", n, programMaxRecords)
		}
		for _, st := range s.ProgramStatuses() {
			if len(st.ID) > programMaxID || len(st.App) > programMaxApp {
				t.Fatalf("unbounded record: %+v", st)
			}
		}
	})
}
