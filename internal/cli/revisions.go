package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/pmezard/go-difflib/difflib"
	"github.com/spf13/cobra"
	"sigs.k8s.io/yaml"

	"github.com/bhat-ganesh/reel/internal/kube"
	"github.com/bhat-ganesh/reel/internal/release"
	"github.com/bhat-ganesh/reel/internal/ui"
)

// addList adds ls.
func (a *app) addList(root *cobra.Command) {
	var allNS bool
	ls := &cobra.Command{
		Use: "ls [filter]", GroupID: "look",
		Short: "Releases, newest first",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := a.kube()
			if err != nil {
				return err
			}
			if allNS {
				fmt.Fprintln(os.Stderr, "📍 "+ui.Cyan(c.Context)+ui.Dim(" › ")+ui.Magenta("all namespaces"))
			} else {
				a.where(c, "", "")
			}
			rels, err := a.list(cmd.Context(), c, allNS)
			if err != nil {
				return err
			}
			if !allNS {
				writeReleaseCache(c, rels)
			}
			f := strings.ToLower(relArg(args, 0))
			rows := [][]string{{"NAME", "REV", "STATUS", "UPDATED"}}
			if allNS {
				rows[0] = append([]string{"NAMESPACE"}, rows[0]...)
			}
			for _, r := range rels {
				if f != "" && !strings.Contains(strings.ToLower(r.Name), f) {
					continue
				}
				row := []string{ui.Bold(r.Name), ui.Dim(revOrDash(r.Revision)), ui.Status(orDash(r.Status)), ui.Dim(ui.Age(r.Updated))}
				if allNS {
					row = append([]string{r.Namespace}, row...)
				}
				rows = append(rows, row)
			}
			ui.Table(os.Stdout, rows)
			return nil
		},
	}
	ls.Flags().BoolVarP(&allNS, "all-namespaces", "A", false, "all namespaces")
	root.AddCommand(ls)
}

