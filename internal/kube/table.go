package kube

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// Resource is a namespaced API resource, written as group/version/resource
// ("v1/pods" for core). No discovery: unknown types simply 404 and are skipped.
type Resource struct {
	Group, Version, Name string
	Kind                 string // short display prefix, e.g. "deploy"
	Obj                  string // lowercase object kind, e.g. "deployment"
}

func ParseResource(s string) (Resource, error) {
	p := strings.Split(s, "/")
	switch len(p) {
	case 2:
		return Resource{Version: p[0], Name: p[1], Kind: singular(p[1]), Obj: singular(p[1])}, nil
	case 3:
		return Resource{Group: p[0], Version: p[1], Name: p[2], Kind: singular(p[2]), Obj: singular(p[2])}, nil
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

// DefaultResources is what `reel rel` shows, in kubectl-ish order.
var DefaultResources = []Resource{
	{"", "v1", "pods", "pod", "pod"},
	{"", "v1", "services", "svc", "service"},
	{"apps", "v1", "deployments", "deploy", "deployment"},
	{"apps", "v1", "statefulsets", "sts", "statefulset"},
	{"apps", "v1", "daemonsets", "ds", "daemonset"},
	{"apps", "v1", "replicasets", "rs", "replicaset"},
	{"batch", "v1", "jobs", "job", "job"},
	{"batch", "v1", "cronjobs", "cronjob", "cronjob"},
	{"autoscaling", "v2", "horizontalpodautoscalers", "hpa", "horizontalpodautoscaler"},
	{"policy", "v1", "poddisruptionbudgets", "pdb", "poddisruptionbudget"},
	{"networking.k8s.io", "v1", "ingresses", "ing", "ingress"},
	{"gateway.networking.k8s.io", "v1", "httproutes", "httproute", "httproute"},
	{"monitoring.coreos.com", "v1", "servicemonitors", "servicemonitor", "servicemonitor"},
	{"", "v1", "persistentvolumeclaims", "pvc", "persistentvolumeclaim"},
	{"", "v1", "configmaps", "cm", "configmap"},
	{"", "v1", "secrets", "secret", "secret"},
	{"", "v1", "serviceaccounts", "sa", "serviceaccount"},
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
func (c *Client) GetTable(ctx context.Context, r Resource, selector, fieldSelector string) (*Table, error) {
	q := url.Values{"includeObject": {"Metadata"}}
	if selector != "" {
		q.Set("labelSelector", selector)
	}
	if fieldSelector != "" {
		q.Set("fieldSelector", fieldSelector)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(c.Config.Host, "/")+c.path(r)+"?"+q.Encode(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json;as=Table;v=v1;g=meta.k8s.io,application/json")
	if c.Limiter != nil {
		if err := c.Limiter.Wait(ctx); err != nil {
			return nil, err
		}
	}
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
				t, err := c.GetTable(ctx, rs[j.ri], selectors[j.si], "")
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
				uid := string(RowMeta(row).UID)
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

// SortRows orders every table's rows by object name (stable).
func SortRows(ts []*Table) []*Table {
	for _, t := range ts {
		sort.SliceStable(t.Rows, func(i, j int) bool { return rowName(t.Rows[i]) < rowName(t.Rows[j]) })
	}
	return ts
}

func rowName(r metav1.TableRow) string {
	if len(r.Cells) > 0 {
		return fmt.Sprint(r.Cells[0])
	}
	return ""
}

// RowMeta extracts object metadata from a Table row (requested via includeObject=Metadata).
func RowMeta(r metav1.TableRow) metav1.ObjectMeta {
	var m struct {
		Metadata metav1.ObjectMeta `json:"metadata"`
	}
	if len(r.Object.Raw) > 0 {
		_ = json.Unmarshal(r.Object.Raw, &m)
	}
	return m.Metadata
}

// Filter keeps rows for which keep returns true, dropping emptied tables.
func Filter(ts []*Table, keep func(Resource, metav1.ObjectMeta) bool) []*Table {
	var out []*Table
	for _, t := range ts {
		rows := t.Rows[:0:0]
		for _, row := range t.Rows {
			if keep(t.Resource, RowMeta(row)) {
				rows = append(rows, row)
			}
		}
		if len(rows) > 0 {
			out = append(out, &Table{Resource: t.Resource, Columns: t.Columns, Rows: rows})
		}
	}
	return out
}

// ByName fetches specific objects (resource -> names) in parallel and returns one
// table per resource, in rs order. Used for manifest objects that carry no labels.
func (c *Client) ByName(ctx context.Context, rs []Resource, names map[string][]string) []*Table {
	type res struct {
		ri  int
		tab *Table
	}
	ch := make(chan res)
	n := 0
	for ri, r := range rs {
		for _, name := range names[r.Name] {
			n++
			go func(ri int, r Resource, name string) {
				t, _ := c.GetTable(ctx, r, "", "metadata.name="+name)
				ch <- res{ri, t}
			}(ri, r, name)
		}
	}
	merged := make([]*Table, len(rs))
	for ; n > 0; n-- {
		x := <-ch
		if x.tab == nil || len(x.tab.Rows) == 0 {
			continue
		}
		if merged[x.ri] == nil {
			merged[x.ri] = &Table{Resource: x.tab.Resource, Columns: x.tab.Columns}
		}
		merged[x.ri].Rows = append(merged[x.ri].Rows, x.tab.Rows...)
	}
	var out []*Table
	for _, t := range merged {
		if t != nil {
			out = append(out, t)
		}
	}
	return out
}
