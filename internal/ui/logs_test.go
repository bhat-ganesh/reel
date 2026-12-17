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

func TestDescribeLineSecretData(t *testing.T) {
	Color = true
	defer func() { Color = false }()
	got := DescribeLine("GLADLY_TOKEN:                  32 bytes")
	if Strip(got) != "GLADLY_TOKEN:                  32 bytes" || got == Strip(got) {
		t.Errorf("secret data line should be colored and unchanged after Strip: %q", got)
	}
	if got := DescribeLine("tls.crt:  1180 bytes"); got == Strip(got) {
		t.Error("lowercase key with a size should be colored")
	}
	if DescribeLine("====") == "====" {
		t.Error("underline should be dim")
	}
}

func TestDescribeLineAlignedLowercase(t *testing.T) {
	Color = true
	defer func() { Color = false }()
	in := "      cpu:                1500m"
	got := DescribeLine(in)
	if Strip(got) != in || got == in {
		t.Errorf("want colored key, text unchanged: %q", got)
	}
}
