package release

import (
	"context"
	"strings"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"

	"github.com/bhat-ganesh/reel/internal/kube"
)

// Labels finds releases from the labels on their workloads, whatever deployed them.
// There's no record behind it, so no revisions: it is a Source but not a Tracker.
type Labels struct {
	Selectors []string // the config selectors, e.g. "app.kubernetes.io/instance={release}"

	// IncludeHelm also lists what's marked as managed by Helm. That's normally left to
	// the Helm source, but it has nothing to say when another tool rendered the chart
	// (Argo CD) or when its records can't be read (no access to secrets).
	IncludeHelm bool
}

var workloads = []schema.GroupVersionResource{
	{Group: "apps", Version: "v1", Resource: "deployments"},
	{Group: "apps", Version: "v1", Resource: "statefulsets"},
	{Group: "apps", Version: "v1", Resource: "daemonsets"},
	{Group: "batch", Version: "v1", Resource: "cronjobs"},
}

// List asks for metadata only, from the API server's cache, and lets the server drop
// what Helm manages (the Helm source already lists those), so on a Helm-heavy cluster
// next to nothing comes back.
func (l Labels) List(ctx context.Context, c *kube.Client, allNamespaces bool) ([]Summary, error) {
	ns := c.Namespace
	if allNamespaces {
		ns = metav1.NamespaceAll
	}
	keys, filter := l.keys(), ",app.kubernetes.io/managed-by!=Helm"
	if l.IncludeHelm {
		filter = ""
	}
	n := len(keys) * len(workloads)
	found, errs := make([][]metav1.PartialObjectMetadata, n), make([]error, n)
	forEach(n, 8, func(i int) {
		key := keys[i/len(workloads)]
		r, err := c.Meta.Resource(workloads[i%len(workloads)]).Namespace(ns).List(ctx, metav1.ListOptions{
			LabelSelector:   key + filter,
			ResourceVersion: "0",
		})
		if err != nil {
			errs[i] = err
			return
		}
		found[i] = r.Items
	})
	latest := map[string]Summary{}
	for i, items := range found {
		if err := errs[i]; err != nil && !apierrors.IsForbidden(err) && !apierrors.IsNotFound(err) {
			return nil, err
		}
		for _, m := range items {
			name := m.Labels[keys[i/len(workloads)]]
			if name == "" || (!l.IncludeHelm && m.Annotations["meta.helm.sh/release-name"] != "") {
				continue
			}
			key, upd := m.Namespace+"/"+name, lastChange(m.ObjectMeta)
			if cur, ok := latest[key]; !ok || upd.After(cur.Updated) {
				latest[key] = Summary{Name: name, Namespace: m.Namespace, Updated: upd}
			}
		}
	}
	out := make([]Summary, 0, len(latest))
	for _, s := range latest {
		out = append(out, s)
	}
	return out, nil
}

// keys are the label keys that hold a release name: "k={release}" selectors, exactly.
func (l Labels) keys() []string {
	var out []string
	for _, s := range l.Selectors {
		if k, ok := strings.CutSuffix(s, "={release}"); ok && !strings.ContainsAny(k, ",=! ") {
			out = append(out, k)
		}
	}
	return out
}

// lastChange is when the object itself was last written, ignoring status and scale updates.
func lastChange(m metav1.ObjectMeta) time.Time {
	t := m.CreationTimestamp.Time
	for _, f := range m.ManagedFields {
		if f.Subresource == "" && f.Time != nil && f.Time.After(t) {
			t = f.Time.Time
		}
	}
	return t
}
