package kube

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/kubectl/pkg/describe"
)

// DescribePod renders exactly what `kubectl describe pod` prints.
func (c *Client) DescribePod(name string) (string, error) {
	d := &describe.PodDescriber{Interface: c.CS}
	return d.Describe(c.Namespace, name, describe.DescriberSettings{ShowEvents: true, ChunkSize: 500})
}

// DescribeKnown renders `kubectl describe` for kinds kubectl has a describer for
// (Deployment, Service, Ingress, CronJob…). ok is false for everything else (CRDs).
func (c *Client) DescribeKnown(gk schema.GroupKind, name string) (out string, ok bool, err error) {
	d, ok := describe.DescriberFor(gk, c.Config)
	if !ok {
		return "", false, nil
	}
	out, err = d.Describe(c.Namespace, name, describe.DescriberSettings{ShowEvents: true, ChunkSize: 500})
	return out, true, err
}

// GetObject fetches one object as plain JSON (works for any type, CRDs included).
func (c *Client) GetObject(ctx context.Context, r Resource, name string) (map[string]any, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(c.Config.Host, "/")+c.path(r)+"/"+url.PathEscape(name), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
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
	case resp.StatusCode == http.StatusUnauthorized:
		ForgetTokens()
		return nil, fmt.Errorf("unauthorized (cached token dropped, try again)")
	case resp.StatusCode != http.StatusOK:
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return nil, fmt.Errorf("%s/%s: %s: %s", r.Name, name, resp.Status, strings.TrimSpace(string(b)))
	}
	var obj map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&obj); err != nil {
		return nil, fmt.Errorf("%s/%s: decode: %w", r.Name, name, err)
	}
	return obj, nil
}

// ObjectEvents lists the events recorded for one object.
func (c *Client) ObjectEvents(ctx context.Context, kind, name string) ([]corev1.Event, error) {
	l, err := c.CS.CoreV1().Events(c.Namespace).List(ctx, metav1.ListOptions{
		FieldSelector: "involvedObject.name=" + name + ",involvedObject.kind=" + kind,
	})
	if err != nil {
		return nil, err
	}
	return l.Items, nil
}
