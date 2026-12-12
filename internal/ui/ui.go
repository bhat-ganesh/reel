// Package ui: colors, tables, fuzzy pickers and confirmations. Kept tiny on purpose.
package ui

import (
	"bufio"
	"errors"
	"fmt"
	"hash/fnv"
	"io"
	"os"
	"strings"
	"text/tabwriter"
	"time"

	"golang.org/x/term"
	"k8s.io/apimachinery/pkg/util/duration"
)

var Color = os.Getenv("NO_COLOR") == "" && term.IsTerminal(int(os.Stdout.Fd()))

func paint(code, s string) string {
	if !Color {
		return s
	}
	return "\x1b[" + code + "m" + s + "\x1b[0m"
}

func Bold(s string) string   { return paint("1", s) }
func Dim(s string) string    { return paint("2", s) }
func Cyan(s string) string   { return paint("36", s) }
func Green(s string) string  { return paint("32", s) }
func Yellow(s string) string { return paint("33", s) }
func Red(s string) string    { return paint("31", s) }

var palette = []string{"31", "32", "33", "34", "35", "36", "91", "92", "93", "94", "95", "96"}

// Hashed picks a stable color per string (log prefixes).
func Hashed(s string) string {
	h := fnv.New32a()
	h.Write([]byte(s))
	return paint(palette[h.Sum32()%uint32(len(palette))], s)
}

// Status colors common k8s/helm states.
func Status(s string) string {
	switch strings.ToLower(s) {
	case "running", "deployed", "succeeded", "completed", "active", "normal":
		return Green(s)
	case "pending", "pending-install", "pending-upgrade", "pending-rollback", "containercreating", "podinitializing", "terminating", "uninstalling":
		return Yellow(s)
	case "failed", "error", "crashloopbackoff", "imagepullbackoff", "errimagepull", "oomkilled", "warning", "evicted":
		return Red(s)
	}
	return s
}

func Age(t time.Time) string {
	if t.IsZero() {
		return "<unknown>"
	}
	return duration.HumanDuration(time.Since(t))
}

// Table writes aligned columns; the first row is the header.
func Table(w io.Writer, rows [][]string) {
	tw := tabwriter.NewWriter(w, 0, 0, 3, ' ', 0)
	for i, r := range rows {
		line := strings.Join(r, "\t")
		if i == 0 {
			line = Bold(line)
		}
		_, _ = fmt.Fprintln(tw, line)
	}
	_ = tw.Flush()
}

var ErrAborted = errors.New("aborted")

// Interactive reports whether we can show a picker / prompt.
func Interactive() bool {
	return term.IsTerminal(int(os.Stdin.Fd())) && term.IsTerminal(int(os.Stderr.Fd()))
}

// Pick fuzzy-selects one item. A single item is returned without prompting;
// with a query and exactly one match, that match is returned directly.
func Pick(prompt string, items []string, query string) (int, error) {
	if len(items) == 0 {
		return -1, errors.New("nothing to pick from")
	}
	if len(items) == 1 {
		return 0, nil
	}
	if query != "" {
		match := -1
		for i, it := range items {
			if strings.Contains(strings.ToLower(it), strings.ToLower(query)) {
				if match >= 0 {
					match = -2
					break
				}
				match = i
			}
		}
		if match >= 0 {
			return match, nil
		}
	}
	if !Interactive() {
		return -1, fmt.Errorf("several %ss match, pass one explicitly:\n  %s", prompt, strings.Join(items, "\n  "))
	}
	idx, err := runPicker(prompt, items, query, false)
	if err != nil {
		return -1, err
	}
	return idx[0], nil
}

// PickMulti fuzzy-selects several (TAB to mark).
func PickMulti(prompt string, items []string) ([]int, error) {
	if len(items) == 0 {
		return nil, errors.New("nothing to pick from")
	}
	if !Interactive() {
		return nil, fmt.Errorf("%s needs a terminal to pick from:\n  %s", prompt, strings.Join(items, "\n  "))
	}
	return runPicker(prompt, items, "", true)
}

func readLine(prompt string) string {
	fmt.Fprint(os.Stderr, prompt)
	s, _ := bufio.NewReader(os.Stdin).ReadString('\n')
	return strings.TrimSpace(s)
}

// Confirm asks y/N.
func Confirm(prompt string) bool {
	a := strings.ToLower(readLine(prompt + " [y/N] "))
	return a == "y" || a == "yes"
}

// ConfirmTyped requires typing want exactly.
func ConfirmTyped(prompt, want string) bool { return readLine(prompt) == want }
