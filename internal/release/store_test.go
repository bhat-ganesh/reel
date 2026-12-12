package release

import (
	"bytes"
	"compress/gzip"
	"encoding/base64"
	"testing"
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
		if r.Name != "web" || r.Version != 3 || r.Info.Status != "deployed" || r.Chart.Metadata.Version != "1.2.0" || r.Manifest != "kind: Pod" {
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
