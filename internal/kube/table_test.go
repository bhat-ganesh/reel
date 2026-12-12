package kube

import "testing"

func TestParseResource(t *testing.T) {
	r, err := ParseResource("gateway.envoyproxy.io/v1alpha1/backendtrafficpolicies")
	if err != nil || r.Group != "gateway.envoyproxy.io" || r.Version != "v1alpha1" || r.Kind != "backendtrafficpolicy" {
		t.Fatalf("got %+v %v", r, err)
	}
	r, err = ParseResource("v1/services")
	if err != nil || r.Group != "" || r.Kind != "service" {
		t.Fatalf("got %+v %v", r, err)
	}
	if _, err := ParseResource("nope"); err == nil {
		t.Fatal("want error")
	}
}
