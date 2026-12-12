package ui

import (
	"regexp"
	"strings"
	"testing"
)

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

func TestHighlight(t *testing.T) {
	old := Color
	Color = true
	defer func() { Color = old }()

	line := `2026-12-12T01:02:03Z {"level":"ERROR","msg":"boom error"}`
	colored := LogLine(line)

	re := regexp.MustCompile(`(?i)error`)
	h := Highlight(colored, re)
	if Strip(h) != line {
		t.Fatalf("highlighting must not change the text:\n got  %q\n want %q", Strip(h), line)
	}
	if strings.Count(h, "\x1b[7m") < 2 || strings.Count(h, "\x1b[27m") < 2 {
		t.Fatalf("expected two highlighted matches, got %q", h)
	}

	// a match that crosses color boundaries (key color -> string) must stay highlighted after each reset
	cross := regexp.MustCompile(`level":"ERR`)
	h = Highlight(colored, cross)
	if Strip(h) != line {
		t.Fatalf("text changed: %q", Strip(h))
	}
	inside := h[strings.Index(h, "\x1b[7m"):strings.Index(h, "\x1b[27m")]
	for _, reset := range []string{"\x1b[0m"} {
		if strings.Contains(inside, reset) && !strings.Contains(inside, reset+"\x1b[7m") {
			t.Fatalf("highlight dropped after a reset inside the match: %q", inside)
		}
	}

	if Highlight(colored, regexp.MustCompile(`zzz`)) != colored {
		t.Fatal("no match should leave the line untouched")
	}
	Color = false
	if Highlight(colored, re) != colored {
		t.Fatal("no highlight when color is off")
	}
}
