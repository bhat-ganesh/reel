package cli

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/spf13/cobra"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/types"

	"github.com/bhat-ganesh/reel/internal/kube"
	"github.com/bhat-ganesh/reel/internal/release"
	"github.com/bhat-ganesh/reel/internal/ui"
)

func (a *app) addCommands(root *cobra.Command) {
	relComp := a.completeRelease

	// ---- rel: also what plain `reel <release>` runs ----
	var wide bool
	wideFlag := func(cmd *cobra.Command) {
		cmd.Flags().BoolVarP(&wide, "wide", "o", false, "extra (wide) columns and idle ReplicaSets")
	}
	rel := &cobra.Command{
		Use: "rel [release] [part]", Aliases: []string{"r"}, GroupID: "look",
		Short: "Everything in a release (same as `reel <release>`)",
		Args:  cobra.MaximumNArgs(2), ValidArgsFunction: relComp,
		RunE: func(cmd *cobra.Command, args []string) error {
			return a.showRelease(cmd.Context(), relArg(args, 0), relArg(args, 1), wide)
		},
	}
	wideFlag(rel)
	wideFlag(root)
	root.Args, root.ValidArgsFunction = cobra.MaximumNArgs(2), relComp
	root.RunE = func(cmd *cobra.Command, args []string) error {
		if len(args) == 0 {
			return cmd.Help()
		}
		err := a.showRelease(cmd.Context(), args[0], relArg(args, 1), wide)
		if errors.Is(err, errNothing) {
			return didYouMean(root, args[0], err)
		}
		return err
	}
	root.SetFlagErrorFunc(func(cmd *cobra.Command, err error) error {
		if cmd == root && len(os.Args) > 1 { // `reel lgos my-app -a`: root doesn't know -a
			return didYouMean(root, os.Args[1], err)
		}
		return err
	})

	// ---- pods ----
	var watch, podsWide bool
	pods := &cobra.Command{
		Use: "pods [release] [part]", Aliases: []string{"p"}, GroupID: "look",
		Short: "Pods of a release, -w to watch, -o for wide",
		Args:  cobra.MaximumNArgs(2), ValidArgsFunction: relComp,
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			part := relArg(args, 1)
			rel, c, err := a.relClient(ctx, relArg(args, 0), part)
			if err != nil {
				return err
			}
			wide := podsWide
			podRes := []kube.Resource{kube.DefaultResources[0]}
			sel := a.cfg.SelectorsFor(rel)
			sc := a.startScope(ctx, c, rel, part) // loads in parallel with the first pod list
			first := true
			var seen map[string]string // pod -> state signature of the previous frame
			changed := map[string]bool{}
			for {
				var usage map[string]kube.Usage
				var usageDone chan struct{}
				if wide { // CPU/MEM come from metrics-server, fetched alongside the pod list
					usageDone = make(chan struct{})
					go func() { usage = c.PodUsage(ctx, sel); close(usageDone) }()
				}
				tables, err := c.Tables(ctx, podRes, sel)
				if err != nil {
					return err
				}
				if usageDone != nil {
					<-usageDone
				}
				if _, err := sc.wait(); err != nil {
					return err
				}
				sc.others, sc.hiddenDone = map[string]int{}, 0
				tables = kube.SortRows(sc.dropFinishedRows(sc.filterTables(tables)))
				if wide && len(tables) > 0 {
					addUsageColumns(tables[0], usage)
				}
				var out io.Writer = os.Stdout
				var frame bytes.Buffer
				if watch {
					out = &frame
					_, _ = fmt.Fprintln(out, ui.Dim(fmt.Sprintf("%s  %s/%s  every 2s, Ctrl-C to stop", time.Now().Format("15:04:05"), c.Context, c.Namespace)))
				}
				if len(tables) == 0 {
					if !watch && part != "" {
						return sc.noneErr("pods")
					}
					_, _ = fmt.Fprintln(out, "📭 no pods")
				} else {
					printTableMarked(out, tables[0], wide, false, func(n string) bool { return changed[n] })
					if watch {
						seen, changed = podSigs(tables[0], seen)
					}
				}
				if watch {
					if first {
						fmt.Print("\x1b[H\x1b[2J") // once: start from a clean screen
						first = false
					}
					paintFrame(frame.Bytes())
				}
				if !watch {
					sc.printHint()
					return nil
				}
				select {
				case <-ctx.Done():
					return nil
				case <-time.After(2 * time.Second):
				}
			}
		},
	}
	pods.Flags().BoolVarP(&watch, "watch", "w", false, "refresh every 2s")
	pods.Flags().BoolVarP(&podsWide, "wide", "o", false, "extra columns (IP, NODE, ...)")

	// ---- logs ----
	var (
		all, previous, noFollow bool
		container               string
		tail                    int64
		since                   time.Duration
	)
	logs := &cobra.Command{
		Use: "logs [release] [part]", Aliases: []string{"l"}, GroupID: "look",
		Short: "Follow logs: pick a pod, or -a for every pod at once",
		Args:  cobra.MaximumNArgs(2), ValidArgsFunction: relComp,
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			rel, c, err := a.relClient(ctx, relArg(args, 0), relArg(args, 1))
			if err != nil {
				return err
			}
			opts := corev1.PodLogOptions{Follow: !noFollow && !previous, Previous: previous}
			if tail >= 0 {
				opts.TailLines = &tail
			}
			if since > 0 {
				s := int64(since.Seconds())
				opts.SinceSeconds = &s
			}
			if all {
				ps, sc, err := a.releasePods(ctx, c, rel, relArg(args, 1))
				if err != nil {
					return err
				}
				if len(ps) == 0 {
					return sc.noneErr("pods")
				}
				return streamAll(ctx, c, ps, container, opts)
			}
			pod, err := a.pickPod(ctx, c, rel, relArg(args, 1), false)
			if err != nil {
				return err
			}
			ctr, err := pickContainer(pod, container, rel)
			if err != nil {
				return err
			}
			opts.Container = ctr
			fmt.Fprintln(os.Stderr, ui.Dim("📜 "+pod.Name+" ("+ctr+")"))
			rc, err := c.CS.CoreV1().Pods(c.Namespace).GetLogs(pod.Name, &opts).Stream(ctx)
			if err != nil {
				return err
			}
			defer func() { _ = rc.Close() }()
			if !ui.Color {
				_, err = io.Copy(os.Stdout, rc)
			} else {
				err = colorCopy(rc)
			}
			if ctx.Err() != nil {
				return nil
			}
			return err
		},
	}
	logs.Flags().BoolVarP(&all, "all", "a", false, "stream every pod/container of the release, prefixed")
	logs.Flags().BoolVarP(&previous, "previous", "p", false, "logs of the previous (crashed) container")
	logs.Flags().BoolVar(&noFollow, "no-follow", false, "print and exit instead of following")
	logs.Flags().StringVarP(&container, "container", "c", "", "container name")
	logs.Flags().Int64Var(&tail, "tail", 200, "lines of history (-1 = all)")
	logs.Flags().DurationVar(&since, "since", 0, "only logs newer than this, e.g. 10m")

	// ---- exec ----
	var execCtr string
	var noTTY bool
	execCmd := &cobra.Command{
		Use: "exec [release] [part] [-- command...]", Aliases: []string{"x", "sh"}, GroupID: "act",
		Short: "Shell (or command) in a pod",
		Args:  cobra.ArbitraryArgs, ValidArgsFunction: relComp,
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			pos, command := splitDash(cmd, args)
			if len(pos) > 2 {
				return fmt.Errorf("too many arguments (put the command after --)")
			}
			if len(command) == 0 {
				command = []string{"sh", "-c", "command -v bash >/dev/null && exec bash || exec sh"}
			}
			rel, c, err := a.relClient(ctx, relArg(pos, 0), relArg(pos, 1))
			if err != nil {
				return err
			}
			pod, err := a.pickPod(ctx, c, rel, relArg(pos, 1), true)
			if err != nil {
				return err
			}
			ctr, err := pickContainer(pod, execCtr, rel)
			if err != nil {
				return err
			}
			fmt.Fprintln(os.Stderr, ui.Dim("🐚 "+pod.Name+" ("+ctr+")"))
			return c.Exec(ctx, pod.Name, ctr, command, !noTTY)
		},
	}
	execCmd.Flags().StringVarP(&execCtr, "container", "c", "", "container name")
	execCmd.Flags().BoolVarP(&noTTY, "no-tty", "T", false, "don't allocate a terminal (for commands that just print; more reliable for big output)")

	// ---- desc ----
	var decode bool
	desc := &cobra.Command{
		Use: "desc [release] [part]", Aliases: []string{"d"}, GroupID: "look",
		Short: "Describe anything in a release: pick a type, then an object (-x decodes Secrets)",
		Args:  cobra.MaximumNArgs(2), ValidArgsFunction: relComp,
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			rel, c, err := a.relClient(ctx, relArg(args, 0), relArg(args, 1))
			if err != nil {
				return err
			}
			return a.descAny(ctx, c, rel, relArg(args, 1), decode)
		},
	}

	desc.Flags().BoolVarP(&decode, "decode", "x", false, "decode Secret values when you pick a Secret")

	// ---- ev ----
	var warnOnly bool
	var limit int
	ev := &cobra.Command{
		Use: "ev [release] [part]", Aliases: []string{"e", "events"}, GroupID: "look",
		Short: "Recent events for a release's objects",
		Args:  cobra.MaximumNArgs(2), ValidArgsFunction: relComp,
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			rel, c, err := a.relClient(ctx, relArg(args, 0))
			if err != nil {
				return err
			}
			part := relArg(args, 1)
			type evRes struct {
				l   *corev1.EventList
				err error
			}
			evCh := make(chan evRes, 1)
			go func() {
				opts := metav1.ListOptions{}
				if warnOnly {
					opts.FieldSelector = "type=Warning"
				}
				l, err := c.CS.CoreV1().Events(c.Namespace).List(ctx, opts)
				evCh <- evRes{l, err}
			}()
			tables, _, err := a.scopedTables(ctx, c, rel, part)
			if err != nil {
				return err
			}
			// in-scope objects by kind/name; pods of a kept RS/Job count even after deletion
			names := map[string]bool{}
			var parents []string
			for _, t := range tables {
				for _, row := range t.Rows {
					n := kube.RowMeta(row).Name
					names[t.Resource.Obj+"/"+n] = true
					if t.Resource.Obj == "replicaset" || t.Resource.Obj == "job" {
						parents = append(parents, n+"-")
					}
				}
			}
			r := <-evCh
			if r.err != nil {
				return r.err
			}
			var evs []corev1.Event
			for _, e := range r.l.Items {
				kind, n := strings.ToLower(e.InvolvedObject.Kind), e.InvolvedObject.Name
				keep := names[kind+"/"+n]
				for _, p := range parents {
					if !keep && kind == "pod" && strings.HasPrefix(n, p) && len(n) == len(p)+5 {
						keep = true
					}
				}
				if keep {
					evs = append(evs, e)
				}
			}
			printEvents(evs, limit)
			return nil
		},
	}
	ev.Flags().BoolVarP(&warnOnly, "warn", "W", false, "warnings only")
	ev.Flags().IntVar(&limit, "limit", 40, "show the last N events")

	// ---- pf ----
	var local int
	pf := &cobra.Command{
		Use: "pf [release] [port]", Aliases: []string{"f", "port-forward"}, GroupID: "act",
		Short: "Port-forward to one of the release's services",
		Args:  cobra.MaximumNArgs(2), ValidArgsFunction: relComp,
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			rel, c, err := a.relClient(ctx, relArg(args, 0))
			if err != nil {
				return err
			}
			want := 0
			if p := relArg(args, 1); p != "" {
				if want, err = strconv.Atoi(p); err != nil {
					return fmt.Errorf("port %q: %w", p, err)
				}
			}
			return a.portForward(ctx, c, rel, want, local)
		},
	}
	pf.Flags().IntVarP(&local, "local", "l", 0, "local port (default: service port; +8000 if below 1024)")

	// ---- restart ----
	restart := &cobra.Command{
		Use: "restart [release] [part]", Aliases: []string{"rs"}, GroupID: "act",
		Short: "Rollout-restart deployments/statefulsets you pick",
		Args:  cobra.MaximumNArgs(2), ValidArgsFunction: relComp,
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			rel, c, err := a.relClient(ctx, relArg(args, 0))
			if err != nil {
				return err
			}
			return a.restart(ctx, c, rel, relArg(args, 1))
		},
	}

	// ---- kill ----
	var force bool
	kill := &cobra.Command{
		Use: "kill [release] [part]", Aliases: []string{"k"}, GroupID: "act",
		Short: "Delete pods you pick (their controller recreates them)",
		Args:  cobra.MaximumNArgs(2), ValidArgsFunction: relComp,
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			rel, c, err := a.relClient(ctx, relArg(args, 0), relArg(args, 1))
			if err != nil {
				return err
			}
			return a.killPods(ctx, c, rel, relArg(args, 1), force)
		},
	}
	kill.Flags().BoolVar(&force, "force", false, "delete immediately (grace period 0)")

	root.AddCommand(rel, pods, logs, desc, ev, execCmd, pf, restart, kill)
}

