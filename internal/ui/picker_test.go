package ui

import "testing"

func TestScore(t *testing.T) {
	cases := []struct {
		s, q string
		ok   bool
	}{
		{"hw-admin-1-pls-904", "pls", true},
		{"hw-admin-1-pls-904", "hwp9", true}, // subsequence
		{"hw-admin-1-pls-904", "zzz", false},
		{"anything", "", true},
	}
	for _, c := range cases {
		if _, ok := score(c.s, c.q); ok != c.ok {
			t.Errorf("score(%q,%q) ok=%v want %v", c.s, c.q, ok, c.ok)
		}
	}
	sub, _ := score("hw-admin-pls", "pls")
	seq, _ := score("p-l-s-thing", "pls")
	if sub >= seq {
		t.Errorf("substring (%d) should beat subsequence (%d)", sub, seq)
	}
}

func TestPickShortcuts(t *testing.T) {
	if i, err := Pick("x", []string{"only"}, ""); err != nil || i != 0 {
		t.Fatalf("single item: %d %v", i, err)
	}
	if i, err := Pick("x", []string{"alpha", "beta", "gamma"}, "bet"); err != nil || i != 1 {
		t.Fatalf("unique query match: %d %v", i, err)
	}
}
