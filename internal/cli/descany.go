package cli

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/yaml"

	"github.com/bhat-ganesh/reel/internal/kube"
	"github.com/bhat-ganesh/reel/internal/ui"
)

// descAny is `reel desc` with no arguments: pick a resource type from the release,
// then one object of that type, then describe it.
func (a *app) descAny(ctx context.Context, c *kube.Client, rel string) error {
	tables, sc, err := a.scopedTables(ctx, c, rel, "")
	if err != nil {
		return err
	}
	tables = sc.dropFinishedRows(tables)
	if !a.everything {
		tables = hideIdleReplicaSets(tables)
	}
	if len(tables) == 0 {
		return sc.noneErr("resources")
	}
	types := make([]string, len(tables))
	for i, t := range tables {
		types[i] = fmt.Sprintf("%-26s (%d)", t.Resource.Name, len(t.Rows))
	}
	ti, err := ui.Pick("describe what", types, "")
	if err != nil {
		return err
	}
	t := tables[ti]
	names := make([]string, len(t.Rows))
	for i, r := range t.Rows {
		names[i] = kube.RowMeta(r).Name
	}
	ni, err := ui.Pick(t.Resource.Obj, names, "")
	if err != nil {
		return err
	}
	return a.describeObject(ctx, c, t.Resource, names[ni])
}

// describeObject: pods keep the compact view (-e for kubectl's); types kubectl can
// describe use kubectl's output; anything else (CRDs) gets a generic view.
func (a *app) describeObject(ctx context.Context, c *kube.Client, r kube.Resource, name string) error {
	if r.Obj == "pod" {
		pod, err := c.CS.CoreV1().Pods(c.Namespace).Get(ctx, name, metav1.GetOptions{})
		if err != nil {
			return err
		}
		if a.everything {
			return printKubectlDescribe(c.DescribePod(name))
		}
		return describePod(ctx, c, pod)
	}
	obj, err := c.GetObject(ctx, r, name)
	if err != nil {
		return err
	}
	kind, _ := obj["kind"].(string)
	if out, ok, err := c.DescribeKnown(schema.GroupKind{Group: r.Group, Kind: kind}, name); ok {
		if r.Obj == "secret" {
			fmt.Fprintln(os.Stderr, ui.Dim("🔒 values hidden; reel desc -x decodes them"))
		}
		return printKubectlDescribe(out, err)
	}
	return a.describeGeneric(ctx, c, r, kind, obj)
}

// descSecrets is `reel desc -x`: pick one of the release's Secrets and show its decoded values.
func (a *app) descSecrets(ctx context.Context, c *kube.Client, rel string) error {
	tables, sc, err := a.scopedTables(ctx, c, rel, "")
	if err != nil {
		return err
	}
	var names []string
	for _, t := range sc.dropFinishedRows(tables) {
		if t.Resource.Obj == "secret" {
			for _, r := range t.Rows {
				names = append(names, kube.RowMeta(r).Name)
			}
		}
	}
	if len(names) == 0 {
		return fmt.Errorf("no secrets found for %q in %s/%s", rel, c.Context, c.Namespace)
	}
	i, err := ui.Pick("secret", names, "")
	if err != nil {
		return err
	}
	sec, err := c.CS.CoreV1().Secrets(c.Namespace).Get(ctx, names[i], metav1.GetOptions{})
	if err != nil {
		return err
	}
	fmt.Fprintln(os.Stderr, ui.Dim("🔓 decoded values below, mind your scrollback and screen shares"))
	fmt.Print(renderSecret(sec))
	return nil
}

