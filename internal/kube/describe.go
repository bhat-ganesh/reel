package kube

import (
	"k8s.io/kubectl/pkg/describe"
)

// DescribePod renders exactly what `kubectl describe pod` prints.
func (c *Client) DescribePod(name string) (string, error) {
	d := &describe.PodDescriber{Interface: c.CS}
	return d.Describe(c.Namespace, name, describe.DescriberSettings{ShowEvents: true, ChunkSize: 500})
}