// addRevisions adds everything that works on a release's recorded revisions.
func (a *app) addRevisions(root *cobra.Command) {
	relComp := a.completeRelease

	// ---- hist ----
	hist := &cobra.Command{
		Use: "hist [release]", Aliases: []string{"h", "history"}, GroupID: "revs",
		Short: "Revision history",
		Args:  cobra.MaximumNArgs(1), ValidArgsFunction: relComp,
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			rel, c, err := a.relClient(ctx, relArg(args, 0))
			if err != nil {
				return err
			}
			t, have, err := release.Track(ctx, c, a.sources, rel)
			if err != nil {
				return err
			}
			h, err := release.History(ctx, c, t, rel, have)
			if err != nil {
				return err
			}
			ui.Table(os.Stdout, historyRows(h))
			return nil
		},
	}

	// ---- vals ----
	var valsRev int
	var valsAll bool
	vals := &cobra.Command{
		Use: "vals [release]", Aliases: []string{"v", "values"}, GroupID: "revs",
		Short: "Values it was deployed with (-a adds the defaults)",
		Args:  cobra.MaximumNArgs(1), ValidArgsFunction: relComp,
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			rel, c, err := a.relClient(ctx, relArg(args, 0))
			if err != nil {
				return err
			}
			r, err := a.revision(ctx, c, rel, valsRev)
			if err != nil {
				return err
			}
			v := r.Values
			if valsAll {
				v = release.Merge(r.Defaults, r.Values)
			}
			if len(v) == 0 {
				fmt.Println("{}")
				return nil
			}
			b, err := yaml.Marshal(v)
			if err != nil {
				return err
			}
			_, err = os.Stdout.WriteString(ui.YAML(string(b)))
			return err
		},
	}
	vals.Flags().IntVarP(&valsRev, "revision", "r", 0, "revision (default latest)")
	vals.Flags().BoolVarP(&valsAll, "all", "a", false, "include the default values")

	// ---- yaml ----
	var yamlRev int
	yamlCmd := &cobra.Command{
		Use: "yaml [release]", Aliases: []string{"y"}, GroupID: "revs",
		Short: "The Kubernetes YAML it was deployed as",
		Args:  cobra.MaximumNArgs(1), ValidArgsFunction: relComp,
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			rel, c, err := a.relClient(ctx, relArg(args, 0))
			if err != nil {
				return err
			}
			r, err := a.revision(ctx, c, rel, yamlRev)
			if err != nil {
				return err
			}
			_, err = fmt.Println(ui.YAML(strings.TrimSpace(r.Manifest)))
			return err
		},
	}
	yamlCmd.Flags().IntVarP(&yamlRev, "revision", "r", 0, "revision (default latest)")

	// ---- diff ----
	var diffYAML bool
	diff := &cobra.Command{
		Use: "diff [release] [revA] [revB]", Aliases: []string{"df"}, GroupID: "revs",
		Short: "What changed between two revisions (values; -y for the YAML)",
		Long: `Compares two revisions (the REV numbers from "reel hist"). With no numbers it
compares the previous revision with the latest; with one it compares that
revision with the latest. Values by default, the deployed YAML with -y.`,
		Args: cobra.MaximumNArgs(3), ValidArgsFunction: relComp,
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			name, revs := "", []int{}
			for _, s := range args {
				if n, err := strconv.Atoi(s); err == nil {
					revs = append(revs, n)
				} else if name == "" {
					name = s
				} else {
					return fmt.Errorf("unexpected argument %q (revisions are numbers, see reel hist)", s)
				}
			}
			if len(revs) > 2 {
				return fmt.Errorf("at most two revisions")
			}
			rel, c, err := a.relClient(ctx, name)
			if err != nil {
				return err
			}
			t, have, err := release.Track(ctx, c, a.sources, rel)
			if err != nil {
				return err
			}
			latest := have[len(have)-1]
			var ra, rb int
			switch len(revs) {
			case 0:
				if len(have) < 2 {
					return fmt.Errorf("%s has only one revision, nothing to compare", rel)
				}
				ra, rb = have[len(have)-2], latest
			case 1:
				ra, rb = revs[0], latest
			default:
				ra, rb = revs[0], revs[1]
			}
			for _, r := range []int{ra, rb} {
				if !slices.Contains(have, r) {
					return noRevision(r, have)
				}
			}
			var A, B *release.Release
			var errA, errB error
			var wg sync.WaitGroup
			wg.Add(2)
			go func() { defer wg.Done(); A, errA = t.Get(ctx, c, rel, ra) }()
			go func() { defer wg.Done(); B, errB = t.Get(ctx, c, rel, rb) }()
			wg.Wait()
			if err := errors.Join(errA, errB); err != nil {
				return err
			}
			text := func(r *release.Release) (string, error) {
				if diffYAML {
					return strings.TrimSpace(r.Manifest) + "\n", nil
				}
				if len(r.Values) == 0 {
					return "", nil
				}
				b, err := yaml.Marshal(r.Values)
				return string(b), err
			}
			ta, err := text(A)
			if err != nil {
				return err
			}
			tb, err := text(B)
			if err != nil {
				return err
			}
			what := "values"
			if diffYAML {
				what = "YAML"
			}
			out, err := difflib.GetUnifiedDiffString(difflib.UnifiedDiff{
				A: difflib.SplitLines(ta), B: difflib.SplitLines(tb),
				FromFile: fmt.Sprintf("rev %d", ra), ToFile: fmt.Sprintf("rev %d", rb), Context: 3,
			})
			if err != nil {
				return err
			}
			if out == "" {
				fmt.Printf("✅ no %s differences between rev %d and rev %d\n", what, ra, rb)
				return nil
			}
			fmt.Printf("🔀 %s: rev %d → rev %d\n", what, ra, rb)
			for _, l := range strings.Split(strings.TrimRight(out, "\n"), "\n") {
				switch {
				case strings.HasPrefix(l, "---"), strings.HasPrefix(l, "+++"):
					fmt.Println(ui.Bold(l))
				case strings.HasPrefix(l, "@@"):
					fmt.Println(ui.Cyan(l))
				case strings.HasPrefix(l, "+"):
					fmt.Println(ui.Green(l))
				case strings.HasPrefix(l, "-"):
					fmt.Println(ui.Red(l))
				default:
					fmt.Println(ui.Dim(l))
				}
			}
			return nil
		},
	}
	diff.Flags().BoolVarP(&diffYAML, "yaml", "y", false, "compare the deployed YAML instead of the values")

	// ---- roll ----
	var noWait bool
	var timeout time.Duration
	roll := &cobra.Command{
		Use: "roll [release] [revision]", Aliases: []string{"rb", "rollback"}, GroupID: "act",
		Short: "Roll back (pick a revision if omitted), with confirmation",
		Args:  cobra.MaximumNArgs(2), ValidArgsFunction: relComp,
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			rel, c, err := a.relClient(ctx, relArg(args, 0))
			if err != nil {
				return err
			}
			t, have, err := release.Track(ctx, c, a.sources, rel)
			if err != nil {
				return err
			}
			h, err := release.History(ctx, c, t, rel, have)
			if err != nil {
				return err
			}
			cur := h[len(h)-1].Revision
			rev := 0
			if s := relArg(args, 1); s != "" {
				if rev, err = strconv.Atoi(s); err != nil {
					return fmt.Errorf("revision %q: %w", s, err)
				}
			} else {
				if len(h) < 2 {
					return fmt.Errorf("%s has only one revision, nothing to roll back to", rel)
				}
				rows := historyRows(h)
				items := make([]string, 0, len(h)-1)
				revs := make([]int, 0, len(h)-1)
				for i := len(h) - 2; i >= 0; i-- { // newest first, skip current
					items = append(items, strings.Join(rows[i+1], "  "))
					revs = append(revs, h[i].Revision)
				}
				i, err := ui.Pick("rollback to", items, "")
				if err != nil {
					return err
				}
				rev = revs[i]
			}
			if !ui.Confirm(fmt.Sprintf("⏪ Roll back %s  rev %d → %d  in %s/%s?", ui.Bold(rel), cur, rev, c.Context, c.Namespace)) {
				return ui.ErrAborted
			}
			fmt.Fprintln(os.Stderr, ui.Dim("⏳ rolling back…"))
			if err := t.Rollback(c, rel, rev, !noWait, timeout); err != nil {
				return err
			}
			fmt.Println("✅ " + ui.Green("rolled back ") + rel + fmt.Sprintf(" to revision %d (now rev %d)", rev, cur+1))
			return nil
		},
	}
	roll.Flags().BoolVar(&noWait, "no-wait", false, "don't wait for resources to become ready")
	roll.Flags().DurationVar(&timeout, "timeout", 10*time.Minute, "wait timeout")

	// ---- del ----
	var delNoWait bool
	var delTimeout time.Duration
	del := &cobra.Command{
		Use: "del [release]", Aliases: []string{"delete"}, GroupID: "act",
		Short: "Delete the whole release (type its name to confirm)",
		Args:  cobra.MaximumNArgs(1), ValidArgsFunction: relComp,
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			rel, c, err := a.relClient(ctx, relArg(args, 0))
			if err != nil {
				return err
			}
			t, revs, err := release.Track(ctx, c, a.sources, rel)
			if err != nil {
				return err
			}
			fmt.Fprintln(os.Stderr, ui.Red(fmt.Sprintf("⚠️  This DELETES %s (rev %d) and everything in it from %s/%s.", rel, revs[len(revs)-1], c.Context, c.Namespace)))
			if !ui.ConfirmTyped("Type the release name to confirm: ", rel) {
				return ui.ErrAborted
			}
			if err := t.Delete(c, rel, !delNoWait, delTimeout); err != nil {
				return err
			}
			a.forgetReleaseCache()
			fmt.Println("🧨 " + ui.Green("deleted ") + rel)
			return nil
		},
	}
	del.Flags().BoolVar(&delNoWait, "no-wait", false, "don't wait for resources to be deleted")
	del.Flags().DurationVar(&delTimeout, "timeout", 10*time.Minute, "wait timeout")

	root.AddCommand(hist, diff, yamlCmd, vals, roll, del)
}

