// Package cli wires reel's commands.
package cli

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/bhat-ganesh/reel/internal/config"
	"github.com/bhat-ganesh/reel/internal/kube"
	"github.com/bhat-ganesh/reel/internal/release"
	"github.com/bhat-ganesh/reel/internal/ui"
)

type app struct {
	cfg        *config.Config
	context    string
	namespace  string
	everything bool
	colorMode  string
	finished   bool
	client     *kube.Client
	sources    []release.Source
}

// Execute runs reel.
func Execute(version string) int {
	cfg, err := config.Load()
	if err != nil {
		fmt.Fprintln(os.Stderr, "reel: config:", err)
		return 1
	}
	a := &app{cfg: cfg, sources: release.Sources(cfg.Selectors)}

	root := &cobra.Command{
		Use:   "reel [release] [part]",
		Short: "🎣 Reel in a release: its resources, logs, shells, history and rollbacks, fast.",
		Long: `🎣 reel in a release: everything it owns, fast, even in huge namespaces.

  reel my-app          what's in it, and how it's doing
  reel logs my-app     then any command below, on that release

<release> can be a name, "." (fuzzy-match your current git branch), or left out
of any command for a fuzzy picker. Narrow to one part with [part]: "reel logs
my-app worker" → my-app-worker, or a component label.

Finished job runs are hidden (--finished shows them), and so are leftovers of
old revisions (-e shows those too).

Cluster/namespace: -C and -n on any command; otherwise $REEL_CONTEXT and
$REEL_NAMESPACE, then config, then your kubeconfig's current ones.`,
		Version:       version,
		SilenceUsage:  true,
		SilenceErrors: true,
		CompletionOptions: cobra.CompletionOptions{
			HiddenDefaultCmd: true,
		},
	}
	root.PersistentFlags().StringVarP(&a.context, "context", "C", firstNonEmpty(os.Getenv("REEL_CONTEXT"), cfg.Context), "kube context (default: your kubeconfig's current context)")
	root.PersistentFlags().StringVarP(&a.namespace, "namespace", "n", firstNonEmpty(os.Getenv("REEL_NAMESPACE"), cfg.Namespace), "namespace (default: the current context's namespace)")
	root.PersistentFlags().BoolVar(&a.finished, "finished", false, "include finished cronjob/job runs (Completed pods, complete Jobs)")
	root.PersistentFlags().BoolVarP(&a.everything, "everything", "e", false, "everything: finished runs plus leftovers that still carry the release's labels")

	root.PersistentFlags().StringVar(&a.colorMode, "color", "auto", "color output: auto, always or never (always keeps color through pipes)")
	_ = root.RegisterFlagCompletionFunc("color", cobra.FixedCompletions([]string{"auto", "always", "never"}, cobra.ShellCompDirectiveNoFileComp))
	root.PersistentPreRunE = func(*cobra.Command, []string) error { return ui.SetColor(a.colorMode) }

	styleHelp(root) // colored help/usage, aliases shown next to command names

	cobra.EnableCommandSorting = false // keep the order below, it's by how often you need them
	root.SuggestionsMinimumDistance = 2
	root.AddGroup(&cobra.Group{ID: "look", Title: "Look:"}, &cobra.Group{ID: "act", Title: "Act (asks first where it changes things):"}, &cobra.Group{ID: "revs", Title: "What changed:"})
	a.addList(root)
	a.addCommands(root)
	a.addRevisions(root)
	a.addCustom(root)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	go func() { <-ctx.Done(); stop() }() // first Ctrl-C cancels cleanly; a second one force-quits
	root.SetVersionTemplate("🎣 reel version {{.Version}}\n")
	if err := root.ExecuteContext(ctx); err != nil {
		if err == ui.ErrAborted || ctx.Err() != nil {
			return 130
		}
		fmt.Fprintln(os.Stderr, ui.Red("reel:"), err)
		return 1
	}
	return 0
}

func firstNonEmpty(s ...string) string {
	for _, v := range s {
		if v != "" {
			return v
		}
	}
	return ""
}

func (a *app) kube() (*kube.Client, error) {
	if a.client == nil {
		c, err := kube.New(a.context, a.namespace)
		if err != nil {
			return nil, err
		}
		a.client = c
	}
	return a.client, nil
}

