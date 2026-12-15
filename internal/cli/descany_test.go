package cli

import (
	"testing"

	"github.com/bhat-ganesh/reel/internal/ui"
)

func TestConditionColor(t *testing.T) {
	ui.SetColor("never")
	for _, c := range []struct{ typ, status, want string }{
		{"Ready", "True", "True"}, {"Accepted", "False", "False"}, {"Degraded", "True", "True"}, {"Ready", "Unknown", "Unknown"},
	} {
		if got := conditionColor(c.typ, c.status); got != c.want {
			t.Errorf("%s=%s: got %q", c.typ, c.status, got)
		}
	}
	ui.SetColor("always")
	defer ui.SetColor("never")
	code := func(s string) string { return s[:5] } // the leading ANSI color code
	green, red := code(conditionColor("Ready", "True")), code(conditionColor("Ready", "False"))
	if green == red || code(conditionColor("Degraded", "True")) != red || code(conditionColor("Degraded", "False")) != green {
		t.Error("polarity wrong: Degraded=True must look like a problem, Degraded=False like OK")
	}
}
