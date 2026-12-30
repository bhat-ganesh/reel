package release

// Helm stores each revision as Secret "sh.helm.release.v1.<name>.v<rev>" with labels
// owner=helm, name, version, status (and modifiedAt). Listing only needs those
// labels, so we fetch metadata and never download or decode release payloads,
// which is what makes `helm list` slow on namespaces with hundreds of releases.

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"sort"
	"strconv"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"

	"github.com/bhat-ganesh/reel/internal/kube"
)

// Helm reads releases straight from Helm's storage secrets.
type Helm struct{}

var _ Tracker = Helm{}

var secretsGVR = schema.GroupVersionResource{Version: "v1", Resource: "secrets"}

// List returns the latest revision of every release.
// Superseded revisions are filtered server-side.
func (Helm) List(ctx context.Context, c *kube.Client, allNamespaces bool) ([]Summary, error) {
	ns := c.Namespace
	if allNamespaces {
		ns = metav1.NamespaceAll
	}
	l, err := c.Meta.Resource(secretsGVR).Namespace(ns).List(ctx, metav1.ListOptions{
		LabelSelector: "owner=helm,status!=superseded",
	})
	if err != nil {
		return nil, err
	}
	latest := map[string]Summary{}
	for _, m := range l.Items {
		rev, _ := strconv.Atoi(m.Labels["version"])
		key := m.Namespace + "/" + m.Labels["name"]
		if cur, ok := latest[key]; ok && cur.Revision >= rev {
			continue
		}
		latest[key] = Summary{Name: m.Labels["name"], Namespace: m.Namespace, Status: m.Labels["status"], Revision: rev, Updated: updatedAt(m.ObjectMeta)}
	}
	out := make([]Summary, 0, len(latest))
	for _, s := range latest {
		out = append(out, s)
	}
	return out, nil
}

// updatedAt is when a revision last changed. An upgrade copies the previous revision's
// modifiedAt label onto the new secret, so that label only counts if it's the later one.
func updatedAt(m metav1.ObjectMeta) time.Time {
	t := m.CreationTimestamp.Time
	if s, err := strconv.ParseInt(m.Labels["modifiedAt"], 10, 64); err == nil && time.Unix(s, 0).After(t) {
		t = time.Unix(s, 0)
	}
	return t
}

// helmRelease is the subset of Helm's release JSON that reel uses.
type helmRelease struct {
	Name      string `json:"name"`
	Namespace string `json:"namespace"`
	Version   int    `json:"version"`
	Info      struct {
		LastDeployed time.Time `json:"last_deployed"`
		Description  string    `json:"description"`
		Status       string    `json:"status"`
	} `json:"info"`
	Chart struct {
		Metadata struct {
			Name       string `json:"name"`
			Version    string `json:"version"`
			AppVersion string `json:"appVersion"`
		} `json:"metadata"`
		Values map[string]any `json:"values"`
	} `json:"chart"`
	Config   map[string]any `json:"config"`
	Manifest string         `json:"manifest"`
	Hooks    []struct {
		Manifest string `json:"manifest"`
	} `json:"hooks"`
}

func (h *helmRelease) release() *Release {
	r := &Release{
		Name: h.Name, Namespace: h.Namespace, Revision: h.Version,
		Status: h.Info.Status, Message: h.Info.Description, Updated: h.Info.LastDeployed,
		Package: h.Chart.Metadata.Name + "-" + h.Chart.Metadata.Version, AppVersion: h.Chart.Metadata.AppVersion,
		Values: h.Config, Defaults: h.Chart.Values, Manifest: h.Manifest,
	}
	for _, hk := range h.Hooks {
		r.Hooks = append(r.Hooks, hk.Manifest)
	}
	return r
}

// Current gets the deployed revision and any newer failed/pending one in a single request.
func (h Helm) Current(ctx context.Context, c *kube.Client, name string) (*Release, error) {
	l, err := c.CS.CoreV1().Secrets(c.Namespace).List(ctx, metav1.ListOptions{LabelSelector: "owner=helm,status!=superseded,name=" + name})
	if err != nil {
		return nil, err
	}
	deployed, newest := pickCurrent(l.Items)
	switch {
	case newest == nil: // every revision is superseded: rare, but Helm can end up there
		revs, err := h.Revisions(ctx, c, name)
		if err != nil {
			return nil, err
		}
		return h.Get(ctx, c, name, revs[len(revs)-1])
	case deployed == nil || deployed == newest:
		return decode(newest.Data["release"])
	}
	r, err := decode(deployed.Data["release"])
	if err != nil {
		return nil, err
	}
	r.Newest, err = decode(newest.Data["release"])
	return r, err
}

// pickCurrent returns the highest deployed revision and the highest revision overall.
func pickCurrent(items []corev1.Secret) (deployed, newest *corev1.Secret) {
	rev := func(s *corev1.Secret) int { n, _ := strconv.Atoi(s.Labels["version"]); return n }
	for i := range items {
		s := &items[i]
		if newest == nil || rev(s) > rev(newest) {
			newest = s
		}
		if s.Labels["status"] == "deployed" && (deployed == nil || rev(s) > rev(deployed)) {
			deployed = s
		}
	}
	return deployed, newest
}

// Get decodes one revision.
func (Helm) Get(ctx context.Context, c *kube.Client, name string, rev int) (*Release, error) {
	s, err := c.CS.CoreV1().Secrets(c.Namespace).Get(ctx, fmt.Sprintf("sh.helm.release.v1.%s.v%d", name, rev), metav1.GetOptions{})
	if err != nil {
		return nil, err
	}
	return decode(s.Data["release"])
}

// Revisions returns a release's revision numbers, ascending (metadata only).
func (Helm) Revisions(ctx context.Context, c *kube.Client, name string) ([]int, error) {
	l, err := c.Meta.Resource(secretsGVR).Namespace(c.Namespace).List(ctx, metav1.ListOptions{
		LabelSelector: "owner=helm,name=" + name,
	})
	if err != nil {
		return nil, err
	}
	var revs []int
	for _, m := range l.Items {
		if r, err := strconv.Atoi(m.Labels["version"]); err == nil {
			revs = append(revs, r)
		}
	}
	if len(revs) == 0 {
		return nil, ErrNotFound
	}
	sort.Ints(revs)
	return revs, nil
}

// decode: secret data -> base64 -> (gzip) -> JSON.
func decode(data []byte) (*Release, error) {
	b, err := base64.StdEncoding.DecodeString(string(data))
	if err != nil {
		return nil, fmt.Errorf("decode release: %w", err)
	}
	if len(b) > 2 && b[0] == 0x1f && b[1] == 0x8b {
		zr, err := gzip.NewReader(bytes.NewReader(b))
		if err != nil {
			return nil, err
		}
		if b, err = io.ReadAll(zr); err != nil {
			return nil, err
		}
	}
	var r helmRelease
	if err := json.Unmarshal(b, &r); err != nil {
		return nil, fmt.Errorf("decode release json: %w", err)
	}
	return r.release(), nil
}