// release resolves a release argument: a name, "." (current git branch), or "" (picker).
func (a *app) release(ctx context.Context, arg string) (string, error) {
	if arg != "" && arg != "." {
		return arg, nil
	}
	c, err := a.kube()
	if err != nil {
		return "", err
	}
	rels, err := a.list(ctx, c, false)
	if err != nil {
		return "", err
	}
	writeReleaseCache(c, rels)
	items := make([]string, len(rels))
	for i, r := range rels {
		items[i] = r.Name
	}
	query := ""
	if arg == "." {
		slug := gitBranchSlug()
		if slug == "" {
			return "", fmt.Errorf(`"." needs a git repo with a checked-out branch`)
		}
		// release names often embed a truncated branch slug: try the longest prefix that matches
		query = slug
		for n := len(slug); n >= 6; n-- {
			if hasSubstr(items, strings.Trim(slug[:n], "-")) {
				query = strings.Trim(slug[:n], "-")
				break
			}
		}
	}
	i, err := ui.Pick("release", items, query)
	if err != nil {
		return "", err
	}
	return rels[i].Name, nil
}

func hasSubstr(items []string, s string) bool {
	for _, it := range items {
		if strings.Contains(it, s) {
			return true
		}
	}
	return false
}

func relArg(args []string, i int) string {
	if len(args) > i {
		return args[i]
	}
	return ""
}

var slugRe = regexp.MustCompile(`[^a-z0-9]+`)

// gitBranchSlug reads .git/HEAD directly (no git subprocess) and slugifies it
// the way review-env tooling usually does.
func gitBranchSlug() string {
	dir, _ := os.Getwd()
	for {
		head := filepath.Join(dir, ".git", "HEAD")
		if fi, err := os.Stat(filepath.Join(dir, ".git")); err == nil && !fi.IsDir() {
			// worktree: ".git" is a file pointing at the real gitdir
			if b, err := os.ReadFile(filepath.Join(dir, ".git")); err == nil {
				head = filepath.Join(strings.TrimSpace(strings.TrimPrefix(string(b), "gitdir:")), "HEAD")
			}
		}
		if b, err := os.ReadFile(head); err == nil {
			ref := strings.TrimSpace(string(b))
			if !strings.HasPrefix(ref, "ref: refs/heads/") {
				return ""
			}
			s := slugRe.ReplaceAllString(strings.ToLower(strings.TrimPrefix(ref, "ref: refs/heads/")), "-")
			return strings.Trim(s, "-")
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return ""
		}
		dir = parent
	}
}

// ---- release-name cache, used only for shell completion ----

func cacheFile(c *kube.Client) string {
	return filepath.Join(kube.CacheDir(), "releases", slugRe.ReplaceAllString(c.Context+"_"+c.Namespace, "_"))
}

func writeReleaseCache(c *kube.Client, rels []release.Summary) {
	var b strings.Builder
	for _, r := range rels {
		b.WriteString(r.Name + "\n")
	}
	f := cacheFile(c)
	_ = os.MkdirAll(filepath.Dir(f), 0o700)
	_ = os.WriteFile(f, []byte(b.String()), 0o600)
}

func (a *app) completeRelease(cmd *cobra.Command, args []string, _ string) ([]string, cobra.ShellCompDirective) {
	if len(args) > 0 {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}
	// flags are parsed before completion runs, so --context/-n are honoured
	c, err := a.kube()
	if err != nil {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}
	f := cacheFile(c)
	if fi, err := os.Stat(f); err == nil && time.Since(fi.ModTime()) < 2*time.Minute {
		if b, err := os.ReadFile(f); err == nil {
			return strings.Fields(string(b)), cobra.ShellCompDirectiveNoFileComp
		}
	}
	rels, _, err := release.List(cmd.Context(), c, a.sources, false)
	if err != nil {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}
	writeReleaseCache(c, rels)
	out := make([]string, len(rels))
	for i, r := range rels {
		out[i] = r.Name
	}
	return out, cobra.ShellCompDirectiveNoFileComp
}

func (a *app) forgetReleaseCache() {
	if a.client != nil {
		_ = os.Remove(cacheFile(a.client))
	}
}
