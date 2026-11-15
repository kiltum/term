package platform

import (
	"errors"
	"testing"
)

// fakeSystem is the kind of double UI tests use to exercise confirm,
// notification and bell paths without touching the OS.
type fakeSystem struct {
	confirmTitle   string
	confirmMessage string
	confirmOK      bool
	confirmErr     error
	notifyTitle    string
	notifyBody     string
	notifyErr      error
	beeps          int
	beepErr        error
	openedURL      string
}

func (f *fakeSystem) Confirm(title, message string) (bool, error) {
	f.confirmTitle, f.confirmMessage = title, message
	return f.confirmOK, f.confirmErr
}

func (f *fakeSystem) Notify(title, body string) error {
	f.notifyTitle, f.notifyBody = title, body
	return f.notifyErr
}

func (f *fakeSystem) Beep() error {
	f.beeps++
	return f.beepErr
}

func (f *fakeSystem) OpenURL(url string) error {
	f.openedURL = url
	return f.beepErr
}

func TestFakeSystemSatisfiesSystem(t *testing.T) {
	var sys System = &fakeSystem{confirmOK: true}

	ok, err := sys.Confirm("term — bash", "Allow clipboard write?")
	if err != nil || !ok {
		t.Fatalf("Confirm = %v, %v", ok, err)
	}
	if err := sys.Notify("term — bash", "hello"); err != nil {
		t.Fatal(err)
	}
	if err := sys.Beep(); err != nil {
		t.Fatal(err)
	}

	fake := sys.(*fakeSystem)
	if fake.confirmTitle != "term — bash" || fake.confirmMessage != "Allow clipboard write?" {
		t.Fatalf("confirm recorded %q %q", fake.confirmTitle, fake.confirmMessage)
	}
	if fake.notifyTitle != "term — bash" || fake.notifyBody != "hello" {
		t.Fatalf("notify recorded %q %q", fake.notifyTitle, fake.notifyBody)
	}
	if fake.beeps != 1 {
		t.Fatalf("beeps = %d", fake.beeps)
	}

	failing := &fakeSystem{confirmErr: errors.New("x"), notifyErr: errors.New("y"), beepErr: errors.New("z")}
	if _, err := failing.Confirm("t", "m"); err == nil {
		t.Fatal("expected confirm error")
	}
	if err := failing.Notify("t", "b"); err == nil {
		t.Fatal("expected notify error")
	}
	if err := failing.Beep(); err == nil {
		t.Fatal("expected beep error")
	}
}

func TestDefaultNonNil(t *testing.T) {
	if Default() == nil {
		t.Fatal("Default returned nil")
	}
}
