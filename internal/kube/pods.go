package kube

import (
	"context"
	"sort"
	"sync"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// Pods lists pods matching any of the selectors (merged, oldest first).
func (c *Client) Pods(ctx context.Context, selectors []string) ([]corev1.Pod, error) {
	lists := make([][]corev1.Pod, len(selectors))
	errs := make([]error, len(selectors))
	var wg sync.WaitGroup
	for i, s := range selectors {
		wg.Add(1)
		go func(i int, s string) {
			defer wg.Done()
			l, err := c.CS.CoreV1().Pods(c.Namespace).List(ctx, metav1.ListOptions{LabelSelector: s})
			if err != nil {
				errs[i] = err
				return
			}
			lists[i] = l.Items
		}(i, s)
	}
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			return nil, err
		}
	}
	seen := map[string]bool{}
	var out []corev1.Pod
	for _, l := range lists {
		for _, p := range l {
			if !seen[string(p.UID)] {
				seen[string(p.UID)] = true
				out = append(out, p)
			}
		}
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].CreationTimestamp.Before(&out[j].CreationTimestamp)
	})
	return out, nil
}

// Restarts sums container restarts.
func Restarts(p *corev1.Pod) int32 {
	var n int32
	for _, s := range p.Status.ContainerStatuses {
		n += s.RestartCount
	}
	return n
}

// Ready returns "ready/total" containers.
func Ready(p *corev1.Pod) (int, int) {
	r := 0
	for _, s := range p.Status.ContainerStatuses {
		if s.Ready {
			r++
		}
	}
	return r, len(p.Spec.Containers)
}

// Status mimics kubectl's STATUS column (waiting/terminated reasons win over phase).
func Status(p *corev1.Pod) string {
	if p.DeletionTimestamp != nil {
		return "Terminating"
	}
	for _, s := range p.Status.InitContainerStatuses {
		if s.State.Waiting != nil && s.State.Waiting.Reason != "" && s.State.Waiting.Reason != "PodInitializing" {
			return "Init:" + s.State.Waiting.Reason
		}
		if s.State.Terminated != nil && s.State.Terminated.ExitCode != 0 {
			return "Init:Error"
		}
	}
	for _, s := range p.Status.ContainerStatuses {
		if s.State.Waiting != nil && s.State.Waiting.Reason != "" {
			return s.State.Waiting.Reason
		}
		if s.State.Terminated != nil && s.State.Terminated.Reason != "" {
			return s.State.Terminated.Reason
		}
	}
	if p.Status.Reason != "" {
		return p.Status.Reason
	}
	return string(p.Status.Phase)
}

// DefaultContainer honours kubectl's default-container annotation.
func DefaultContainer(p *corev1.Pod) string {
	if c := p.Annotations["kubectl.kubernetes.io/default-container"]; c != "" {
		return c
	}
	if len(p.Spec.Containers) == 1 {
		return p.Spec.Containers[0].Name
	}
	return ""
}