// addCustom turns config `commands:` into subcommands (e.g. `reel rails <release>`).
func (a *app) addCustom(root *cobra.Command) {
	if len(a.cfg.Commands) == 0 {
		return
	}
	root.AddGroup(&cobra.Group{ID: "custom", Title: "Yours (from config):"})
	names := make([]string, 0, len(a.cfg.Commands))
	for n := range a.cfg.Commands {
		names = append(names, n)
	}
	sort.Strings(names)
	taken := map[string]bool{"help": true, "completion": true}
	for _, c := range root.Commands() {
		taken[c.Name()] = true
		for _, al := range c.Aliases {
			taken[al] = true
		}
	}
	for _, name := range names {
		if taken[name] {
			fmt.Fprintln(os.Stderr, ui.Dim(fmt.Sprintf("⚠️  config command %q skipped: reel already has a command or alias with that name", name)))
			continue
		}
		cc := a.cfg.Commands[name]
		short := cc.Description
		if short == "" {
			short = "exec " + strings.Join(cc.Command, " ")
		}
		var pick bool
		cmd := &cobra.Command{
			Use: name + " [release] [-- extra args...]", GroupID: "custom", Short: short,
			Args: cobra.ArbitraryArgs, ValidArgsFunction: a.completeRelease,
			RunE: func(cmd *cobra.Command, args []string) error {
				if len(cc.Command) == 0 {
					return fmt.Errorf("command %q has no `command:` in config", name)
				}
				ctx := cmd.Context()
				pos, extra := splitDash(cmd, args)
				rel, c, err := a.relClientQuiet(ctx, relArg(pos, 0))
				if err != nil {
					return err
				}
				var pod *corev1.Pod
				if pick {
					pod, err = a.pickPod(ctx, c, rel, cc.Component, true)
				} else {
					pod, err = a.firstRunning(ctx, c, rel, cc.Component)
				}
				if err != nil {
					return err
				}
				ctr := cc.Container
				if ctr == "" {
					if ctr = kube.DefaultContainer(pod); ctr == "" {
						ctr = pod.Spec.Containers[0].Name
					}
				}
				fmt.Fprintln(os.Stderr, ui.Dim(fmt.Sprintf("🎣 %s → %s/%s (%s)", name, c.Namespace, pod.Name, ctr)))
				return c.Exec(ctx, pod.Name, ctr, append(append([]string{}, cc.Command...), extra...), cc.TTY == nil || *cc.TTY)
			},
		}
		cmd.Flags().BoolVar(&pick, "pick", false, "pick the pod instead of using the first running one")
		root.AddCommand(cmd)
	}
}

