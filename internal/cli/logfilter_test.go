package cli

import "testing"

func TestSmartCase(t *testing.T) {
	cases := []struct {
		pattern string
		ci      bool
	}{
		{"error", true},
		{"error|timeout", true},
		{"Error", false},
		{"ERROR", false},
		{`\Serror`, true}, // \S is an escape, not an uppercase letter
		{`status=5\d\d`, true},
		{`user=Bob`, false},
	}
	for _, c := range cases {
		if got := smartCaseInsensitive(c.pattern); got != c.ci {
			t.Errorf("smartCaseInsensitive(%q) = %v, want %v", c.pattern, got, c.ci)
		}
	}
}

func TestLogFilter(t *testing.T) {
	lines := []string{`{"level":"ERROR","msg":"boom"}`, `{"level":"INFO","msg":"fine"}`, `{"level":"WARN","msg":"error budget low"}`}
	keepCount := func(f *logFilter) (n int) {
		for _, l := range lines {
			if f.keep(l) {
				n++
			}
		}
		return
	}
	var nilFilter *logFilter
	if keepCount(nilFilter) != 3 {
		t.Fatal("a nil filter must keep every line")
	}
	f, err := newLogFilter("error", false) // smart-case: matches ERROR and "error budget"
	if err != nil || keepCount(f) != 2 {
		t.Fatalf("lowercase pattern should match any case: n=%d err=%v", keepCount(f), err)
	}
	f, _ = newLogFilter("ERROR", false) // exact
	if keepCount(f) != 1 {
		t.Fatalf("uppercase pattern should be exact, got %d", keepCount(f))
	}
	f, _ = newLogFilter("error", true) // invert
	if keepCount(f) != 1 || !f.keep(lines[1]) {
		t.Fatalf("invert should keep only the INFO line, got %d", keepCount(f))
	}
	if f, err := newLogFilter("", false); f != nil || err != nil {
		t.Fatal("empty pattern means no filter")
	}
	if _, err := newLogFilter("", true); err == nil {
		t.Fatal("--invert without --grep should be an error")
	}
	if _, err := newLogFilter("err(", false); err == nil {
		t.Fatal("a bad regexp should be an error")
	}
}
