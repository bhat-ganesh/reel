package release

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"sort"
	"strings"

	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/yaml"

	"github.com/bhat-ganesh/reel/internal/kube"
)

// Owned answers "does this object belong to the release?" using the release's
// own manifest (+ hooks) as the source of truth, then following ownerReferences
// for what controllers create (ReplicaSets, Pods, cronjob Jobs, StatefulSet PVCs).
// Labels alone over-match: leftovers from old revisions and other releases that
// reuse the same label values look identical.
type Owned struct {
	objs        map[string]map[string]bool // lowercase kind -> names
	types       map[string]kube.Resource   // group/lowercase kind -> custom resource type seen in the manifest
	pvcPrefixes []pvcPrefix
}

type pvcPrefix struct{ prefix, sts string } // "<claimTemplate>-<statefulset>-"

type manifestDoc struct {
	APIVersion string `json:"apiVersion"`
	Kind       string `json:"kind"`
	Metadata   struct {
		Name string `json:"name"`
	} `json:"metadata"`
	Items []manifestDoc `json:"items"`
	Spec  struct {
		Target struct {
			Name string `json:"name"`
		} `json:"target"`
		VolumeClaimTemplates []struct {
			Metadata struct {
				Name string `json:"name"`
			} `json:"metadata"`
		} `json:"volumeClaimTemplates"`
	} `json:"spec"`
}

func NewOwned(r *Release) *Owned {
	o := &Owned{objs: map[string]map[string]bool{}, types: map[string]kube.Resource{}}
	o.addManifest(r.Manifest)
	for _, h := range r.Hooks {
		o.addManifest(h.Manifest)
	}
	return o
}

func (o *Owned) add(d manifestDoc) {
	if strings.HasSuffix(d.Kind, "List") && len(d.Items) > 0 {
		for _, it := range d.Items {
			o.add(it)
		}
		return
	}
	if d.Kind == "" || d.Metadata.Name == "" {
		return
	}
	k := strings.ToLower(d.Kind)
	if o.objs[k] == nil {
		o.objs[k] = map[string]bool{}
	}
	o.objs[k][d.Metadata.Name] = true
	if gv, err := schema.ParseGroupVersion(d.APIVersion); err == nil && !builtinGroups[gv.Group] {
		key := gv.Group + "/" + k
		if _, ok := o.types[key]; !ok {
			plural, _ := meta.UnsafeGuessKindToResource(gv.WithKind(d.Kind))
			o.types[key] = kube.Resource{Group: gv.Group, Version: gv.Version, Name: plural.Resource, Kind: k, Obj: k}
		}
	}
	if k == "externalsecret" {
		// External Secrets creates the Secret at runtime, with no release labels and no
		// manifest entry: spec.target.name (default: the ExternalSecret's name) is its name.
		n := d.Spec.Target.Name
		if n == "" {
			n = d.Metadata.Name
		}
		if o.objs["secret"] == nil {
			o.objs["secret"] = map[string]bool{}
		}
		o.objs["secret"][n] = true
	}
	if k == "statefulset" {
		for _, t := range d.Spec.VolumeClaimTemplates {
			o.pvcPrefixes = append(o.pvcPrefixes, pvcPrefix{t.Metadata.Name + "-" + d.Metadata.Name + "-", d.Metadata.Name})
		}
	}
}

func (o *Owned) addManifest(m string) {
	r := bufio.NewReader(strings.NewReader(m))
	var doc bytes.Buffer
	flush := func() {
		if len(bytes.TrimSpace(doc.Bytes())) > 0 {
			var d manifestDoc
			if yaml.Unmarshal(doc.Bytes(), &d) == nil {
				o.add(d)
			}
		}
		doc.Reset()
	}
	for {
		line, err := r.ReadString('\n')
		if strings.HasPrefix(line, "---") {
			flush()
		} else {
			doc.WriteString(line)
		}
		if err == io.EOF {
			break
		}
	}
	flush()
}

