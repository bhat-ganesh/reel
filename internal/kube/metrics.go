package kube

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"sync"

	"k8s.io/apimachinery/pkg/api/resource"
)

// Usage is a pod's current CPU (millicores) and memory (bytes), summed over containers.
type Usage struct{ MilliCPU, Mem int64 }

// PodUsage reads pod usage from the metrics API (metrics-server), one request per
// label selector in parallel. It is best effort: if the API is missing or
// forbidden it returns an empty map, so callers just show "-".
func (c *Client) PodUsage(ctx context.Context, selectors []string) map[string]Usage {
	out := map[string]Usage{}
	var mu sync.Mutex
	var wg sync.WaitGroup
	for _, sel := range selectors {
		wg.Add(1)
		go func() {
			defer wg.Done()
			u := c.podUsage(ctx, sel)
			mu.Lock()
			for k, v := range u {
				out[k] = v
			}
			mu.Unlock()
		}()
	}
	wg.Wait()
	return out
}

func (c *Client) podUsage(ctx context.Context, selector string) map[string]Usage {
	q := url.Values{}
	if selector != "" {
		q.Set("labelSelector", selector)
	}
	u := strings.TrimRight(c.Config.Host, "/") + "/apis/metrics.k8s.io/v1beta1/namespaces/" + c.Namespace + "/pods?" + q.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil
	}
	if c.Limiter != nil && c.Limiter.Wait(ctx) != nil {
		return nil
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil
	}
	var list struct {
		Items []struct {
			Metadata   struct{ Name string } `json:"metadata"`
			Containers []struct {
				Usage map[string]string `json:"usage"`
			} `json:"containers"`
		} `json:"items"`
	}
	if json.NewDecoder(resp.Body).Decode(&list) != nil {
		return nil
	}
	out := make(map[string]Usage, len(list.Items))
	for _, it := range list.Items {
		var us Usage
		for _, ct := range it.Containers {
			if q, err := resource.ParseQuantity(ct.Usage["cpu"]); err == nil {
				us.MilliCPU += q.MilliValue()
			}
			if q, err := resource.ParseQuantity(ct.Usage["memory"]); err == nil {
				us.Mem += q.Value()
			}
		}
		out[it.Metadata.Name] = us
	}
	return out
}