// ---- helpers ----

// errNothing: neither a record nor a single labelled object for that name.
var errNothing = errors.New("nothing found")

// didYouMean adds a hint when what looked like a release name is close to a command.
func didYouMean(root *cobra.Command, word string, err error) error {
	if near := root.SuggestionsFor(word); len(near) > 0 {
		return fmt.Errorf("%w\n      did you mean the command `reel %s`?", err, strings.Join(near, "` or `reel "))
	}
	return err
}

// showRelease prints the release's state and every resource in it.
func (a *app) showRelease(ctx context.Context, arg, part string, wide bool) error {
	rel, c, err := a.relClient(ctx, arg, part)
	if err != nil {
		return err
	}
	tables, sc, err := a.scopedTables(ctx, c, rel, part)
	if err != nil {
		return err
	}
	tables = sc.dropFinishedRows(tables)
	if !wide && !a.everything {
		tables = hideIdleReplicaSets(tables)
	}
	if sc.record != nil {
		fmt.Fprintln(os.Stderr, releaseLine(sc.record)+"\n")
	}
	if len(tables) == 0 {
		if sc.owned == nil {
			return fmt.Errorf("%w for %q in %s/%s (looked for %s)", errNothing, strings.TrimSpace(rel+" "+part), c.Context, c.Namespace, strings.Join(a.cfg.SelectorsFor(rel), " or "))
		}
		return sc.noneErr("resources")
	}
	for i, t := range tables {
		if i > 0 {
			fmt.Println()
		}
		printTable(os.Stdout, t, wide, true)
	}
	sc.printHint()
	return nil
}

