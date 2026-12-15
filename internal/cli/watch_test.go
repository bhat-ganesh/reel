package cli

import (
	"testing"

	"github.com/bhat-ganesh/reel/internal/kube"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func podTable(rows ...[]interface{}) *kube.Table {
	t := &kube.Table{Columns: []metav1.TableColumnDefinition{{Name: "Name"}, {Name: "Ready"}, {Name: "Status"}, {Name: "Restarts"}, {Name: "Age"}}}
	for _, r := range rows {
		t.Rows = append(t.Rows, metav1.TableRow{Cells: r})
	}
	return t
}

func TestPodSigs(t *testing.T) {
	a := podTable([]interface{}{"p1", "1/1", "Running", "0", "5m"}, []interface{}{"p2", "1/1", "Running", "1 (3m ago)", "9m"})
	sigs, ch := podSigs(a, nil)
	if len(ch) != 0 {
		t.Fatalf("first frame must flag nothing, got %v", ch)
	}
	// only AGE and the "(…ago)" text move: nothing changed
	b := podTable([]interface{}{"p1", "1/1", "Running", "0", "5m2s"}, []interface{}{"p2", "1/1", "Running", "1 (3m2s ago)", "9m2s"})
	if _, ch = podSigs(b, sigs); len(ch) != 0 {
		t.Fatalf("age drift flagged: %v", ch)
	}
	// p1 restarts, p3 appears
	c := podTable([]interface{}{"p1", "1/1", "Running", "1 (2s ago)", "6m"}, []interface{}{"p2", "1/1", "Running", "1 (3m ago)", "10m"}, []interface{}{"p3", "0/1", "Pending", "0", "1s"})
	if _, ch = podSigs(c, sigs); !ch["p1"] || !ch["p3"] || ch["p2"] {
		t.Fatalf("want p1,p3 flagged, got %v", ch)
	}
}

func TestAddUsageColumns(t *testing.T) {
	tb := podTable([]interface{}{"p1", "1/1", "Running", "0", "5m"}, []interface{}{"p2", "1/1", "Running", "0", "1m"})
	addUsageColumns(tb, map[string]kube.Usage{"p1": {MilliCPU: 51, Mem: 480 << 20}})
	if got := tb.Columns[5].Name + tb.Columns[6].Name; got != "CPUMEM" {
		t.Fatalf("columns after AGE, got %q", got)
	}
	if tb.Rows[0].Cells[5] != "51m" || tb.Rows[0].Cells[6] != "480Mi" {
		t.Fatalf("p1 cells %v", tb.Rows[0].Cells)
	}
	if tb.Rows[1].Cells[5] != "-" || tb.Rows[1].Cells[6] != "-" {
		t.Fatalf("p2 without a sample should be '-', got %v", tb.Rows[1].Cells)
	}
}
