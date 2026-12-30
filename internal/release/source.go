// Package release answers "which releases exist, what does one own, and what did it
// look like before?" without tying the rest of reel to a deploy tool.
//
// Every deploy tool is a Source. One that also records revisions is a Tracker, which
// is what history, diff, rollback and delete need. Helm is a Tracker (helm.go);
// Labels (labels.go) is the baseline that works for anything with standard labels.
// Supporting another tool means adding one more implementation to Sources.
package release

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"sync"
	"time"

	"github.com/bhat-ganesh/reel/internal/kube"
)

// ErrNotFound means a source has no record of the release.
var ErrNotFound = errors.New("no release record found")

// Summary is one line of `reel ls`. Revision 0 and an empty Status mean "not recorded".
type Summary struct {
	Name, Namespace, Status string
	Revision                int
	Updated                 time.Time
}

// Release is one recorded revision, whichever tool wrote it.
type Release struct {
	Name, Namespace string
	Revision        int
	Status, Message string
	Updated         time.Time
	Package         string // what was deployed, e.g. "my-chart-1.2.0"
	AppVersion      string
	Values          map[string]any // what the user set
	Defaults        map[string]any // what those values were laid over
	Manifest        string
	Hooks           []string

	// Newest is set when a later revision than this one exists but isn't what's
	// running (a failed or still-pending deploy).
	Newest *Release
}

// Source finds releases.
type Source interface {
	List(ctx context.Context, c *kube.Client, allNamespaces bool) ([]Summary, error)
}

// Tracker is a Source that records revisions. Methods return ErrNotFound for releases
// it doesn't know.
type Tracker interface {
	Source
	// Current is the revision that's running, or the newest if none is.
	Current(ctx context.Context, c *kube.Client, name string) (*Release, error)
	// Revisions are the recorded revision numbers, ascending.
	Revisions(ctx context.Context, c *kube.Client, name string) ([]int, error)
	Get(ctx context.Context, c *kube.Client, name string, rev int) (*Release, error)
	Rollback(c *kube.Client, name string, rev int, wait bool, timeout time.Duration) error
	Delete(c *kube.Client, name string, wait bool, timeout time.Duration) error
}

// Sources are asked in order; the first one that knows a release wins.
func Sources(selectors []string) []Source {
	return []Source{Helm{}, Labels{Selectors: selectors}}
}

// List merges every source, newest first. A source that fails (say, no permission to
// list its records) is reported in warn; err is only set when all of them fail.
func List(ctx context.Context, c *kube.Client, srcs []Source, allNamespaces bool) (out []Summary, warn, err error) {
	lists, errs := make([][]Summary, len(srcs)), make([]error, len(srcs))
	forEach(len(srcs), len(srcs), func(i int) { lists[i], errs[i] = srcs[i].List(ctx, c, allNamespaces) })
	recorded := false
	for i, s := range srcs {
		if _, ok := s.(Tracker); ok && len(lists[i]) > 0 {
			recorded = true
		}
	}
	if !recorded { // no records to rely on, so let the labels speak for everything
		for i, s := range srcs {
			if l, ok := s.(Labels); ok && errs[i] == nil {
				l.IncludeHelm = true
				lists[i], errs[i] = l.List(ctx, c, allNamespaces)
			}
		}
	}
	failed := 0
	for _, e := range errs {
		if e != nil {
			failed++
		}
	}
	if failed == len(srcs) {
		return nil, nil, errs[0]
	}
	return merge(lists), errors.Join(errs...), nil
}

// merge keeps the first source's entry when several know the same release.
func merge(lists [][]Summary) []Summary {
	seen := map[string]bool{}
	var out []Summary
	for _, l := range lists {
		for _, s := range l {
			if key := s.Namespace + "/" + s.Name; !seen[key] {
				seen[key] = true
				out = append(out, s)
			}
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Updated.After(out[j].Updated) })
	return out
}

// Current returns the running revision from the first tracker that knows the release.
func Current(ctx context.Context, c *kube.Client, srcs []Source, name string) (*Release, error) {
	for _, s := range srcs {
		if t, ok := s.(Tracker); ok {
			r, err := t.Current(ctx, c, name)
			if !errors.Is(err, ErrNotFound) {
				return r, err
			}
		}
	}
	return nil, ErrNotFound
}

// Track returns the tracker that knows the release, and its revisions.
func Track(ctx context.Context, c *kube.Client, srcs []Source, name string) (Tracker, []int, error) {
	for _, s := range srcs {
		if t, ok := s.(Tracker); ok {
			revs, err := t.Revisions(ctx, c, name)
			if !errors.Is(err, ErrNotFound) {
				return t, revs, err
			}
		}
	}
	return nil, nil, fmt.Errorf("no recorded revisions for %q in %s/%s, so there's no history, values or rollback for it", name, c.Context, c.Namespace)
}

// History fetches the given revisions in parallel, keeping their order.
func History(ctx context.Context, c *kube.Client, t Tracker, name string, revs []int) ([]*Release, error) {
	out, errs := make([]*Release, len(revs)), make([]error, len(revs))
	forEach(len(revs), historyConcurrency, func(i int) { out[i], errs[i] = t.Get(ctx, c, name, revs[i]) })
	for _, e := range errs {
		if e != nil {
			return nil, e
		}
	}
	return out, nil
}

// historyConcurrency bounds the parallel revision fetches, so a release with a very long
// history can't turn into thousands of simultaneous requests.
const historyConcurrency = 8

// forEach runs fn(0..n-1) with at most limit running at once and waits for all of them.
func forEach(n, limit int, fn func(i int)) {
	sem := make(chan struct{}, limit)
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		sem <- struct{}{}
		wg.Add(1)
		go func(i int) {
			defer func() { <-sem; wg.Done() }()
			fn(i)
		}(i)
	}
	wg.Wait()
}

// Merge deep-merges overrides onto base (nulls delete).
func Merge(base, over map[string]any) map[string]any {
	out := make(map[string]any, len(base))
	for k, v := range base {
		out[k] = v
	}
	for k, v := range over {
		if v == nil {
			delete(out, k)
			continue
		}
		if bm, ok := out[k].(map[string]any); ok {
			if om, ok := v.(map[string]any); ok {
				out[k] = Merge(bm, om)
				continue
			}
		}
		out[k] = v
	}
	return out
}
