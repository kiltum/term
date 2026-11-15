//go:build !darwin

package platform

import (
	"errors"
	"testing"
)

func TestPromptTextUnsupported(t *testing.T) {
	text, ok, err := PromptText("term", "Find:")
	if text != "" || ok {
		t.Fatalf("PromptText = %q, %t; want empty and cancelled", text, ok)
	}
	if !errors.Is(err, ErrUnsupported) {
		t.Fatalf("err = %v, want ErrUnsupported", err)
	}
}
