package kube

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// Resource is a namespaced API resource, written as group/version/resource
// ("v1/pods" for core). No discovery: unknown types simply 404 and are skipped.
type Resource struct {
	Group, Version, Name string
	Kind                 string // short display prefix, e.g. "deploy"
}

func ParseResource(s string) (Resource, error) {
	p := strings.Split(s, "/")
	switch len(p) {
	case 2:
		return Resource{Version: p[0], Name: p[1], Kind: singular(p[1])}, nil
	case 3:
		return Resource{Group: p[0], Version: p[1], Name: p[2], Kind: singular(p[2])}, nil
	}
	return Resource{}, fmt.Errorf("resource %q: want group/version/resource or v1/resource", s)
}

func singular(s string) string {
	switch {
	case strings.HasSuffix(s, "ies"):
		return strings.TrimSuffix(s, "ies") + "y"
	case strings.HasSuffix(s, "sses"):
		return strings.TrimSuffix(s, "es")
	}
	return strings.TrimSuffix(s, "s")
}

// DefaultResources is what `reel res` shows, in kubectl-ish order.
var DefaultResources = []Resource{
	{"", "v1", "pods", "pod"},
	{"", "v1", "services", "svc"},
	{"apps", "v1", "deployments", "deploy"},
	{"apps", "v1", "statefulsets", "sts"},
	{"apps", "v1", "daemonsets", "ds"},
	{"apps", "v1", "replicasets", "rs"},
	{"batch", "v1", "jobs", "job"},
	{"batch", "v1", "cronjobs", "cronjob"},
	{"autoscaling", "v2", "horizontalpodautoscalers", "hpa"},
	{"policy", "v1", "poddisruptionbudgets", "pdb"},
	{"networking.k8s.io", "v1", "ingresses", "ing"},
	{"gateway.networking.k8s.io", "v1", "httproutes", "httproute"},
	{"monitoring.coreos.com", "v1", "servicemonitors", "servicemonitor"},
	{"", "v1", "persistentvolumeclaims", "pvc"},
	{"", "v1", "configmaps", "cm"},
	{"", "v1", "secrets", "secret"},
	{"", "v1", "serviceaccounts", "sa"},
}

// Table is a server-rendered table (the same columns kubectl prints).
type Table struct {
	Resource Resource
	Columns  []metav1.TableColumnDefinition
	Rows     []metav1.TableRow
}

func (c *Client) path(r Resource) string {
	if r.Group == "" {
		return "/api/" + r.Version + "/namespaces/" + c.Namespace + "/" + r.Name
	}
	return "/apis/" + r.Group + "/" + r.Version + "/namespaces/" + c.Namespace + "/" + r.Name
}

// GetTable lists one resource type as a server-side Table for a label selector.
// A type that doesn't exist (404) or isn't allowed (403) returns nil, nil.
func (c *Client) GetTable(ctx context.Context, r Resource, selector string) (*Table, error) {
	q := url.Values{"labelSelector": {selector}, "includeObject": {"Metadata"}}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(c.Config.Host, "/")+c.path(r)+"?"+q.Encode(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json;as=Table;v=v1;g=meta.k8s.io,application/json")
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	switch {
	case resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusForbidden:
		_, _ = io.Copy(io.Discard, resp.Body)
		return nil, nil
	case resp.StatusCode == http.StatusUnauthorized:
		ForgetTokens()
		return nil, fmt.Errorf("unauthorized (cached token dropped, try again)")
	case resp.StatusCode != http.StatusOK:
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return nil, fmt.Errorf("%s: %s: %s", r.Name, resp.Status, strings.TrimSpace(string(b)))
	}
	var t metav1.Table
	if err := json.NewDecoder(resp.Body).Decode(&t); err != nil {
		return nil, fmt.Errorf("%s: decode table: %w", r.Name, err)
	}
	return &Table{Resource: r, Columns: t.ColumnDefinitions, Rows: t.Rows}, nil
}

// Tables fetches every (resource × selector) pair in parallel and merges rows
// per resource (deduped by UID), preserving the order of rs.
func (c *Client) Tables(ctx context.Context, rs []Resource, selectors []string) ([]*Table, error) {
	type job struct{ ri, si int }
	res := make([][]*Table, len(rs))
	for i := range res {
		res[i] = make([]*Table, len(selectors))
	}
	var (
		wg       sync.WaitGroup
		mu       sync.Mutex
		firstErr error
	)
	for ri := range rs {
		for si := range selectors {
			wg.Add(1)
			go func(j job) {
				defer wg.Done()
				t, err := c.GetTable(ctx, rs[j.ri], selectors[j.si])
				if err != nil {
					mu.Lock()
					if firstErr == nil {
						firstErr = err
					}
					mu.Unlock()
					return
				}
				res[j.ri][j.si] = t
			}(job{ri, si})
		}
	}
	wg.Wait()
	if firstErr != nil {
		return nil, firstErr
	}

	var out []*Table
	for ri := range rs {
		var merged *Table
		seen := map[string]bool{}
		for _, t := range res[ri] {
			if t == nil {
				continue
			}
			if merged == nil {
				merged = &Table{Resource: t.Resource, Columns: t.Columns}
			}
			for _, row := range t.Rows {
				uid := rowUID(row)
				if uid != "" {
					if seen[uid] {
						continue
					}
					seen[uid] = true
				}
				merged.Rows = append(merged.Rows, row)
			}
		}
		if merged != nil && len(merged.Rows) > 0 {
			out = append(out, merged)
		}
	}
	return out, nil
}

func rowUID(r metav1.TableRow) string {
	var m struct {
		Metadata struct {
			UID string `json:"uid"`
		} `json:"metadata"`
	}
	if len(r.Object.Raw) > 0 && json.Unmarshal(r.Object.Raw, &m) == nil {
		return m.Metadata.UID
	}
	return ""
}
