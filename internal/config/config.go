// Package config loads reel's optional YAML config.
//
// Location: $REEL_CONFIG, else $XDG_CONFIG_HOME/reel/config.yaml, else ~/.config/reel/config.yaml.
// A missing file is fine: every field has a sensible default.
package config

import (
	"os"
	"path/filepath"
	"slices"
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
	// TTY defaults to true (shells and consoles need it). Set false for commands that just
	// print: a terminal-less exec is more reliable for large or fast output.
	TTY *bool `json:"tty"`
}

type Config struct {
	// Context / Namespace override the kubeconfig's current context and namespace.
	Context   string `json:"context"`
	Namespace string `json:"namespace"`

	// Selectors find a release's objects. "{release}" is replaced by the release name.
	// Each selector is queried and results are merged, so charts using different
	// label conventions (and their sub-charts) are all covered.
	Selectors []string `json:"selectors"`

	// ComponentLabel is an extra label key that [part] also matches. The two common
	// conventions ("app.kubernetes.io/component" and "component") are always checked.
	ComponentLabel string `json:"componentLabel"`

	// Resources are extra types to show in a release, as group/version/resource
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
	return c, nil
}

// SelectorsFor returns the label selectors that find a release's objects.
func (c *Config) SelectorsFor(release string) []string {
	out := make([]string, 0, len(c.Selectors))
	for _, s := range c.Selectors {
		out = append(out, strings.ReplaceAll(s, "{release}", release))
	}
	return out
}

// ComponentLabels are the label keys [part] is matched against: the standard one, the
// short "component" some charts use, and the configured extra key (if any).
func (c *Config) ComponentLabels() []string {
	keys := []string{"app.kubernetes.io/component", "component"}
	if c.ComponentLabel != "" && !slices.Contains(keys, c.ComponentLabel) {
		keys = append(keys, c.ComponentLabel)
	}
	return keys
}
