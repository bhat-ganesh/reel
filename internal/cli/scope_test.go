package cli

import "testing"

func TestPartMatches(t *testing.T) {
	s := &scope{rel: "app", part: "web", compLabels: []string{"app.kubernetes.io/component", "component", "tier"}}
	cases := []struct {
		desc   string
		root   string
		labels map[string]string
		want   bool
	}{
		{"short component label", "app", map[string]string{"component": "web"}, true},
		{"standard component label", "app", map[string]string{"app.kubernetes.io/component": "web"}, true},
		{"configured extra key", "app", map[string]string{"tier": "web"}, true},
		{"name suffix, no labels", "app-web", nil, true},
		{"exact part name", "web", nil, true},
		{"other component", "app", map[string]string{"component": "worker"}, false},
		{"no labels, unrelated name", "app-worker", nil, false},
	}
	for _, c := range cases {
		if got := s.matches(c.root, c.labels); got != c.want {
			t.Errorf("%s: matches(%q, %v) = %v, want %v", c.desc, c.root, c.labels, got, c.want)
		}
	}
}
