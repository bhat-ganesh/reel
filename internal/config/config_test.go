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
	got := c.SelectorsFor("web", "api")
	want := []string{"app.kubernetes.io/instance=web,app.kubernetes.io/component=api", "release=web,app.kubernetes.io/component=api"}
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
