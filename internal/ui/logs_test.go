package ui

import "testing"

func TestLogLineKeepsText(t *testing.T) {
	old := Color
	Color = true
	defer func() { Color = old }()
	for _, in := range []string{
		`{"level":"ERROR","time":"2026-12-12T01:02:03Z","msg":"boom"}`,
		`2026-12-12T01:02:03.123Z INFO started`,
		`plain line with no level`,
	} {
		out := LogLine(in)
		if Strip(out) != in {
			t.Errorf("text changed:\n in  %q\n out %q", in, Strip(out))
		}
		if in != "plain line with no level" && out == in {
			t.Errorf("expected color in %q", in)
		}
	}
	if d := DescribeLine("Status:  Running"); Strip(d) != "Status:  Running" || d == "Status:  Running" {
		t.Errorf("describe line: %q", d)
	}
}
