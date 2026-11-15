package policy

import "testing"

func TestDecide(t *testing.T) {
	cases := []struct {
		name   string
		policy string
		bytes  int
		want   Action
	}{
		{"ask", PolicyAsk, 10, ActionAsk},
		{"allow", PolicyAllow, 10, ActionAllow},
		{"deny", PolicyDeny, 10, ActionDeny},
		{"unknown fails closed", "sometimes", 10, ActionDeny},
		{"empty fails closed", "", 10, ActionDeny},
		{"at cap ask", PolicyAsk, MaxClipboardBytes, ActionAsk},
		{"at cap allow", PolicyAllow, MaxClipboardBytes, ActionAllow},
		{"over cap ask", PolicyAsk, MaxClipboardBytes + 1, ActionDeny},
		{"over cap allow", PolicyAllow, MaxClipboardBytes + 1, ActionDeny},
		{"negative", PolicyAllow, -1, ActionDeny},
	}
	for _, tc := range cases {
		if got := Decide(tc.policy, tc.bytes); got != tc.want {
			t.Errorf("%s: Decide(%q, %d) = %v, want %v", tc.name, tc.policy, tc.bytes, got, tc.want)
		}
	}
}

func TestActionString(t *testing.T) {
	for action, want := range map[Action]string{
		ActionAllow: "allow",
		ActionAsk:   "ask",
		ActionDeny:  "deny",
		Action(99):  "Action(99)",
	} {
		if got := action.String(); got != want {
			t.Errorf("Action(%d).String() = %q, want %q", action, got, want)
		}
	}
}