func statusEmoji(s string) string {
	switch {
	case s == "deployed":
		return "✅"
	case s == "failed":
		return "❌"
	case strings.HasPrefix(s, "pending"), s == "uninstalling":
		return "⏳"
	}
	return ""
}

func historyRows(h []*release.Release) [][]string {
	rows := [][]string{{"REV", "UPDATED", "STATUS", "PACKAGE", "APP", "DESCRIPTION"}}
	for _, r := range h {
		rows = append(rows, []string{ui.Bold(strconv.Itoa(r.Revision)), ui.Dim(r.Updated.Local().Format("2006-01-02 15:04")),
			ui.Status(r.Status), r.Package, ui.Cyan(r.AppVersion), r.Message})
	}
	return rows
}

// revision fetches one recorded revision (0 = newest).
func (a *app) revision(ctx context.Context, c *kube.Client, rel string, rev int) (*release.Release, error) {
	t, have, err := release.Track(ctx, c, a.sources, rel)
	if err != nil {
		return nil, err
	}
	if rev == 0 {
		rev = have[len(have)-1]
	} else if !slices.Contains(have, rev) {
		return nil, noRevision(rev, have)
	}
	return t.Get(ctx, c, rel, rev)
}

func noRevision(rev int, have []int) error {
	return fmt.Errorf("revision %d not found (have %d..%d, see reel hist)", rev, have[0], have[len(have)-1])
}

// list is release.List plus a note on stderr when one of the sources couldn't answer.
func (a *app) list(ctx context.Context, c *kube.Client, allNS bool) ([]release.Summary, error) {
	rels, warn, err := release.List(ctx, c, a.sources, allNS)
	if warn != nil {
		fmt.Fprintln(os.Stderr, ui.Dim("⚠️  the list may be incomplete: "+warn.Error()))
	}
	return rels, err
}

// releaseLine sums up the release: what's running, and a newer revision that isn't.
func releaseLine(r *release.Release) string {
	show := r
	if r.Newest != nil {
		show = r.Newest
	}
	sep := ui.Dim(" · ")
	s := strings.TrimSpace(statusEmoji(show.Status)+" "+ui.Status(show.Status)) + sep + fmt.Sprintf("rev %d", show.Revision)
	if show.Package != "" {
		s += sep + show.Package
	}
	if show.AppVersion != "" {
		s += ui.Dim(" (app " + show.AppVersion + ")")
	}
	s += sep + ui.Dim(ui.Age(show.Updated)+" ago")
	if show.Status != "deployed" && show.Message != "" {
		s += "\n   " + ui.Yellow(show.Message)
	}
	if r.Newest != nil {
		s += "\n   " + ui.Dim(fmt.Sprintf("showing rev %d, the last one that deployed (%s ago)", r.Revision, ui.Age(r.Updated)))
	}
	return s
}

func orDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

func revOrDash(n int) string {
	if n == 0 {
		return "-"
	}
	return strconv.Itoa(n)
}