// builtinGroups are API groups shipped with Kubernetes itself; anything else in a
// manifest is a custom resource.
var builtinGroups = map[string]bool{
	"": true, "apps": true, "batch": true, "autoscaling": true, "policy": true,
	"rbac.authorization.k8s.io": true, "networking.k8s.io": true, "storage.k8s.io": true,
	"apiextensions.k8s.io": true, "admissionregistration.k8s.io": true, "scheduling.k8s.io": true,
	"coordination.k8s.io": true, "certificates.k8s.io": true, "discovery.k8s.io": true,
	"events.k8s.io": true, "node.k8s.io": true, "apiregistration.k8s.io": true,
	"flowcontrol.apiserver.k8s.io": true, "resource.k8s.io": true,
}

// CustomResources returns the custom resource types the manifest (and hooks)
// contain, so a release's CRDs show up without any config. The plural is guessed
// from the kind (as kubectl does without discovery); a wrong guess just 404s and is skipped.
func (o *Owned) CustomResources() []kube.Resource {
	out := make([]kube.Resource, 0, len(o.types))
	for _, r := range o.types {
		out = append(out, r)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Group+out[i].Name < out[j].Group+out[j].Name })
	return out
}

// Names returns manifest object names for a lowercase kind.
func (o *Owned) Names(kind string) map[string]bool { return o.objs[kind] }

// Has reports whether an object (lowercase kind) belongs to the release.
func (o *Owned) Has(kind, name string, labels map[string]string, owners []metav1.OwnerReference) bool {
	_, ok := o.Root(kind, name, labels, owners)
	return ok
}

// Root returns the name of the manifest object an object belongs to: itself, or
// the controller that created it (pod -> rs -> deployment, pod -> job -> cronjob,
// pvc -> statefulset).
func (o *Owned) Root(kind, name string, labels map[string]string, owners []metav1.OwnerReference) (string, bool) {
	if o.objs[kind][name] {
		return name, true
	}
	for _, ref := range owners {
		rk := strings.ToLower(ref.Kind)
		switch rk {
		case "replicaset": // pod -> rs "<deploy>-<pod-template-hash>" -> deployment
			if h := labels["pod-template-hash"]; h != "" {
				if d := strings.TrimSuffix(ref.Name, "-"+h); o.objs["deployment"][d] {
					return d, true
				}
			}
		case "job": // pod -> job "<cronjob>-<schedule-ts>" -> cronjob
			if i := strings.LastIndexByte(ref.Name, '-'); i > 0 && isDigits(ref.Name[i+1:]) && o.objs["cronjob"][ref.Name[:i]] {
				return ref.Name[:i], true
			}
		}
		if o.objs[rk][ref.Name] {
			return ref.Name, true // pod of a StatefulSet/Job, Job of a CronJob, RS of a Deployment
		}
	}
	if kind == "persistentvolumeclaim" {
		for _, p := range o.pvcPrefixes {
			if strings.HasPrefix(name, p.prefix) {
				return p.sts, true
			}
		}
	}
	return "", false
}

// Known reports whether the manifest defines an object with this name.
func (o *Owned) Known(name string) bool {
	for _, names := range o.objs {
		if names[name] {
			return true
		}
	}
	return false
}

func isDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, c := range s {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

// Latest decodes the deployed revision in one call, falling back to the newest revision.
func Latest(ctx context.Context, c *kube.Client, name string) (*Release, error) {
	l, err := c.CS.CoreV1().Secrets(c.Namespace).List(ctx, metav1.ListOptions{LabelSelector: "owner=helm,status=deployed,name=" + name})
	if err != nil {
		return nil, err
	}
	var best []byte
	bestRev := -1
	for _, s := range l.Items {
		var rev int
		_, _ = fmt.Sscan(s.Labels["version"], &rev)
		if rev > bestRev {
			bestRev, best = rev, s.Data["release"]
		}
	}
	if best != nil {
		return decode(best)
	}
	return Get(ctx, c, name, 0)
}
