package release

import (
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

const manifest = `---
# Source: app/templates/deploy.yaml
apiVersion: apps/v1
kind: Deployment
metadata:
  name: web
---
apiVersion: apps/v1
kind: StatefulSet
metadata:
  name: db
spec:
  volumeClaimTemplates:
    - metadata:
        name: data
---
apiVersion: batch/v1
kind: CronJobList
items:
  - apiVersion: batch/v1
    kind: CronJob
    metadata:
      name: nightly
---
apiVersion: v1
kind: Service
metadata:
  name: web
`

func owner(kind, name string) []metav1.OwnerReference {
	return []metav1.OwnerReference{{Kind: kind, Name: name}}
}

func TestOwned(t *testing.T) {
	r := &Release{Manifest: manifest}
	r.Hooks = append(r.Hooks, struct {
		Manifest string `json:"manifest"`
	}{Manifest: "kind: Job\nmetadata:\n  name: migrate\n"})
	o := NewOwned(r)

	cases := []struct {
		desc, kind, name string
		labels           map[string]string
		owners           []metav1.OwnerReference
		want             bool
	}{
		{"manifest object", "service", "web", nil, nil, true},
		{"item of a List", "cronjob", "nightly", nil, nil, true},
		{"hook", "job", "migrate", nil, nil, true},
		{"rs of deployment", "replicaset", "web-5f9565f77", nil, owner("Deployment", "web"), true},
		{"pod via rs hash", "pod", "web-5f9565f77-abcde", map[string]string{"pod-template-hash": "5f9565f77"}, owner("ReplicaSet", "web-5f9565f77"), true},
		{"pod of sts", "pod", "db-0", nil, owner("StatefulSet", "db"), true},
		{"job of cronjob", "job", "nightly-29944020", nil, owner("CronJob", "nightly"), true},
		{"pod of cronjob job", "pod", "nightly-29944020-x1", nil, owner("Job", "nightly-29944020"), true},
		{"sts pvc", "persistentvolumeclaim", "data-db-0", nil, nil, true},
		{"leftover from old revision", "service", "old-opensearch", nil, nil, false},
		{"other release's pod sharing labels", "pod", "web2-abc-x", map[string]string{"pod-template-hash": "abc"}, owner("ReplicaSet", "web2-abc"), false},
		{"name prefix is not enough", "deployment", "web-extra", nil, nil, false},
	}
	for _, c := range cases {
		if got := o.Has(c.kind, c.name, c.labels, c.owners); got != c.want {
			t.Errorf("%s: Has(%s/%s)=%v want %v", c.desc, c.kind, c.name, got, c.want)
		}
	}
}

func TestRoot(t *testing.T) {
	o := NewOwned(&Release{Manifest: manifest})
	cases := []struct {
		kind, name string
		labels     map[string]string
		owners     []metav1.OwnerReference
		want       string
	}{
		{"deployment", "web", nil, nil, "web"},
		{"pod", "web-5f9-x", map[string]string{"pod-template-hash": "5f9"}, owner("ReplicaSet", "web-5f9"), "web"},
		{"pod", "nightly-29944020-x1", nil, owner("Job", "nightly-29944020"), "nightly"},
		{"persistentvolumeclaim", "data-db-1", nil, nil, "db"},
	}
	for _, c := range cases {
		if got, ok := o.Root(c.kind, c.name, c.labels, c.owners); !ok || got != c.want {
			t.Errorf("Root(%s/%s) = %q,%v want %q", c.kind, c.name, got, ok, c.want)
		}
	}
}

func TestCustomResources(t *testing.T) {
	r := &Release{Manifest: `apiVersion: v1
kind: Service
metadata: {name: s}
---
apiVersion: gateway.envoyproxy.io/v1alpha1
kind: BackendTrafficPolicy
metadata: {name: p}
---
apiVersion: monitoring.coreos.com/v1
kind: PrometheusRule
metadata: {name: r}
---
apiVersion: monitoring.coreos.com/v1
kind: PrometheusRule
metadata: {name: r2}
---
apiVersion: networking.k8s.io/v1
kind: Ingress
metadata: {name: i}
`}
	got := NewOwned(r).CustomResources()
	if len(got) != 2 {
		t.Fatalf("want 2 custom types (deduped, built-ins excluded), got %+v", got)
	}
	if got[0].Name != "backendtrafficpolicies" || got[0].Group != "gateway.envoyproxy.io" || got[0].Version != "v1alpha1" || got[0].Obj != "backendtrafficpolicy" {
		t.Errorf("first: %+v", got[0])
	}
	if got[1].Name != "prometheusrules" || got[1].Obj != "prometheusrule" {
		t.Errorf("second: %+v", got[1])
	}
}

func TestExternalSecretTargetIsOwned(t *testing.T) {
	o := NewOwned(&Release{Manifest: `apiVersion: external-secrets.io/v1
kind: ExternalSecret
metadata: {name: app-environment}
spec: {target: {name: app-env}}
---
apiVersion: external-secrets.io/v1
kind: ExternalSecret
metadata: {name: other}
spec: {}
`})
	if !o.Names("secret")["app-env"] || !o.Names("secret")["other"] {
		t.Fatalf("secrets created by ExternalSecrets should be owned: %v", o.Names("secret"))
	}
}
