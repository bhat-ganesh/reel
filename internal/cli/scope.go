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
//   - default: everything the release owns (its recorded manifest + what those objects
//     create: rs/pods, cronjob jobs, sts pvcs), minus finished cronjob runs.
//     Leftovers from old revisions that still carry the labels are excluded.
//   - [part]: narrow to "<release>-<part>", the part's own name, or a component label.
//   - --finished: include Completed pods / complete Jobs.
//   - -e/--everything: all of the above plus labelled leftovers.
//
// Ownership comes from the manifest, loaded in parallel with the label queries. With no
// record of the release (see package release), its labels alone decide.
type scope struct {
	rel, part     string
	compLabels    []string
	all, finished bool
	hiddenDone    int // finished pods/jobs hidden

	done   chan struct{}
	record *release.Release // nil: no record, labels only
	owned  *release.Owned
	err    error

	others map[string]int // parts not matching [part]: root -> objects
}

func (a *app) startScope(ctx context.Context, c *kube.Client, rel, part string) *scope {
	s := &scope{rel: rel, part: part, compLabels: a.cfg.ComponentLabels(), all: a.everything, finished: a.finished || a.everything, done: make(chan struct{}), others: map[string]int{}}
	go func() {
		defer close(s.done)
		r, err := release.Current(ctx, c, a.sources, rel)
		switch {
		case errors.Is(err, release.ErrNotFound):
			return
		case apierrors.IsForbidden(err):
			fmt.Fprintln(os.Stderr, ui.Dim("ℹ️  you can't read release records here, going by labels only"))
			return
		case err != nil:
			s.err = err
			return
		}
		s.record, s.owned = r, release.NewOwned(r)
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
	if s.owned == nil { // no record: label matches (+ component) only
		for i, o := range objs {
			keep[i] = s.part == "" || s.hasComponent(o.meta.Labels)
		}
		return keep
	}
	roots := make([]string, len(objs))
	owned := make([]bool, len(objs))
	for i, o := range objs {
		roots[i], owned[i] = s.owned.Root(o.kind, o.meta.Name, o.meta.Labels, o.meta.OwnerReferences)
		switch {
		case s.all:
			keep[i] = s.part == "" || s.matches(roots[i], o.meta.Labels)
		case owned[i]:
			keep[i] = s.matches(roots[i], o.meta.Labels)
		}
	}
	for i := range objs {
		if owned[i] && !keep[i] {
			s.others[roots[i]]++
		}
	}
	return keep
}

// hasComponent: does any component label key on the object equal the requested part?
func (s *scope) hasComponent(labels map[string]string) bool {
	for _, k := range s.compLabels {
		if labels[k] == s.part {
			return true
		}
	}
	return false
}

func (s *scope) matches(root string, labels map[string]string) bool {
	if s.part == "" {
		return true
	}
	return root == s.rel+"-"+s.part || root == s.part || s.hasComponent(labels)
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
	if s.hiddenDone > 0 {
		fmt.Fprintln(os.Stderr, "\n"+ui.Dim(fmt.Sprintf("➕ %d finished (cronjob/job runs) hidden, --finished to show", s.hiddenDone)))
	}
}

// done reports a finished pod (Succeeded) or Job (complete).
func podDone(p *corev1.Pod) bool { return p.Status.Phase == corev1.PodSucceeded }

func (s *scope) dropFinishedPods(ps []corev1.Pod) []corev1.Pod {
	if s.finished {
		return ps
	}
	out := ps[:0]
	for i := range ps {
		if podDone(&ps[i]) {
			s.hiddenDone++
			continue
		}
		out = append(out, ps[i])
	}
	return out
}

// dropFinishedRows hides Completed pods and complete Jobs in server tables.
func (s *scope) dropFinishedRows(ts []*kube.Table) []*kube.Table {
	if s.finished {
		return ts
	}
	var out []*kube.Table
	for _, t := range ts {
		if t.Resource.Obj != "pod" && t.Resource.Obj != "job" {
			out = append(out, t)
			continue
		}
		status, compl := -1, -1
		for i, c := range t.Columns {
			switch strings.ToLower(c.Name) {
			case "status":
				status = i
			case "completions":
				compl = i
			}
		}
		rows := t.Rows[:0:0]
		for _, r := range t.Rows {
			cell := func(i int) string {
				if i >= 0 && i < len(r.Cells) {
					return fmt.Sprint(r.Cells[i])
				}
				return ""
			}
			done := false
			switch t.Resource.Obj {
			case "pod":
				done = cell(status) == "Completed"
			case "job":
				var a, b int
				st := cell(status)
				if n, _ := fmt.Sscanf(cell(compl), "%d/%d", &a, &b); st == "Complete" || (st == "" && n == 2 && a == b && b > 0) {
					done = true
				}
			}
			if done {
				s.hiddenDone++
				continue
			}
			rows = append(rows, r)
		}
		if len(rows) > 0 {
			out = append(out, &kube.Table{Resource: t.Resource, Columns: t.Columns, Rows: rows})
		}
	}
	return out
}

// noneErr explains an empty result.
func (s *scope) noneErr(what string) error {
	if s.part != "" && s.owned != nil && (s.owned.Known(s.rel+"-"+s.part) || s.owned.Known(s.part)) {
		return fmt.Errorf("💤 %s %q is in the release but has no %s right now (scaled to 0 / hibernated?)", s.rel, s.part, what)
	}
	if s.part == "" && s.owned != nil {
		return fmt.Errorf("💤 %s has no %s right now (scaled to 0 / hibernated?)", s.rel, what)
	}
	if s.part != "" && len(s.others) > 0 {
		return fmt.Errorf("no %s for part %q of %s. Parts: %s", what, s.part, s.rel, strings.Join(s.parts(), ", "))
	}
	return fmt.Errorf("no %s for %q", what, s.rel+map[bool]string{true: " " + s.part, false: ""}[s.part != ""])
}

// releasePods lists the pods in scope (release [part]).
func (a *app) releasePods(ctx context.Context, c *kube.Client, rel, part string) ([]corev1.Pod, *scope, error) {
	sc := a.startScope(ctx, c, rel, part)
	ps, err := c.Pods(ctx, a.cfg.SelectorsFor(rel))
	if err != nil {
		return nil, nil, err
	}
	if _, err := sc.wait(); err != nil {
		return nil, nil, err
	}
	return sc.dropFinishedPods(sc.filterPods(ps)), sc, nil
}

func (a *app) where(c *kube.Client, rel, part string) {
	target := ""
	if rel != "" {
		target = ui.Dim(" › ") + ui.Bold(rel)
	}
	if part != "" {
		target += ui.Dim(" › ") + ui.Bold(part)
	}
	mode := ""
	if a.everything {
		mode = ui.Yellow("  (everything)")
	} else if a.finished {
		mode = ui.Yellow("  (+finished)")
	}
	fmt.Fprintln(os.Stderr, "📍 "+ui.Cyan(c.Context)+ui.Dim(" › ")+ui.Magenta(c.Namespace)+target+mode)
}
