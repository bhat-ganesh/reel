package release

import (
	"time"

	"helm.sh/helm/v4/pkg/action"
	helmkube "helm.sh/helm/v4/pkg/kube"
	"k8s.io/cli-runtime/pkg/genericclioptions"

	"github.com/bhat-ganesh/reel/internal/kube"
)

// Writes go through the real Helm SDK: hooks, new revisions and waits behave
// exactly like `helm rollback` / `helm uninstall`, without needing the helm binary.

func init() {
	// Helm's SDK names its server-side-apply field manager after the running binary.
	// Releases were applied by "helm", so acting as "reel" makes a rollback fight Helm
	// over field ownership ("Apply failed with N conflicts: conflicts with \"helm\"").
	// reel performs exactly what `helm rollback` would, so it uses the same identity.
	helmkube.ManagedFieldsManager = "helm"
}

func helmConfig(context, namespace string) (*action.Configuration, error) {
	flags := genericclioptions.NewConfigFlags(true)
	flags.Context, flags.Namespace = &context, &namespace
	cfg := new(action.Configuration)
	if err := cfg.Init(flags, namespace, "secret"); err != nil {
		return nil, err
	}
	return cfg, nil
}

func strategy(wait bool) helmkube.WaitStrategy {
	if wait {
		return helmkube.StatusWatcherStrategy
	}
	return helmkube.HookOnlyStrategy
}

func (Helm) Rollback(c *kube.Client, name string, rev int, wait bool, timeout time.Duration) error {
	cfg, err := helmConfig(c.Context, c.Namespace)
	if err != nil {
		return err
	}
	rb := action.NewRollback(cfg)
	rb.Version, rb.Timeout, rb.WaitStrategy = rev, timeout, strategy(wait)
	return rb.Run(name)
}

func (Helm) Delete(c *kube.Client, name string, wait bool, timeout time.Duration) error {
	cfg, err := helmConfig(c.Context, c.Namespace)
	if err != nil {
		return err
	}
	u := action.NewUninstall(cfg)
	u.Timeout, u.WaitStrategy = timeout, strategy(wait)
	_, err = u.Run(name)
	return err
}