// colorCopy streams logs line by line with color, flushing whenever the
// input has nothing more buffered so `follow` stays live.
func colorCopy(r io.Reader) error {
	br := bufio.NewReaderSize(r, 64<<10)
	w := bufio.NewWriterSize(os.Stdout, 32<<10)
	defer func() { _ = w.Flush() }()
	for {
		line, err := br.ReadString('\n')
		if line != "" {
			_, _ = w.WriteString(ui.LogLine(strings.TrimRight(line, "\r\n")))
			_ = w.WriteByte('\n')
		}
		if br.Buffered() == 0 {
			_ = w.Flush()
		}
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

func (a *app) resources() ([]kube.Resource, error) {
	rs := append([]kube.Resource{}, kube.DefaultResources...)
	for _, s := range a.cfg.Resources {
		r, err := kube.ParseResource(s)
		if err != nil {
			return nil, err
		}
		rs = append(rs, r)
	}
	return rs, nil
}

// scopedTables fetches every resource type for a release and applies the scope.
func (a *app) scopedTables(ctx context.Context, c *kube.Client, rel, part string) ([]*kube.Table, *scope, error) {
	rs, err := a.resources()
	if err != nil {
		return nil, nil, err
	}
	sc := a.startScope(ctx, c, rel, part)
	tables, err := c.Tables(ctx, rs, a.cfg.SelectorsFor(rel))
	if err != nil {
		return nil, nil, err
	}
	owned, err := sc.wait()
	if err != nil {
		return nil, nil, err
	}
	if owned != nil {
		rs = withManifestTypes(rs, owned)
		tables = addUnlabelled(ctx, c, rs, tables, owned)
	}
	return kube.SortRows(sc.filterTables(tables)), sc, nil
}

// hideIdleReplicaSets drops old ReplicaSets scaled to 0 (rollout history noise).
func hideIdleReplicaSets(ts []*kube.Table) []*kube.Table {
	out := ts[:0]
	for _, t := range ts {
		if t.Resource.Obj == "replicaset" {
			col := -1
			for i, c := range t.Columns {
				if strings.EqualFold(c.Name, "desired") {
					col = i
				}
			}
			if col >= 0 {
				rows := t.Rows[:0:0]
				for _, r := range t.Rows {
					if col < len(r.Cells) && fmt.Sprint(r.Cells[col]) != "0" {
						rows = append(rows, r)
					}
				}
				if len(rows) == 0 {
					continue
				}
				t = &kube.Table{Resource: t.Resource, Columns: t.Columns, Rows: rows}
			}
		}
		out = append(out, t)
	}
	return out
}

// withManifestTypes appends the custom resource types the release's manifest contains
// (and reel doesn't already list), so CRDs appear without config.
func withManifestTypes(rs []kube.Resource, owned *release.Owned) []kube.Resource {
	known := map[string]bool{}
	for _, r := range rs {
		known[r.Group+"/"+r.Obj] = true
	}
	out := append([]kube.Resource{}, rs...)
	for _, r := range owned.CustomResources() {
		if !known[r.Group+"/"+r.Obj] {
			out = append(out, r)
		}
	}
	return out
}

// addUnlabelled fetches manifest objects the label selectors missed (not everything
// gets labelled) and merges them in, keeping rs order.
func addUnlabelled(ctx context.Context, c *kube.Client, rs []kube.Resource, tables []*kube.Table, owned *release.Owned) []*kube.Table {
	have := map[string]map[string]bool{}
	byRes := map[string]*kube.Table{}
	for _, t := range tables {
		byRes[t.Resource.Name] = t
		have[t.Resource.Name] = map[string]bool{}
		for _, row := range t.Rows {
			have[t.Resource.Name][kube.RowMeta(row).Name] = true
		}
	}
	missing := map[string][]string{}
	for _, r := range rs {
		for name := range owned.Names(r.Obj) {
			if !have[r.Name][name] {
				missing[r.Name] = append(missing[r.Name], name)
			}
		}
	}
	if len(missing) == 0 {
		return tables
	}
	for _, t := range c.ByName(ctx, rs, missing) {
		if cur := byRes[t.Resource.Name]; cur != nil {
			cur.Rows = append(cur.Rows, t.Rows...)
		} else {
			byRes[t.Resource.Name] = t
		}
	}
	var out []*kube.Table
	for _, r := range rs {
		if t := byRes[r.Name]; t != nil {
			out = append(out, t)
		}
	}
	return out
}

// relClient resolves the release and prints the 📍 line (stderr).
func (a *app) relClient(ctx context.Context, arg string, part ...string) (string, *kube.Client, error) {
	rel, c, err := a.relClientQuiet(ctx, arg)
	if err == nil {
		a.where(c, rel, strings.Join(part, ""))
	}
	return rel, c, err
}

func (a *app) relClientQuiet(ctx context.Context, arg string) (string, *kube.Client, error) {
	c, err := a.kube()
	if err != nil {
		return "", nil, err
	}
	rel, err := a.release(ctx, arg)
	return rel, c, err
}

func splitDash(cmd *cobra.Command, args []string) ([]string, []string) {
	if i := cmd.ArgsLenAtDash(); i >= 0 {
		return args[:i], args[i:]
	}
	return args, nil
}

func (a *app) pickPod(ctx context.Context, c *kube.Client, rel, comp string, runningOnly bool) (*corev1.Pod, error) {
	ps, sc, err := a.releasePods(ctx, c, rel, comp)
	if err != nil {
		return nil, err
	}
	if runningOnly {
		var r []corev1.Pod
		for _, p := range ps {
			if p.Status.Phase == corev1.PodRunning {
				r = append(r, p)
			}
		}
		ps = r
	}
	if len(ps) == 0 {
		return nil, sc.noneErr(map[bool]string{true: "running pods", false: "pods"}[runningOnly])
	}
	items := podItems(ps)
	i, err := ui.Pick("pod", items, "")
	if err != nil {
		return nil, err
	}
	return &ps[i], nil
}

func (a *app) killPods(ctx context.Context, c *kube.Client, rel, part string, force bool) error {
	ps, sc, err := a.releasePods(ctx, c, rel, part)
	if err != nil {
		return err
	}
	if len(ps) == 0 {
		return sc.noneErr("pods")
	}
	items := podItems(ps)
	idx, err := ui.PickMulti("kill", items)
	if err != nil {
		return err
	}
	for _, i := range idx {
		fmt.Println("  " + ps[i].Name)
	}
	how := ""
	if force {
		how = " (force, no grace period)"
	}
	if !ui.Confirm(fmt.Sprintf("💀 Delete %d pod(s) in %s/%s%s?", len(idx), c.Context, c.Namespace, how)) {
		return ui.ErrAborted
	}
	opts := metav1.DeleteOptions{}
	if force {
		zero := int64(0)
		opts.GracePeriodSeconds = &zero
	}
	for _, i := range idx {
		if err := c.CS.CoreV1().Pods(c.Namespace).Delete(ctx, ps[i].Name, opts); err != nil {
			return fmt.Errorf("%s: %w", ps[i].Name, err)
		}
		fmt.Println("💀 " + ui.Green("deleted ") + ps[i].Name)
	}
	return nil
}

func (a *app) firstRunning(ctx context.Context, c *kube.Client, rel, comp string) (*corev1.Pod, error) {
	ps, _, err := a.releasePods(ctx, c, rel, comp)
	if err != nil {
		return nil, err
	}
	for i := range ps {
		if ps[i].Status.Phase == corev1.PodRunning && ps[i].DeletionTimestamp == nil {
			return &ps[i], nil
		}
	}
	return nil, fmt.Errorf("no running pod for %q (component %q)", rel, comp)
}

// podItems formats pods for the pickers: name, ready, status, restarts, age.
func podItems(ps []corev1.Pod) []string {
	w, sw := 0, 0
	for i := range ps {
		w = max(w, len(ps[i].Name))
		sw = max(sw, len(kube.Status(&ps[i])))
	}
	items := make([]string, len(ps))
	for i := range ps {
		p := &ps[i]
		r, t := kube.Ready(p)
		items[i] = fmt.Sprintf("%-*s  %s  %s  %s  %s", w, p.Name, ui.Ready(r, t), ui.Pad(ui.Status(kube.Status(p)), kube.Status(p), sw),
			ui.Restarts(fmt.Sprintf("%3d restarts", kube.Restarts(p)), kube.Restarts(p)), ui.Dim(ui.Age(p.CreationTimestamp.Time)))
	}
	return items
}

// pickContainer: explicit > default-container annotation > only one > picker
// (the container named after the release, i.e. the app, is listed first).
func pickContainer(p *corev1.Pod, want, rel string) (string, error) {
	if want != "" {
		return want, nil
	}
	if d := kube.DefaultContainer(p); d != "" {
		return d, nil
	}
	names := make([]string, 0, len(p.Spec.Containers))
	for _, c := range p.Spec.Containers {
		if c.Name == rel {
			names = append([]string{c.Name}, names...)
		} else {
			names = append(names, c.Name)
		}
	}
	i, err := ui.Pick("container", names, "")
	if err != nil {
		return "", err
	}
	return names[i], nil
}

func printTable(w io.Writer, t *kube.Table, wide, prefix bool) {
	printTableMarked(w, t, wide, prefix, nil)
}

// printTableMarked is printTable that also flags rows for which marked(name) is true.
func printTableMarked(w io.Writer, t *kube.Table, wide, prefix bool, marked func(name string) bool) {
	var cols []int
	for i, c := range t.Columns {
		if wide || c.Priority == 0 {
			cols = append(cols, i)
		}
	}
	rows := make([][]string, 0, len(t.Rows)+1)
	head := make([]string, len(cols))
	for j, ci := range cols {
		head[j] = strings.ToUpper(t.Columns[ci].Name)
	}
	if prefix {
		head[0] = ui.Cyan(strings.ToUpper(t.Resource.Kind))
	}
	rows = append(rows, head)
	for _, r := range t.Rows {
		line := make([]string, len(cols))
		for j, ci := range cols {
			v := ""
			if ci < len(r.Cells) {
				v = fmt.Sprint(r.Cells[ci])
			}
			switch strings.ToLower(t.Columns[ci].Name) {
			case "status", "phase":
				v = ui.Status(v)
			case "ready":
				v = ui.ReadyCell(v)
			case "restarts":
				v = ui.RestartsCell(v)
			case "age", "last schedule", "duration":
				v = ui.Dim(v)
			case "name":
				if j == 0 {
					v = ui.Bold(v)
					if marked != nil && marked(fmt.Sprint(r.Cells[ci])) {
						v = ui.Yellow(ui.Bold(fmt.Sprint(r.Cells[ci]))) + " ✦"
					}
				}
			}
			line[j] = v
		}
		rows = append(rows, line)
	}
	ui.Table(w, rows)
}

// maxLogStreams bounds how many container log streams are open at once.
const maxLogStreams = 30

// checkFollowLimit refuses to follow more containers than maxLogStreams at once. Without
// following, the streams are simply queued, so any number is fine.
func checkFollowLimit(containers int, follow bool) error {
	if follow && containers > maxLogStreams {
		return fmt.Errorf("📛 that would follow %d containers at once (limit %d). Narrow it with a part (reel logs <release> <part> -a), or add --no-follow", containers, maxLogStreams)
	}
	return nil
}

func streamAll(ctx context.Context, c *kube.Client, ps []corev1.Pod, only string, base corev1.PodLogOptions) error {
	if len(ps) == 0 {
		return fmt.Errorf("📭 no pods")
	}
	type target struct{ pod, ctr string }
	var ts []target
	for _, p := range ps {
		for _, ct := range p.Spec.Containers {
			if only == "" || ct.Name == only {
				ts = append(ts, target{p.Name, ct.Name})
			}
		}
	}
	if len(ts) == 0 {
		return fmt.Errorf("📭 no container named %q in those pods", only)
	}
	if err := checkFollowLimit(len(ts), base.Follow); err != nil {
		return err
	}

	var mu sync.Mutex
	var wg sync.WaitGroup
	sem := make(chan struct{}, maxLogStreams) // only ever blocks for --no-follow on very large releases
	out := bufio.NewWriterSize(os.Stdout, 64<<10)
	flush := func() { mu.Lock(); _ = out.Flush(); mu.Unlock() }
	defer flush()
	go func() { // keep follow output snappy
		for {
			select {
			case <-ctx.Done():
				return
			case <-time.After(100 * time.Millisecond):
				flush()
			}
		}
	}()
	for _, t := range ts {
		opts := base
		opts.Container = t.ctr
		prefix := ui.Hashed(t.pod+"/"+t.ctr) + " "
		sem <- struct{}{}
		wg.Add(1)
		go func(pod string) {
			defer func() { <-sem; wg.Done() }()
			rc, err := c.CS.CoreV1().Pods(c.Namespace).GetLogs(pod, &opts).Stream(ctx)
			if err != nil {
				mu.Lock()
				_, _ = fmt.Fprintln(out, prefix+ui.Dim(err.Error()))
				mu.Unlock()
				return
			}
			defer func() { _ = rc.Close() }()
			sc := bufio.NewScanner(rc)
			sc.Buffer(make([]byte, 64<<10), 4<<20)
			for sc.Scan() {
				mu.Lock()
				_, _ = out.WriteString(prefix)
				if ui.Color {
					_, _ = out.WriteString(ui.LogLine(sc.Text()))
				} else {
					_, _ = out.Write(sc.Bytes())
				}
				_ = out.WriteByte('\n')
				mu.Unlock()
			}
		}(t.pod)
	}
	wg.Wait()
	return nil
}

func eventTime(e *corev1.Event) time.Time {
	switch {
	case !e.EventTime.IsZero():
		return e.EventTime.Time
	case !e.LastTimestamp.IsZero():
		return e.LastTimestamp.Time
	case !e.FirstTimestamp.IsZero():
		return e.FirstTimestamp.Time
	}
	return e.CreationTimestamp.Time
}

func printEvents(evs []corev1.Event, limit int) {
	sort.Slice(evs, func(i, j int) bool { return eventTime(&evs[i]).Before(eventTime(&evs[j])) })
	if limit > 0 && len(evs) > limit {
		evs = evs[len(evs)-limit:]
	}
	if len(evs) == 0 {
		fmt.Println("📭 no events")
		return
	}
	rows := [][]string{{"AGE", "TYPE", "REASON", "OBJECT", "COUNT", "MESSAGE"}}
	for i := range evs {
		e := &evs[i]
		cnt := e.Count
		if e.Series != nil {
			cnt = e.Series.Count
		}
		obj := ui.Dim(strings.ToLower(e.InvolvedObject.Kind)+"/") + e.InvolvedObject.Name
		count := strconv.Itoa(int(max(cnt, 1)))
		if cnt > 1 {
			count = ui.Yellow(count) // repeating: worth a look
		}
		msg := strings.ReplaceAll(strings.TrimSpace(e.Message), "\n", " ")
		reason := ui.Bold(e.Reason)
		if e.Type == corev1.EventTypeWarning {
			reason, msg = ui.Red(ui.Bold(e.Reason)), ui.Yellow(msg)
		} else {
			msg = ui.Dim(msg) // Normal events are background noise; warnings stand out
		}
		rows = append(rows, []string{ui.Dim(ui.Age(eventTime(e))), ui.Status(e.Type), reason, obj, count, msg})
	}
	ui.Table(os.Stdout, rows)
}

func describePod(ctx context.Context, c *kube.Client, p *corev1.Pod) error {
	evCh := make(chan []corev1.Event, 1)
	go func() {
		l, err := c.CS.CoreV1().Events(c.Namespace).List(ctx, metav1.ListOptions{FieldSelector: "involvedObject.name=" + p.Name})
		if err != nil {
			evCh <- nil
			return
		}
		evCh <- l.Items
	}()

	r, t := kube.Ready(p)
	fmt.Printf("🔍 %s %s  %s\n", ui.Bold("Pod:"), p.Name, ui.Dim("(-e for the full kubectl-style describe)"))
	fmt.Printf("%s %s   %s %d/%d   %s %d   %s %s\n", ui.Bold("Status:"), ui.Status(kube.Status(p)),
		ui.Bold("Ready:"), r, t, ui.Bold("Restarts:"), kube.Restarts(p), ui.Bold("Age:"), ui.Age(p.CreationTimestamp.Time))
	fmt.Printf("%s %s   %s %s   %s %s\n", ui.Bold("Node:"), p.Spec.NodeName, ui.Bold("IP:"), p.Status.PodIP, ui.Bold("QoS:"), p.Status.QOSClass)
	if p.Status.Message != "" {
		fmt.Printf("%s %s\n", ui.Bold("Message:"), p.Status.Message)
	}

	statuses := map[string]corev1.ContainerStatus{}
	for _, s := range append(p.Status.InitContainerStatuses, p.Status.ContainerStatuses...) {
		statuses[s.Name] = s
	}
	fmt.Printf("\n%s\n", ui.Bold("📦 Containers"))
	rows := [][]string{{"CONTAINER", "READY", "RESTARTS", "STATE", "LAST TERMINATION", "IMAGE", "REQ CPU/MEM", "LIM CPU/MEM"}}
	add := func(prefix string, cs []corev1.Container) {
		for _, ct := range cs {
			s := statuses[ct.Name]
			state := "-"
			switch {
			case s.State.Running != nil:
				state = ui.Green("running") + " " + ui.Age(s.State.Running.StartedAt.Time)
			case s.State.Waiting != nil:
				state = ui.Status(s.State.Waiting.Reason)
			case s.State.Terminated != nil:
				state = ui.Status(s.State.Terminated.Reason) + fmt.Sprintf(" (exit %d)", s.State.Terminated.ExitCode)
			}
			last := "-"
			if lt := s.LastTerminationState.Terminated; lt != nil {
				last = fmt.Sprintf("%s exit %d, %s ago", ui.Status(lt.Reason), lt.ExitCode, ui.Age(lt.FinishedAt.Time))
			}
			rq, lm := ct.Resources.Requests, ct.Resources.Limits
			rows = append(rows, []string{prefix + ct.Name, strconv.FormatBool(s.Ready), strconv.Itoa(int(s.RestartCount)), state, last, ct.Image,
				rq.Cpu().String() + "/" + rq.Memory().String(), lm.Cpu().String() + "/" + lm.Memory().String()})
		}
	}
	add("init:", p.Spec.InitContainers)
	add("", p.Spec.Containers)
	ui.Table(os.Stdout, rows)

	var bad []string
	for _, cd := range p.Status.Conditions {
		if cd.Status != corev1.ConditionTrue {
			bad = append(bad, fmt.Sprintf("%s=%s %s", cd.Type, cd.Status, cd.Message))
		}
	}
	if len(bad) > 0 {
		fmt.Printf("\n%s\n  %s\n", ui.Bold("⚠️  Conditions not met"), strings.Join(bad, "\n  "))
	}
	fmt.Printf("\n%s\n", ui.Bold("📋 Events"))
	printEvents(<-evCh, 20)
	return nil
}

func (a *app) portForward(ctx context.Context, c *kube.Client, rel string, want, local int) error {
	sc := a.startScope(ctx, c, rel, "")
	if _, err := sc.wait(); err != nil {
		return err
	}
	var svcs []corev1.Service
	seen := map[types.UID]bool{}
	for _, s := range a.cfg.SelectorsFor(rel) {
		l, err := c.CS.CoreV1().Services(c.Namespace).List(ctx, metav1.ListOptions{LabelSelector: s})
		if err != nil {
			return err
		}
		for _, sv := range l.Items {
			if !seen[sv.UID] && len(sv.Spec.Selector) > 0 {
				seen[sv.UID] = true
				svcs = append(svcs, sv)
			}
		}
	}
	{
		objs := make([]obj, len(svcs))
		for i := range svcs {
			objs[i] = obj{"service", &svcs[i].ObjectMeta}
		}
		keep := sc.filter(objs)
		kept := svcs[:0]
		for i, sv := range svcs {
			if keep[i] {
				kept = append(kept, sv)
			}
		}
		svcs = kept
	}
	sort.Slice(svcs, func(i, j int) bool { return svcs[i].Name < svcs[j].Name })
	type choice struct {
		svc  *corev1.Service
		port corev1.ServicePort
	}
	var choices []choice
	var items []string
	for i := range svcs {
		for _, p := range svcs[i].Spec.Ports {
			if want != 0 && int(p.Port) != want {
				continue
			}
			choices = append(choices, choice{&svcs[i], p})
			items = append(items, fmt.Sprintf("%s  %d/%s %s", svcs[i].Name, p.Port, p.Protocol, p.Name))
		}
	}
	if len(choices) == 0 {
		return fmt.Errorf("no service ports for %q", rel)
	}
	i, err := ui.Pick("service port", items, "")
	if err != nil {
		return err
	}
	ch := choices[i]

	pl, err := c.CS.CoreV1().Pods(c.Namespace).List(ctx, metav1.ListOptions{LabelSelector: labels.SelectorFromSet(ch.svc.Spec.Selector).String()})
	if err != nil {
		return err
	}
	var pod *corev1.Pod
	for i := range pl.Items {
		if r, t := kube.Ready(&pl.Items[i]); pl.Items[i].Status.Phase == corev1.PodRunning && r == t {
			pod = &pl.Items[i]
			break
		}
	}
	if pod == nil {
		return fmt.Errorf("no ready pod behind service %s", ch.svc.Name)
	}
	target := ch.port.TargetPort.IntValue()
	if name := ch.port.TargetPort.StrVal; name != "" {
		for _, ct := range pod.Spec.Containers {
			for _, cp := range ct.Ports {
				if cp.Name == name {
					target = int(cp.ContainerPort)
				}
			}
		}
	}
	if target == 0 {
		target = int(ch.port.Port)
	}
	if local == 0 {
		local = int(ch.port.Port)
		if local < 1024 { // privileged locally; 443 -> 8443, 80 -> 8080
			local += 8000
		}
	}
	fmt.Fprintln(os.Stderr, ui.Cyan(fmt.Sprintf("🔌 localhost:%d → svc/%s:%d (pod %s:%d)  Ctrl-C to stop", local, ch.svc.Name, ch.port.Port, pod.Name, target)))
	return c.PortForward(pod.Name, local, target)
}

func (a *app) restart(ctx context.Context, c *kube.Client, rel, part string) error {
	sc := a.startScope(ctx, c, rel, part)
	if _, err := sc.wait(); err != nil {
		return err
	}
	type target struct {
		kind, name string
		meta       metav1.ObjectMeta
	}
	var ts []target
	seen := map[string]bool{}
	for _, s := range a.cfg.SelectorsFor(rel) {
		dl, err := c.CS.AppsV1().Deployments(c.Namespace).List(ctx, metav1.ListOptions{LabelSelector: s})
		if err != nil {
			return err
		}
		sl, err := c.CS.AppsV1().StatefulSets(c.Namespace).List(ctx, metav1.ListOptions{LabelSelector: s})
		if err != nil {
			return err
		}
		for _, d := range dl.Items {
			if !seen["deploy/"+d.Name] {
				seen["deploy/"+d.Name] = true
				ts = append(ts, target{"deploy", d.Name, d.ObjectMeta})
			}
		}
		for _, d := range sl.Items {
			if !seen["sts/"+d.Name] {
				seen["sts/"+d.Name] = true
				ts = append(ts, target{"sts", d.Name, d.ObjectMeta})
			}
		}
	}
	{
		objs := make([]obj, len(ts))
		for i := range ts {
			objs[i] = obj{map[string]string{"deploy": "deployment", "sts": "statefulset"}[ts[i].kind], &ts[i].meta}
		}
		keep := sc.filter(objs)
		kept := ts[:0]
		for i, t := range ts {
			if keep[i] {
				kept = append(kept, t)
			}
		}
		ts = kept
	}
	sort.Slice(ts, func(i, j int) bool { return ts[i].kind+"/"+ts[i].name < ts[j].kind+"/"+ts[j].name })
	items := make([]string, len(ts))
	for i, t := range ts {
		items[i] = t.kind + "/" + t.name
	}
	idx, err := ui.PickMulti("restart", items)
	if err != nil {
		return err
	}
	for _, i := range idx {
		fmt.Println("  " + items[i])
	}
	if !ui.Confirm(fmt.Sprintf("🔄 Restart %d workload(s) in %s/%s?", len(idx), c.Context, c.Namespace)) {
		return ui.ErrAborted
	}
	patch := []byte(fmt.Sprintf(`{"spec":{"template":{"metadata":{"annotations":{"kubectl.kubernetes.io/restartedAt":%q}}}}}`, time.Now().Format(time.RFC3339)))
	for _, i := range idx {
		t := ts[i]
		var err error
		if t.kind == "deploy" {
			_, err = c.CS.AppsV1().Deployments(c.Namespace).Patch(ctx, t.name, types.StrategicMergePatchType, patch, metav1.PatchOptions{})
		} else {
			_, err = c.CS.AppsV1().StatefulSets(c.Namespace).Patch(ctx, t.name, types.StrategicMergePatchType, patch, metav1.PatchOptions{})
		}
		if err != nil {
			return fmt.Errorf("%s: %w", items[i], err)
		}
		fmt.Println("🔄 " + ui.Green("restarted ") + items[i])
	}
	return nil
}

// paintFrame redraws a watch frame in place: home the cursor, erase each line's
// tail, then erase below. Unlike clearing the screen (which many terminals push
// into scrollback, so frames pile up) this overwrites and does not flicker.
func paintFrame(b []byte) {
	lines := strings.Split(strings.TrimRight(string(b), "\n"), "\n")
	var o strings.Builder
	o.WriteString("\x1b[H")
	for _, l := range lines {
		o.WriteString(l + "\x1b[K\n")
	}
	o.WriteString("\x1b[J")
	_, _ = os.Stdout.WriteString(o.String())
}

// podSigs fingerprints each pod by READY, STATUS and restart count (not AGE or
// the "(5m ago)" suffix, which change every frame) and returns the pods that are
// new or differ from the previous frame. The first frame flags nothing.
func podSigs(t *kube.Table, prev map[string]string) (sigs map[string]string, changed map[string]bool) {
	idx := map[string]int{}
	for i, c := range t.Columns {
		idx[strings.ToLower(c.Name)] = i
	}
	cell := func(r metav1.TableRow, name string) string {
		if i, ok := idx[name]; ok && i < len(r.Cells) {
			return fmt.Sprint(r.Cells[i])
		}
		return ""
	}
	sigs, changed = map[string]string{}, map[string]bool{}
	for _, r := range t.Rows {
		n := cell(r, "name")
		restarts, _, _ := strings.Cut(cell(r, "restarts"), " ")
		sigs[n] = cell(r, "ready") + "|" + cell(r, "status") + "|" + restarts
		if prev != nil && prev[n] != sigs[n] {
			changed[n] = true
		}
	}
	return sigs, changed
}

// addUsageColumns inserts CPU and MEM after AGE, like `kubectl top`'s units:
// millicores and MiB. Pods without a metrics sample show "-".
func addUsageColumns(t *kube.Table, usage map[string]kube.Usage) {
	at := len(t.Columns)
	nameAt := 0
	for i, c := range t.Columns {
		switch strings.ToLower(c.Name) {
		case "age":
			at = i + 1
		case "name":
			nameAt = i
		}
	}
	ins := func(cells []interface{}, a, b string) []interface{} {
		out := make([]interface{}, 0, len(cells)+2)
		out = append(out, cells[:min(at, len(cells))]...)
		out = append(out, a, b)
		return append(out, cells[min(at, len(cells)):]...)
	}
	t.Columns = append(t.Columns[:at:at], append([]metav1.TableColumnDefinition{{Name: "CPU"}, {Name: "MEM"}}, t.Columns[at:]...)...)
	for i := range t.Rows {
		cpu, mem := "-", "-"
		if nameAt < len(t.Rows[i].Cells) {
			if u, ok := usage[fmt.Sprint(t.Rows[i].Cells[nameAt])]; ok {
				cpu, mem = fmt.Sprintf("%dm", u.MilliCPU), fmt.Sprintf("%dMi", u.Mem>>20)
			}
		}
		t.Rows[i].Cells = ins(t.Rows[i].Cells, cpu, mem)
	}
}
