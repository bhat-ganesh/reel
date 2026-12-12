package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/bhat-ganesh/reel/internal/kube"
	"github.com/bhat-ganesh/reel/internal/release"
	"github.com/bhat-ganesh/reel/internal/ui"
)

// scope decides which labelled objects to show for `reel <cmd> <release> [part]`.
//
//   - default: things NAMED like the target (the release, or "<release>-<part>"),
//     plus what they create (rs/pods, cronjob jobs, sts pvcs). An umbrella release
//     like "api" shows deploy/api and its pods, not api-worker or 30 cronjobs.
//   - [part]: "<release>-<part>", the part's own name, or the component label.
//   - -e/--everything: the whole release (manifest-owned) plus anything carrying
//     its labels (leftovers from old revisions).
//
// Ownership comes from the release's Helm manifest, loaded in parallel with the
// label queries, so this adds no round trip. If nothing is named like the
// release, reel falls back to the whole release and says so.
type scope struct {
	rel, part, compLabel string
	all                  bool

	done  chan struct{}
	owned *release.Owned
	err   error

	fellBack bool
	others   map[string]int // other parts of the release we hid: root -> objects
}

func (a *app) startScope(ctx context.Context, c *kube.Client, rel, part string) *scope {
	s := &scope{rel: rel, part: part, compLabel: a.cfg.ComponentLabel, all: a.everything, done: make(chan struct{}), others: map[string]int{}}
	go func() {
		defer close(s.done)
		r, err := release.Latest(ctx, c, rel)
		if err != nil {
			if apierrors.IsNotFound(err) || errors.Is(err, release.ErrNotFound) {
				fmt.Fprintln(os.Stderr, ui.Dim(fmt.Sprintf("note: %q isn't a Helm release here, matching by labels", rel)))
				return
			}
			s.err = err
			return
		}
		s.owned = release.NewOwned(r)
	}()
	return s
}

func (s *scope) wait() (*release.Owned, error) { <-s.done; return s.owned, s.err }

type obj struct {
	kind string
	meta *metav1.ObjectMeta
}

// filter returns which objects to keep. Call after wait().
func (s *scope) filter(objs []obj) []bool {
	keep := make([]bool, len(objs))
	if s.owned == nil { // not a Helm release: label matches (+ component) only
		for i, o := range objs {
			keep[i] = s.part == "" || o.meta.Labels[s.compLabel] == s.part
		}
		return keep
	}
	roots := make([]string, len(objs))
	owned := make([]bool, len(objs))
	found := false
	for i, o := range objs {
		roots[i], owned[i] = s.owned.Root(o.kind, o.meta.Name, o.meta.Labels, o.meta.OwnerReferences)
		switch {
		case s.all:
			keep[i] = s.part == "" || s.matches(roots[i], o.meta.Labels)
		case owned[i]:
			keep[i] = s.matches(roots[i], o.meta.Labels)
		}
		found = found || keep[i]
	}
	if !found && s.part == "" && !s.all { // chart doesn't name things after the release
		s.fellBack = true
		copy(keep, owned)
		return keep
	}
	for i := range objs {
		if owned[i] && !keep[i] {
			s.others[roots[i]]++
		}
	}
	return keep
}

func (s *scope) matches(root string, labels map[string]string) bool {
	if s.part == "" {
		return root == s.rel
	}
	return root == s.rel+"-"+s.part || root == s.part || labels[s.compLabel] == s.part
}

func (s *scope) filterTables(ts []*kube.Table) []*kube.Table {
	var objs []obj
	metas := make([][]metav1.ObjectMeta, len(ts))
	for ti, t := range ts {
		metas[ti] = make([]metav1.ObjectMeta, len(t.Rows))
		for ri, row := range t.Rows {
			metas[ti][ri] = kube.RowMeta(row)
			objs = append(objs, obj{t.Resource.Obj, &metas[ti][ri]})
		}
	}
	keep := s.filter(objs)
	var out []*kube.Table
	i := 0
	for _, t := range ts {
		rows := t.Rows[:0:0]
		for _, row := range t.Rows {
			if keep[i] {
				rows = append(rows, row)
			}
			i++
		}
		if len(rows) > 0 {
			out = append(out, &kube.Table{Resource: t.Resource, Columns: t.Columns, Rows: rows})
		}
	}
	return out
}

func (s *scope) filterPods(ps []corev1.Pod) []corev1.Pod {
	objs := make([]obj, len(ps))
	for i := range ps {
		objs[i] = obj{"pod", &ps[i].ObjectMeta}
	}
	keep := s.filter(objs)
	var out []corev1.Pod
	for i, p := range ps {
		if keep[i] {
			out = append(out, p)
		}
	}
	return out
}

// parts lists the other parts of the release that were hidden.
func (s *scope) parts() []string {
	var parts []string
	for root := range s.others {
		parts = append(parts, strings.TrimPrefix(root, s.rel+"-"))
	}
	sort.Strings(parts)
	return parts
}

func (s *scope) printHint() {
	msg := ""
	switch {
	case s.fellBack:
		msg = fmt.Sprintf("nothing is named %q, so this is the whole release", s.rel)
	case len(s.others) > 0:
		parts, more := s.parts(), ""
		if len(parts) > 8 {
			more = fmt.Sprintf(" +%d more", len(parts)-8)
			parts = parts[:8]
		}
		msg = fmt.Sprintf("also in this release: %s%s\n   → add a part (reel <cmd> %s %s) or use -e for everything", strings.Join(parts, ", "), more, s.rel, parts[0])
	default:
		return
	}
	fmt.Fprintln(os.Stderr, "\n"+ui.Dim("➕ "+msg))
}

// noneErr explains an empty result.
func (s *scope) noneErr(what string) error {
	if s.part != "" && len(s.others) > 0 {
		return fmt.Errorf("no %s for part %q of %s. Parts: %s", what, s.part, s.rel, strings.Join(s.parts(), ", "))
	}
	return fmt.Errorf("no %s for %q", what, s.rel+map[bool]string{true: " " + s.part, false: ""}[s.part != ""])
}

// releasePods lists the pods in scope (release [part]).
func (a *app) releasePods(ctx context.Context, c *kube.Client, rel, part string) ([]corev1.Pod, *scope, error) {
	sc := a.startScope(ctx, c, rel, part)
	ps, err := c.Pods(ctx, a.cfg.SelectorsFor(rel, ""))
	if err != nil {
		return nil, nil, err
	}
	if _, err := sc.wait(); err != nil {
		return nil, nil, err
	}
	return sc.filterPods(ps), sc, nil
}

func (a *app) where(c *kube.Client, rel, part string) {
	target := ui.Bold(rel)
	if part != "" {
		target += ui.Dim(" › ") + ui.Bold(part)
	}
	mode := ""
	if a.everything {
		mode = ui.Yellow("  (everything)")
	}
	fmt.Fprintln(os.Stderr, "📍 "+ui.Cyan(c.Context)+ui.Dim(" › ")+ui.Magenta(c.Namespace)+ui.Dim(" › ")+target+mode)
}
