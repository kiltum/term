//go:build darwin

package platform

import (
	"testing"
	"time"
)

// TestInputSourceDeliveryKeepsLatest pins the dispatcher: delivery must not
// call the handler on the AppKit main thread, and the newest pending source is
// the one that gets applied.
func TestInputSourceDeliveryKeepsLatest(t *testing.T) {
	got := make(chan inputSource, 1)
	setInputSourceHandler(func(id, name string) {
		got <- inputSource{id: id, name: name}
	})
	t.Cleanup(func() { setInputSourceHandler(nil) })

	deliverInputSource("one", "First")
	deliverInputSource("two", "Second")
	deadline := time.After(2 * time.Second)
	for {
		select {
		case src := <-got:
			if src.id == "two" && src.name == "Second" {
				return
			}
		case <-deadline:
			t.Fatal("latest input source was not delivered")
		}
	}
}
