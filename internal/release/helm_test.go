package release

import (
	"bytes"
	"compress/gzip"
	"encoding/base64"
	"strconv"
	"testing"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func encode(t *testing.T, js string, gz bool) []byte {
	t.Helper()
	b := []byte(js)
	if gz {
		var buf bytes.Buffer
		w := gzip.NewWriter(&buf)
		_, _ = w.Write(b)
		_ = w.Close()
		b = buf.Bytes()
	}
	return []byte(base64.StdEncoding.EncodeToString(b))
}

func TestDecode(t *testing.T) {
	js := `{"name":"web","version":3,"info":{"status":"deployed"},"chart":{"metadata":{"name":"app","version":"1.2.0"}},"config":{"a":1},"manifest":"kind: Pod"}`
	for _, gz := range []bool{true, false} {
		r, err := decode(encode(t, js, gz))
		if err != nil {
			t.Fatalf("gz=%v: %v", gz, err)
		}
		if r.Name != "web" || r.Revision != 3 || r.Status != "deployed" || r.Package != "app-1.2.0" || r.Manifest != "kind: Pod" {
			t.Fatalf("gz=%v: bad decode %+v", gz, r)
		}
	}
}

func TestMerge(t *testing.T) {
	base := map[string]any{"a": 1, "nested": map[string]any{"x": 1, "y": 2}, "gone": true}
	over := map[string]any{"nested": map[string]any{"y": 3}, "gone": nil, "b": "new"}
	m := Merge(base, over)
	n := m["nested"].(map[string]any)
	if m["a"] != 1 || m["b"] != "new" || n["x"] != 1 || n["y"] != 3 {
		t.Fatalf("bad merge: %v", m)
	}
	if _, ok := m["gone"]; ok {
		t.Fatal("null should delete key")
	}
	if base["nested"].(map[string]any)["y"] != 2 {
		t.Fatal("base mutated")
	}
}

func TestUpdatedAt(t *testing.T) {
	created := time.Unix(1_800_000_000, 0)
	for name, c := range map[string]struct {
		modified, want time.Time
	}{
		"copied from the previous revision": {created.Add(-time.Hour), created},
		"status changed after creation":     {created.Add(time.Minute), created.Add(time.Minute)},
	} {
		m := metav1.ObjectMeta{CreationTimestamp: metav1.Time{Time: created}, Labels: map[string]string{"modifiedAt": strconv.FormatInt(c.modified.Unix(), 10)}}
		if got := updatedAt(m); !got.Equal(c.want) {
			t.Errorf("%s: got %v want %v", name, got, c.want)
		}
	}
	if got := updatedAt(metav1.ObjectMeta{CreationTimestamp: metav1.Time{Time: created}}); !got.Equal(created) {
		t.Errorf("no label: got %v", got)
	}
}
