// Package release reads Helm releases straight from their storage secrets.
//
// Helm stores each revision as Secret "sh.helm.release.v1.<name>.v<rev>" with labels
// owner=helm, name, version, status (and modifiedAt). Listing only needs those
// labels, so we fetch metadata and never download or decode release payloads,
// which is what makes `helm list` slow on namespaces with hundreds of releases.
package release

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
	"strconv"
	"sync"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"

	"github.com/bhat-ganesh/reel/internal/kube"
)

// ErrNotFound means no Helm release with that name exists in the namespace.
var ErrNotFound = errors.New("helm release not found")

var secretsGVR = schema.GroupVersionResource{Version: "v1", Resource: "secrets"}

// Summary is one release, as far as labels can tell.
type Summary struct {
	Name, Namespace, Status string
	Revision                int
	Updated                 time.Time
}

// List returns the latest revision of every release (newest first).
// Superseded revisions are filtered server-side.
func List(ctx context.Context, c *kube.Client, allNamespaces bool) ([]Summary, error) {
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
		upd := m.CreationTimestamp.Time
		if s, err := strconv.ParseInt(m.Labels["modifiedAt"], 10, 64); err == nil && s > 0 {
			upd = time.Unix(s, 0)
		}
		latest[key] = Summary{Name: m.Labels["name"], Namespace: m.Namespace, Status: m.Labels["status"], Revision: rev, Updated: upd}
	}
	out := make([]Summary, 0, len(latest))
	for _, s := range latest {
		out = append(out, s)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Updated.After(out[j].Updated) })
	return out, nil
}

// Release is the subset of Helm's release JSON that reel uses.
type Release struct {
	Name      string `json:"name"`
	Namespace string `json:"namespace"`
	Version   int    `json:"version"`
	Info      struct {
		FirstDeployed time.Time `json:"first_deployed"`
		LastDeployed  time.Time `json:"last_deployed"`
		Description   string    `json:"description"`
		Status        string    `json:"status"`
		Notes         string    `json:"notes"`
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

// Get decodes one revision (rev <= 0 means latest).
func Get(ctx context.Context, c *kube.Client, name string, rev int) (*Release, error) {
	if rev <= 0 {
		revs, err := Revisions(ctx, c, name)
		if err != nil {
			return nil, err
		}
		rev = revs[len(revs)-1]
	}
	s, err := c.CS.CoreV1().Secrets(c.Namespace).Get(ctx, fmt.Sprintf("sh.helm.release.v1.%s.v%d", name, rev), metav1.GetOptions{})
	if err != nil {
		return nil, err
	}
	return decode(s.Data["release"])
}

// Revisions returns a release's revision numbers, ascending (metadata only).
func Revisions(ctx context.Context, c *kube.Client, name string) ([]int, error) {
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
		return nil, fmt.Errorf("%w: %q in %s/%s", ErrNotFound, name, c.Context, c.Namespace)
	}
	sort.Ints(revs)
	return revs, nil
}

// History decodes every revision in parallel, ascending.
func History(ctx context.Context, c *kube.Client, name string) ([]*Release, error) {
	revs, err := Revisions(ctx, c, name)
	if err != nil {
		return nil, err
	}
	out := make([]*Release, len(revs))
	errs := make([]error, len(revs))
	forEach(len(revs), historyConcurrency, func(i int) {
		out[i], errs[i] = Get(ctx, c, name, revs[i])
	})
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
	var r Release
	if err := json.Unmarshal(b, &r); err != nil {
		return nil, fmt.Errorf("decode release json: %w", err)
	}
	return &r, nil
}

// Merge deep-merges overrides onto base (like Helm's computed values; nulls delete).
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
