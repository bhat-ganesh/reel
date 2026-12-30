package release

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/metadata"
	"k8s.io/client-go/rest"

	"github.com/bhat-ganesh/reel/internal/kube"
)

func secret(rev, status string) corev1.Secret {
	return corev1.Secret{ObjectMeta: metav1.ObjectMeta{Labels: map[string]string{"version": rev, "status": status}}}
}

func TestPickCurrent(t *testing.T) {
	for name, c := range map[string]struct {
		items            []corev1.Secret
		deployed, newest string
	}{
		"healthy":        {[]corev1.Secret{secret("3", "deployed")}, "3", "3"},
		"failed upgrade": {[]corev1.Secret{secret("9", "deployed"), secret("10", "failed")}, "9", "10"},
		"old failure":    {[]corev1.Secret{secret("4", "failed"), secret("5", "deployed")}, "5", "5"},
		"first install":  {[]corev1.Secret{secret("1", "pending-install")}, "", "1"},
		"nothing":        {nil, "", ""},
	} {
		d, n := pickCurrent(c.items)
		got := func(s *corev1.Secret) string {
			if s == nil {
				return ""
			}
			return s.Labels["version"]
		}
		if got(d) != c.deployed || got(n) != c.newest {
			t.Errorf("%s: deployed %q newest %q", name, got(d), got(n))
		}
	}
}

func TestMergeListsFirstSourceWins(t *testing.T) {
	now := time.Now()
	got := merge([][]Summary{
		{{Name: "a", Namespace: "x", Revision: 4, Updated: now.Add(-time.Hour)}},
		{{Name: "a", Namespace: "x", Updated: now}, {Name: "b", Namespace: "x", Updated: now}, {Name: "a", Namespace: "y", Updated: now.Add(-2 * time.Hour)}},
	})
	if len(got) != 3 || got[0].Name != "b" || got[1].Revision != 4 || got[2].Namespace != "y" {
		t.Fatalf("%+v", got)
	}
}

type fake struct {
	list []Summary
	err  error
}

func (f fake) List(context.Context, *kube.Client, bool) ([]Summary, error) { return f.list, f.err }

func TestListSurvivesOneBrokenSource(t *testing.T) {
	bad, good := fake{err: errors.New("denied")}, fake{list: []Summary{{Name: "a"}}}
	out, warn, err := List(context.Background(), nil, []Source{bad, good}, false)
	if len(out) != 1 || warn == nil || err != nil {
		t.Fatalf("out=%v warn=%v err=%v", out, warn, err)
	}
	if _, _, err = List(context.Background(), nil, []Source{bad, bad}, false); err == nil {
		t.Fatal("want an error when every source fails")
	}
}

func TestLabelKeys(t *testing.T) {
	got := Labels{Selectors: []string{"app.kubernetes.io/instance={release}", "release={release}", "a=b,app={release}", "x in ({release})"}}.keys()
	if want := []string{"app.kubernetes.io/instance", "release"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v", got)
	}
}

func TestLabelsList(t *testing.T) {
	var mu sync.Mutex
	var queries []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		queries = append(queries, r.URL.Query().Get("labelSelector"))
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		items := ""
		if strings.HasSuffix(r.URL.Path, "/deployments") {
			items = `{"metadata":{"name":"d1","namespace":"ns","creationTimestamp":"2026-01-01T00:00:00Z","labels":{"rel":"plain"},
			  "managedFields":[{"manager":"kubectl","time":"2026-02-01T00:00:00Z"},{"manager":"kcm","subresource":"status","time":"2026-03-01T00:00:00Z"}]}},
			 {"metadata":{"name":"d2","namespace":"ns","creationTimestamp":"2026-01-01T00:00:00Z","labels":{"rel":"charted"},"annotations":{"meta.helm.sh/release-name":"charted"}}}`
		}
		if strings.HasSuffix(r.URL.Path, "/cronjobs") {
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"kind":"Status","apiVersion":"v1","status":"Failure","reason":"Forbidden","code":403}`))
			return
		}
		_, _ = w.Write([]byte(`{"kind":"PartialObjectMetadataList","apiVersion":"meta.k8s.io/v1","metadata":{},"items":[` + items + `]}`))
	}))
	defer srv.Close()
	m, err := metadata.NewForConfig(&rest.Config{Host: srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	got, err := Labels{Selectors: []string{"rel={release}"}}.List(context.Background(), &kube.Client{Namespace: "ns", Meta: m}, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Name != "plain" || got[0].Updated.UTC().Month() != time.February {
		t.Fatalf("want only the non-Helm release, dated by its last spec change: %+v", got)
	}
	if len(queries) != 4 || queries[0] != "rel,app.kubernetes.io/managed-by!=Helm" {
		t.Fatalf("queries: %v", queries)
	}
}

// tracker is a fake Tracker: only List matters here.
type tracker struct {
	fake
	Tracker
}

func (t tracker) List(ctx context.Context, c *kube.Client, all bool) ([]Summary, error) {
	return t.fake.List(ctx, c, all)
}

func TestListWithoutHelmRecords(t *testing.T) {
	// a chart's workload, labelled managed-by=Helm; the server honours the filter
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		items := ""
		if strings.HasSuffix(r.URL.Path, "/deployments") && !strings.Contains(r.URL.Query().Get("labelSelector"), "!=Helm") {
			items = `{"metadata":{"name":"d","namespace":"ns","creationTimestamp":"2026-01-01T00:00:00Z","labels":{"rel":"charted","app.kubernetes.io/managed-by":"Helm"},"annotations":{"meta.helm.sh/release-name":"charted"}}}`
		}
		_, _ = w.Write([]byte(`{"kind":"PartialObjectMetadataList","apiVersion":"meta.k8s.io/v1","metadata":{},"items":[` + items + `]}`))
	}))
	defer srv.Close()
	m, err := metadata.NewForConfig(&rest.Config{Host: srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	c, labels := &kube.Client{Namespace: "ns", Meta: m}, Labels{Selectors: []string{"rel={release}"}}
	for name, tc := range map[string]struct {
		helm fake
		want string
		warn bool
	}{
		"no records (Argo CD rendered the chart)": {fake{}, "charted", false},
		"records can't be read":                   {fake{err: errors.New("secrets is forbidden")}, "charted", true},
		"records exist: stay with the cheap list": {fake{list: []Summary{{Name: "other", Namespace: "ns"}}}, "other", false},
	} {
		out, warn, err := List(context.Background(), c, []Source{tracker{fake: tc.helm}, labels}, false)
		if err != nil || len(out) != 1 || out[0].Name != tc.want || (warn != nil) != tc.warn {
			t.Errorf("%s: out=%+v warn=%v err=%v", name, out, warn, err)
		}
	}
}
