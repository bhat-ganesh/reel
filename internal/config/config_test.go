package config

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestDefaultsAndSelectors(t *testing.T) {
	t.Setenv("REEL_CONFIG", filepath.Join(t.TempDir(), "missing.yaml"))
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	got := c.SelectorsFor("web")
	want := []string{"app.kubernetes.io/instance=web", "release=web"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v", got)
	}
}

func TestLoadFile(t *testing.T) {
	f := filepath.Join(t.TempDir(), "c.yaml")
	_ = os.WriteFile(f, []byte("namespace: review\ncomponentLabel: component\ncommands:\n  rails: {component: web, command: [bin/rails, console]}\n"), 0o600)
	t.Setenv("REEL_CONFIG", f)
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if c.Namespace != "review" || c.ComponentLabel != "component" || c.Commands["rails"].Command[0] != "bin/rails" {
		t.Fatalf("bad config: %+v", c)
	}
}

func TestComponentLabels(t *testing.T) {
	c := &Config{}
	if got := c.ComponentLabels(); len(got) != 2 || got[0] != "app.kubernetes.io/component" || got[1] != "component" {
		t.Fatalf("defaults should be both well-known keys, got %v", got)
	}
	c.ComponentLabel = "component" // already covered: no duplicate
	if got := c.ComponentLabels(); len(got) != 2 {
		t.Fatalf("a configured key that is already checked must not repeat, got %v", got)
	}
	c.ComponentLabel = "tier"
	if got := c.ComponentLabels(); len(got) != 3 || got[2] != "tier" {
		t.Fatalf("a configured key is added on top, got %v", got)
	}
}
