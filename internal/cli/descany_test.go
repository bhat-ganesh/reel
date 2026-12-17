package cli

import (
	corev1 "k8s.io/api/core/v1"
	"strings"
	"testing"

	"github.com/bhat-ganesh/reel/internal/ui"
)

func TestConditionColor(t *testing.T) {
	_ = ui.SetColor("never")
	for _, c := range []struct{ typ, status, want string }{
		{"Ready", "True", "True"}, {"Accepted", "False", "False"}, {"Degraded", "True", "True"}, {"Ready", "Unknown", "Unknown"},
	} {
		if got := conditionColor(c.typ, c.status); got != c.want {
			t.Errorf("%s=%s: got %q", c.typ, c.status, got)
		}
	}
	_ = ui.SetColor("always")
	defer func() { _ = ui.SetColor("never") }()
	code := func(s string) string { return s[:5] } // the leading ANSI color code
	green, red := code(conditionColor("Ready", "True")), code(conditionColor("Ready", "False"))
	if green == red || code(conditionColor("Degraded", "True")) != red || code(conditionColor("Degraded", "False")) != green {
		t.Error("polarity wrong: Degraded=True must look like a problem, Degraded=False like OK")
	}
}

func TestRenderSecret(t *testing.T) {
	_ = ui.SetColor("never")
	s := &corev1.Secret{Type: "Opaque", Data: map[string][]byte{
		"URL":   []byte("postgres://u:p@h/db"),
		"CERT":  []byte("-----BEGIN-----\nabc\n-----END-----\n"),
		"BLOB":  {0xff, 0xfe, 0x00, 0x01},
		"EMPTY": {},
	}}
	s.Name, s.Namespace = "db", "ns"
	out := renderSecret(s)
	if strings.Contains(out, "\n\n\n") || strings.Contains(out, "bytes>\n\n") || strings.Contains(out, "<empty>\n\n") {
		t.Errorf("entries must not be separated by blank lines:\n%s", out)
	}
	for _, want := range []string{"URL: postgres://u:p@h/db", "CERT:\n  -----BEGIN-----\n  abc\n  -----END-----", "BLOB: <binary, 4 bytes>", "EMPTY: <empty>", "(type Opaque)"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
}
