package cli

import (
	"bytes"
	"testing"

	"github.com/spf13/cobra"

	"github.com/bhat-ganesh/reel/internal/ui"
)

// The colored help must read exactly like the plain help once the color codes are stripped.
func TestHelpColorKeepsText(t *testing.T) {
	build := func() *cobra.Command {
		root := &cobra.Command{Use: "x", Short: "🎣 first line", Long: "🎣 first line\n\nmore text"}
		root.PersistentFlags().StringP("context", "C", "", "kube context")
		root.AddGroup(&cobra.Group{ID: "g", Title: "Group:"})
		root.AddCommand(&cobra.Command{Use: "logs [release]", Aliases: []string{"l"}, GroupID: "g", Short: "follow logs", Run: func(*cobra.Command, []string) {}})
		styleHelp(root)
		return root
	}
	render := func(color bool, args ...string) string {
		old := ui.Color
		ui.Color = color
		defer func() { ui.Color = old }()
		var buf bytes.Buffer
		root := build()
		root.SetOut(&buf)
		root.SetErr(&buf)
		root.SetArgs(args)
		if err := root.Execute(); err != nil {
			t.Fatal(err)
		}
		return buf.String()
	}
	for _, args := range [][]string{{"help"}, {"logs", "-h"}} {
		plain, colored := render(false, args...), render(true, args...)
		if colored == plain {
			t.Errorf("%v: expected color codes in the colored help", args)
		}
		if got := ui.Strip(colored); got != plain {
			t.Errorf("%v: text changed by coloring:\n got  %q\n want %q", args, got, plain)
		}
	}
}
