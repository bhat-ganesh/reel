package cli

import (
	"strings"
	"testing"
	"time"

	"github.com/spf13/cobra"

	"github.com/bhat-ganesh/reel/internal/config"
	"github.com/bhat-ganesh/reel/internal/release"
	"github.com/bhat-ganesh/reel/internal/ui"
)

func TestReleaseLine(t *testing.T) {
	_ = ui.SetColor("never")
	ok := &release.Release{Revision: 9, Status: "deployed", Package: "app-1.0", AppVersion: "2.1", Message: "Upgrade complete", Updated: time.Now().Add(-time.Hour)}
	if got := releaseLine(ok); got != "✅ deployed · rev 9 · app-1.0 (app 2.1) · 60m ago" {
		t.Errorf("%q", got)
	}
	ok.Newest = &release.Release{Revision: 10, Status: "failed", Message: "timed out", Updated: time.Now()}
	got := releaseLine(ok)
	for _, want := range []string{"❌ failed · rev 10", "timed out", "showing rev 9"} {
		if !strings.Contains(got, want) {
			t.Errorf("a failed deploy must be visible, missing %q in %q", want, got)
		}
	}
}

func TestCustomCommandsDontShadowBuiltins(t *testing.T) {
	a := &app{cfg: &config.Config{Commands: map[string]config.Command{"logs": {}, "x": {}, "rails": {}}}}
	root := &cobra.Command{Use: "reel"}
	root.AddGroup(&cobra.Group{ID: "look"}, &cobra.Group{ID: "act"}, &cobra.Group{ID: "revs"})
	a.addList(root)
	a.addCommands(root)
	a.addRevisions(root)
	before := len(root.Commands())
	a.addCustom(root)
	if got := len(root.Commands()) - before; got != 1 {
		t.Errorf("want only rails added, got %d", got)
	}
	seen := map[string]string{}
	for _, c := range root.Commands() {
		for _, n := range append([]string{c.Name()}, c.Aliases...) {
			if seen[n] != "" {
				t.Errorf("%q is used by both %s and %s", n, seen[n], c.Name())
			}
			seen[n] = c.Name()
		}
	}
}