// renderSecret prints a Secret with its values decoded. Binary values show only their size.
func renderSecret(s *corev1.Secret) string {
	var b strings.Builder
	fmt.Fprintf(&b, "🔓 %s %s  %s\n", ui.Bold("Secret:"), s.Name, ui.Dim("(type "+string(s.Type)+")"))
	fmt.Fprintf(&b, "%s %s   %s %s\n", ui.Bold("Namespace:"), s.Namespace, ui.Bold("Age:"), ui.Age(s.CreationTimestamp.Time))
	keys := make([]string, 0, len(s.Data))
	for k := range s.Data {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	if len(keys) == 0 {
		b.WriteString("\n📭 no data\n")
	}
	for _, k := range keys {
		v := s.Data[k]
		switch {
		case len(v) == 0:
			fmt.Fprintf(&b, "\n%s %s\n", ui.Bold(k+":"), ui.Dim("<empty>"))
		case !utf8.Valid(v) || bytes.IndexByte(v, 0) >= 0:
			fmt.Fprintf(&b, "\n%s %s\n", ui.Bold(k+":"), ui.Dim(fmt.Sprintf("<binary, %d bytes>", len(v))))
		case bytes.IndexByte(v, '\n') >= 0:
			fmt.Fprintf(&b, "\n%s\n", ui.Bold(k+":"))
			for _, l := range strings.Split(strings.TrimRight(string(v), "\n"), "\n") {
				fmt.Fprintf(&b, "  %s\n", l)
			}
		default:
			fmt.Fprintf(&b, "\n%s %s\n", ui.Bold(k+":"), v)
		}
	}
	return b.String()
}

func printKubectlDescribe(out string, err error) error {
	if err != nil {
		return err
	}
	for _, line := range strings.SplitAfter(out, "\n") {
		fmt.Print(ui.DescribeLine(strings.TrimSuffix(line, "\n")))
		if strings.HasSuffix(line, "\n") {
			fmt.Println()
		}
	}
	return nil
}

// describeGeneric prints header, labels, spec, status conditions and events for any object.
func (a *app) describeGeneric(ctx context.Context, c *kube.Client, r kube.Resource, kind string, obj map[string]any) error {
	evCh := make(chan []corev1.Event, 1)
	meta, _ := obj["metadata"].(map[string]any)
	name, _ := meta["name"].(string)
	go func() {
		evs, _ := c.ObjectEvents(ctx, kind, name)
		evCh <- evs
	}()

	apiVersion, _ := obj["apiVersion"].(string)
	fmt.Printf("🔍 %s %s  %s\n", ui.Bold(kind+":"), name, ui.Dim(apiVersion))
	head := []string{ui.Bold("Namespace:") + " " + c.Namespace}
	if ts, _ := meta["creationTimestamp"].(string); ts != "" {
		if t, err := time.Parse(time.RFC3339, ts); err == nil {
			head = append(head, ui.Bold("Age:")+" "+ui.Age(t))
		}
	}
	if owners, _ := meta["ownerReferences"].([]any); len(owners) > 0 {
		var o []string
		for _, x := range owners {
			m, _ := x.(map[string]any)
			o = append(o, fmt.Sprint(m["kind"])+"/"+fmt.Sprint(m["name"]))
		}
		head = append(head, ui.Bold("Owner:")+" "+strings.Join(o, ", "))
	}
	fmt.Println(strings.Join(head, "   "))

	if l, _ := meta["labels"].(map[string]any); len(l) > 0 {
		fmt.Printf("\n%s\n", ui.Bold("🏷️  Labels"))
		printKV(l, 0)
	}
	if an, _ := meta["annotations"].(map[string]any); len(an) > 0 {
		short := map[string]any{}
		for k, v := range an {
			if k == "kubectl.kubernetes.io/last-applied-configuration" {
				continue
			}
			s := fmt.Sprint(v)
			if len(s) > 100 {
				s = s[:100] + "…"
			}
			short[k] = s
		}
		if len(short) > 0 {
			fmt.Printf("\n%s\n", ui.Bold("📎 Annotations"))
			printKV(short, 0)
		}
	}

	var rest []string
	for k := range obj {
		switch k {
		case "apiVersion", "kind", "metadata", "status", "spec":
		default:
			rest = append(rest, k)
		}
	}
	sort.Strings(rest)
	for _, k := range append([]string{"spec"}, rest...) {
		v, ok := obj[k]
		if !ok {
			continue
		}
		b, err := yaml.Marshal(v)
		if err != nil {
			continue
		}
		fmt.Printf("\n%s\n%s", ui.Bold("📋 "+strings.ToUpper(k[:1])+k[1:]), indent(ui.YAML(string(b))))
	}

	if st, _ := obj["status"].(map[string]any); len(st) > 0 {
		fmt.Printf("\n%s\n", ui.Bold("✅ Status"))
		type cond struct {
			m      map[string]any
			parent string
		}
		var conds []cond
		list, _ := st["conditions"].([]any)
		for _, x := range list {
			m, _ := x.(map[string]any)
			conds = append(conds, cond{m: m})
		}
		flattened := false
		// Gateway API keeps conditions per parent: status.parents[].conditions
		parents, _ := st["parents"].([]any)
		for _, p := range parents {
			pm, _ := p.(map[string]any)
			ref, _ := pm["parentRef"].(map[string]any)
			list, _ := pm["conditions"].([]any)
			for _, x := range list {
				m, _ := x.(map[string]any)
				conds = append(conds, cond{m: m, parent: str(ref["name"])})
				flattened = true
			}
		}
		if len(conds) > 0 {
			rows := [][]string{{"TYPE", "STATUS", "REASON", "MESSAGE"}}
			for _, cd := range conds {
				typ, status := fmt.Sprint(cd.m["type"]), fmt.Sprint(cd.m["status"])
				label := typ
				if cd.parent != "" {
					label += ui.Dim(" (" + cd.parent + ")")
				}
				rows = append(rows, []string{label, conditionColor(typ, status), str(cd.m["reason"]), str(cd.m["message"])})
			}
			ui.Table(os.Stdout, rows)
		}
		others := map[string]any{}
		for k, v := range st {
			if k != "conditions" && !(k == "parents" && flattened) {
				others[k] = v
			}
		}
		if len(others) > 0 {
			if b, err := yaml.Marshal(others); err == nil {
				fmt.Print(indent(ui.YAML(string(b))))
			}
		}
	}

	fmt.Printf("\n%s\n", ui.Bold("📜 Events"))
	printEvents(<-evCh, 0)
	return nil
}

func str(v any) string {
	if v == nil {
		return ""
	}
	return strings.ReplaceAll(fmt.Sprint(v), "\n", " ")
}

func indent(s string) string {
	lines := strings.SplitAfter(strings.TrimRight(s, "\n"), "\n")
	for i := range lines {
		lines[i] = "  " + lines[i]
	}
	return strings.Join(lines, "") + "\n"
}

func printKV(m map[string]any, _ int) {
	keys := make([]string, 0, len(m))
	w := 0
	for k := range m {
		keys = append(keys, k)
		w = max(w, len(k))
	}
	sort.Strings(keys)
	for _, k := range keys {
		fmt.Printf("  %s %s\n", ui.Dim(fmt.Sprintf("%-*s", w, k)), fmt.Sprint(m[k]))
	}
}

// conditionColor: True is good except for conditions that name a problem.
func conditionColor(typ, status string) string {
	bad := false
	for _, w := range []string{"Fail", "Degraded", "Stalled", "Pressure", "Error", "Unavailable", "Reconciling"} {
		if strings.Contains(typ, w) {
			bad = true
		}
	}
	switch {
	case status == "Unknown":
		return ui.Yellow(status)
	case (status == "True") != bad:
		return ui.Green(status)
	}
	return ui.Red(status)
}
