package cli

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"sigs.k8s.io/yaml"

	"github.com/bhat-ganesh/reel/internal/release"
	"github.com/bhat-ganesh/reel/internal/ui"
)

func (a *app) addHelm(root *cobra.Command) {
	relComp := a.completeRelease

	// ---- ls ----
	var allNS bool
	ls := &cobra.Command{
		Use: "ls [filter]", Aliases: []string{"list"}, GroupID: "helm",
		Short: "Releases, newest first (metadata only, no payload decoding)",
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
			rels, err := release.List(cmd.Context(), c, allNS)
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
				row := []string{ui.Bold(r.Name), ui.Dim(strconv.Itoa(r.Revision)), ui.Status(r.Status), ui.Dim(ui.Age(r.Updated))}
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

	// ---- status ----
	var showNotes bool
	status := &cobra.Command{
		Use: "status [release]", Aliases: []string{"s", "st"}, GroupID: "helm",
		Short: "Release status, chart, and notes",
		Args:  cobra.MaximumNArgs(1), ValidArgsFunction: relComp,
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			rel, c, err := a.relClient(ctx, relArg(args, 0))
			if err != nil {
				return err
			}
			r, err := release.Get(ctx, c, rel, 0)
			if err != nil {
				return err
			}
			kv := func(k, v string) { fmt.Printf("%s %s\n", ui.Bold(fmt.Sprintf("%-10s", k+":")), v) }
			kv("Name", r.Name)
			kv("Namespace", r.Namespace)
			kv("Revision", strconv.Itoa(r.Version))
			kv("Status", ui.Status(r.Info.Status)+" "+statusEmoji(r.Info.Status))
			kv("Chart", r.Chart.Metadata.Name+"-"+r.Chart.Metadata.Version+"  (app "+r.Chart.Metadata.AppVersion+")")
			kv("Deployed", r.Info.LastDeployed.Local().Format(time.DateTime)+"  ("+ui.Age(r.Info.LastDeployed)+" ago)")
			kv("Message", r.Info.Description)
			if n := strings.TrimSpace(r.Info.Notes); n != "" {
				if showNotes {
					fmt.Printf("\n%s\n%s\n", ui.Bold("📝 Notes"), n)
				} else {
					fmt.Println(ui.Dim(fmt.Sprintf("📝 %d lines of release notes (--notes)", strings.Count(n, "\n")+1)))
				}
			}
			return nil
		},
	}

	status.Flags().BoolVar(&showNotes, "notes", false, "print the release notes")

	// ---- hist ----
	hist := &cobra.Command{
		Use: "hist [release]", Aliases: []string{"h", "history"}, GroupID: "helm",
		Short: "Revision history",
		Args:  cobra.MaximumNArgs(1), ValidArgsFunction: relComp,
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			rel, c, err := a.relClient(ctx, relArg(args, 0))
			if err != nil {
				return err
			}
			h, err := release.History(ctx, c, rel)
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
		Use: "vals [release]", Aliases: []string{"v", "values"}, GroupID: "helm",
		Short: "Values used for a revision (-a merges chart defaults)",
		Args:  cobra.MaximumNArgs(1), ValidArgsFunction: relComp,
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			rel, c, err := a.relClient(ctx, relArg(args, 0))
			if err != nil {
				return err
			}
			r, err := release.Get(ctx, c, rel, valsRev)
			if err != nil {
				return err
			}
			v := r.Config
			if valsAll {
				v = release.Merge(r.Chart.Values, r.Config)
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
	vals.Flags().BoolVarP(&valsAll, "all", "a", false, "include chart default values")

	// ---- man ----
	var manRev int
	man := &cobra.Command{
		Use: "man [release]", Aliases: []string{"m", "manifest"}, GroupID: "helm",
		Short: "Rendered manifest of a revision",
		Args:  cobra.MaximumNArgs(1), ValidArgsFunction: relComp,
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			rel, c, err := a.relClient(ctx, relArg(args, 0))
			if err != nil {
				return err
			}
			r, err := release.Get(ctx, c, rel, manRev)
			if err != nil {
				return err
			}
			_, err = fmt.Println(ui.YAML(strings.TrimSpace(r.Manifest)))
			return err
		},
	}
	man.Flags().IntVarP(&manRev, "revision", "r", 0, "revision (default latest)")

	// ---- roll ----
	var noWait bool
	var timeout time.Duration
	roll := &cobra.Command{
		Use: "roll [release] [revision]", Aliases: []string{"rb", "rollback"}, GroupID: "helm",
		Short: "Roll back (pick a revision if omitted), with confirmation",
		Args:  cobra.MaximumNArgs(2), ValidArgsFunction: relComp,
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			rel, c, err := a.relClient(ctx, relArg(args, 0))
			if err != nil {
				return err
			}
			h, err := release.History(ctx, c, rel)
			if err != nil {
				return err
			}
			cur := h[len(h)-1].Version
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
					revs = append(revs, h[i].Version)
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
			if err := release.Rollback(c.Context, c.Namespace, rel, rev, !noWait, timeout); err != nil {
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
		Use: "del [release]", Aliases: []string{"uninstall"}, GroupID: "helm",
		Short: "Uninstall (type the release name to confirm)",
		Args:  cobra.MaximumNArgs(1), ValidArgsFunction: relComp,
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			rel, c, err := a.relClient(ctx, relArg(args, 0))
			if err != nil {
				return err
			}
			revs, err := release.Revisions(ctx, c, rel)
			if err != nil {
				return err
			}
			fmt.Fprintln(os.Stderr, ui.Red(fmt.Sprintf("⚠️  This UNINSTALLS %s (rev %d) from %s/%s.", rel, revs[len(revs)-1], c.Context, c.Namespace)))
			if !ui.ConfirmTyped("Type the release name to confirm: ", rel) {
				return ui.ErrAborted
			}
			if err := release.Uninstall(c.Context, c.Namespace, rel, !delNoWait, delTimeout); err != nil {
				return err
			}
			a.forgetReleaseCache()
			fmt.Println("🧨 " + ui.Green("uninstalled ") + rel)
			return nil
		},
	}
	del.Flags().BoolVar(&delNoWait, "no-wait", false, "don't wait for resources to be deleted")
	del.Flags().DurationVar(&delTimeout, "timeout", 10*time.Minute, "wait timeout")

	root.AddCommand(ls, status, hist, vals, man, roll, del)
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
	rows := [][]string{{"REV", "UPDATED", "STATUS", "CHART", "APP", "DESCRIPTION"}}
	for _, r := range h {
		rows = append(rows, []string{ui.Bold(strconv.Itoa(r.Version)), ui.Dim(r.Info.LastDeployed.Local().Format("2006-01-02 15:04")),
			ui.Status(r.Info.Status), r.Chart.Metadata.Name + "-" + r.Chart.Metadata.Version, ui.Cyan(r.Chart.Metadata.AppVersion), r.Info.Description})
	}
	return rows
}
