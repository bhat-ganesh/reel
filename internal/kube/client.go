// Package kube builds fast Kubernetes clients: cached exec-plugin tokens,
// protobuf for typed calls, no client-side throttling and no API discovery.
package kube

import (
	"fmt"
	"net/http"

	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/metadata"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
	"k8s.io/client-go/util/flowcontrol"
)

type Client struct {
	Context   string
	Namespace string
	Config    *rest.Config            // JSON config (exec, port-forward, helm)
	CS        kubernetes.Interface    // protobuf typed client
	Meta      metadata.Interface      // metadata-only client
	HTTP      *http.Client            // raw client for server-side Table requests (not covered by the REST rate limit)
	Limiter   flowcontrol.RateLimiter // applied to those raw requests, same budget as the typed clients
}

// Request budget: generous (a `rel` fans out ~40 requests at once, and client-go's default of
// 5/10 would crawl) but finite.
const (
	rateQPS   = 100
	rateBurst = 200
)

// New loads kubeconfig. Empty context/namespace mean "kubeconfig's current".
func New(context, namespace string) (*Client, error) {
	rules := clientcmd.NewDefaultClientConfigLoadingRules()
	cc := clientcmd.NewNonInteractiveDeferredLoadingClientConfig(rules, &clientcmd.ConfigOverrides{CurrentContext: context})

	raw, err := cc.RawConfig()
	if err != nil {
		return nil, fmt.Errorf("kubeconfig: %w", err)
	}
	if context == "" {
		context = raw.CurrentContext
	}
	if namespace == "" {
		if namespace, _, err = cc.Namespace(); err != nil || namespace == "" {
			namespace = "default"
		}
	}

	cfg, err := cc.ClientConfig()
	if err != nil {
		return nil, fmt.Errorf("kubeconfig: %w", err)
	}
	cfg.UserAgent = "reel"
	cfg.QPS, cfg.Burst = rateQPS, rateBurst
	useCachedToken(cfg)

	pb := rest.CopyConfig(cfg)
	pb.ContentType = "application/vnd.kubernetes.protobuf"
	pb.AcceptContentTypes = "application/vnd.kubernetes.protobuf,application/json"
	cs, err := kubernetes.NewForConfig(pb)
	if err != nil {
		return nil, err
	}
	meta, err := metadata.NewForConfig(cfg)
	if err != nil {
		return nil, err
	}
	hc, err := rest.HTTPClientFor(cfg)
	if err != nil {
		return nil, err
	}
	return &Client{Context: context, Namespace: namespace, Config: cfg, CS: cs, Meta: meta, HTTP: hc,
		Limiter: flowcontrol.NewTokenBucketRateLimiter(rateQPS, rateBurst)}, nil
}
