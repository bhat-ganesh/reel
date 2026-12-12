// Package config loads reel's optional YAML config.
//
// Location: $REEL_CONFIG, else $XDG_CONFIG_HOME/reel/config.yaml, else ~/.config/reel/config.yaml.
// A missing file is fine: every field has a sensible default.
package config

import (
	"os"
	"path/filepath"
	"strings"

	"sigs.k8s.io/yaml"
)

// Command is a user-defined shortcut that execs into a release pod,
// e.g. a Rails console: {component: web, command: [bin/rails, console]}.
type Command struct {
	Description string   `json:"description"`
	Component   string   `json:"component"`
	Container   string   `json:"container"`
	Command     []string `json:"command"`
}

type Config struct {
	// Context / Namespace override the kubeconfig's current ones (kubectx/kubens).
	Context   string `json:"context"`
	Namespace string `json:"namespace"`

	// Selectors find a release's objects. "{release}" is replaced by the release name.
	// Each selector is queried and results are merged, so charts using different
	// label conventions (and their sub-charts) are all covered.
	Selectors []string `json:"selectors"`

	// ComponentLabel is the label used by the optional [component] argument.
	ComponentLabel string `json:"componentLabel"`

	// Resources are extra types for `reel res`, as group/version/resource
	// (core types: v1/<resource>). Types missing from the cluster are skipped.
	Resources []string `json:"resources"`

	// Commands become top-level subcommands: `reel <name> <release>`.
	Commands map[string]Command `json:"commands"`
}

func Path() string {
	if p := os.Getenv("REEL_CONFIG"); p != "" {
		return p
	}
	dir := os.Getenv("XDG_CONFIG_HOME")
	if dir == "" {
		home, _ := os.UserHomeDir()
		dir = filepath.Join(home, ".config")
	}
	return filepath.Join(dir, "reel", "config.yaml")
}

func Load() (*Config, error) {
	c := &Config{}
	b, err := os.ReadFile(Path())
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	if len(b) > 0 {
		if err := yaml.Unmarshal(b, c); err != nil {
			return nil, err
		}
	}
	if len(c.Selectors) == 0 {
		c.Selectors = []string{"app.kubernetes.io/instance={release}", "release={release}"}
	}
	if c.ComponentLabel == "" {
		c.ComponentLabel = "app.kubernetes.io/component"
	}
	return c, nil
}

// SelectorsFor returns the label selectors for a release, optionally narrowed to a component.
func (c *Config) SelectorsFor(release, component string) []string {
	out := make([]string, 0, len(c.Selectors))
	for _, s := range c.Selectors {
		s = strings.ReplaceAll(s, "{release}", release)
		if component != "" {
			s += "," + c.ComponentLabel + "=" + component
		}
		out = append(out, s)
	}
	return out
}
