package cli

import (
	"context"
	"errors"
	"fmt"
	"os"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/bhat-ganesh/reel/internal/kube"
	"github.com/bhat-ganesh/reel/internal/release"
	"github.com/bhat-ganesh/reel/internal/ui"
)

// scope decides which labelled objects really belong to a release.
// Default: exact, i.e. the release's manifest (+ what it creates). It's loaded in
// the background while the label queries run, so it adds no round trip.
// With --everything (or when the name isn't a Helm release) anything matching
// the label selectors is kept.
type scope struct {
	done  chan struct{}
	owned *release.Owned
	all   bool // --everything: keep every label match (manifest is still used to add unlabelled objects)
	err   error
}

func (a *app) startScope(ctx context.Context, c *kube.Client, rel string) *scope {
	s := &scope{done: make(chan struct{}), all: a.everything}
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

// wait returns the release's ownership (nil when it isn't a Helm release).
func (s *scope) wait() (*release.Owned, error) { <-s.done; return s.owned, s.err }

func (s *scope) keep(kind string, m metav1.ObjectMeta) bool {
	if s.all || s.owned == nil {
		return true
	}
	return s.owned.Has(kind, m.Name, m.Labels, m.OwnerReferences)
}

// releasePods lists a release's pods (optionally one component), scoped.
func (a *app) releasePods(ctx context.Context, c *kube.Client, rel, comp string) ([]corev1.Pod, error) {
	sc := a.startScope(ctx, c, rel)
	ps, err := c.Pods(ctx, a.cfg.SelectorsFor(rel, comp))
	if err != nil {
		return nil, err
	}
	if _, err := sc.wait(); err != nil {
		return nil, err
	}
	out := ps[:0]
	for _, p := range ps {
		if sc.keep("pod", p.ObjectMeta) {
			out = append(out, p)
		}
	}
	return out, nil
}

func (a *app) where(c *kube.Client, rel string) {
	mode := ""
	if a.everything {
		mode = " · everything (labels + manifest)"
	}
	fmt.Fprintln(os.Stderr, ui.Dim(fmt.Sprintf("📍 %s › %s › %s%s", c.Context, c.Namespace, rel, mode)))
}
