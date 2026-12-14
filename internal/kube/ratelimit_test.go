package kube

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"k8s.io/client-go/rest"
	"k8s.io/client-go/util/flowcontrol"
)

// The raw Table requests (rel, pods) bypass client-go's REST rate limit, so they must go
// through the client's own limiter.
func TestTableRequestsAreRateLimited(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"kind":"Table","apiVersion":"meta.k8s.io/v1","columnDefinitions":[],"rows":[]}`))
	}))
	defer srv.Close()

	c := &Client{Namespace: "ns", Config: &rest.Config{Host: srv.URL}, HTTP: srv.Client(),
		Limiter: flowcontrol.NewTokenBucketRateLimiter(20, 2)} // 2 free, then 20/s

	start := time.Now()
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ { // 8 requests: 2 from the burst, 6 more at 20/s = at least ~0.3 s
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := c.GetTable(context.Background(), Resource{Version: "v1", Name: "pods"}, "a=b", ""); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if took := time.Since(start); took < 250*time.Millisecond {
		t.Fatalf("8 requests finished in %v: the limiter isn't applied to Table requests", took)
	}
}

// The production budget must not slow a normal command: a `rel` is ~40 requests at once, which
// fits inside the burst. (client-go's default of 5/10 would take about 6 s for the same.)
func TestTypicalFanOutIsNotThrottled(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"kind":"Table","apiVersion":"meta.k8s.io/v1","columnDefinitions":[],"rows":[]}`))
	}))
	defer srv.Close()

	c := &Client{Namespace: "ns", Config: &rest.Config{Host: srv.URL}, HTTP: srv.Client(),
		Limiter: flowcontrol.NewTokenBucketRateLimiter(rateQPS, rateBurst)}

	start := time.Now()
	var wg sync.WaitGroup
	for i := 0; i < 40; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := c.GetTable(context.Background(), Resource{Version: "v1", Name: "pods"}, "a=b", ""); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if took := time.Since(start); took > time.Second {
		t.Fatalf("40 requests took %v: the budget is throttling normal use", took)
	}
}
