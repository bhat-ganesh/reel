// Package ui: colors, tables, fuzzy pickers and confirmations. Kept tiny on purpose.
package ui

import (
	"bufio"
	"errors"
	"fmt"
	"hash/fnv"
	"io"
	"os"
	"os/signal"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"golang.org/x/term"
	"k8s.io/apimachinery/pkg/util/duration"
)

var Color = os.Getenv("NO_COLOR") == "" && term.IsTerminal(int(os.Stdout.Fd()))

// SetColor applies --color: "always" keeps color when piped, "never" drops it, "auto" (the
// default) colors only when stdout is a terminal and NO_COLOR is unset.
func SetColor(mode string) error {
	switch strings.ToLower(mode) {
	case "", "auto":
	case "always", "yes", "true":
		Color = true
	case "never", "no", "false":
		Color = false
	default:
		return fmt.Errorf("--color: want auto, always or never, got %q", mode)
	}
	return nil
}

func paint(code, s string) string {
	if !Color {
		return s
	}
	return "\x1b[" + code + "m" + s + "\x1b[0m"
}

func Bold(s string) string    { return paint("1", s) }
func Dim(s string) string     { return paint("2", s) }
func Cyan(s string) string    { return paint("36", s) }
func Green(s string) string   { return paint("32", s) }
func Yellow(s string) string  { return paint("33", s) }
func Red(s string) string     { return paint("31", s) }
func Magenta(s string) string { return paint("35", s) }
func Blue(s string) string    { return paint("34", s) }

var ansiRe = regexp.MustCompile(`\x1b\[[0-9;?]*[A-Za-z]`)

// Strip removes ANSI color codes.
func Strip(s string) string { return ansiRe.ReplaceAllString(s, "") }

// Pad right-pads a (possibly colored) string to a visible width.
func Pad(colored, plain string, w int) string {
	if n := utf8.RuneCountInString(plain); n < w {
		return colored + strings.Repeat(" ", w-n)
	}
	return colored
}

// Ready colors "ready/total": green when all ready, yellow/red otherwise.
func Ready(r, t int) string {
	s := fmt.Sprintf("%d/%d", r, t)
	switch {
	case t > 0 && r == t:
		return Green(s)
	case r == 0 && t > 0:
		return Red(s)
	}
	return Yellow(s)
}

// ReadyCell colors a server-rendered "1/2" READY cell.
func ReadyCell(s string) string {
	var r, t int
	if n, _ := fmt.Sscanf(s, "%d/%d", &r, &t); n == 2 {
		if r == t {
			return Green(s)
		}
		if r == 0 {
			return Red(s)
		}
		return Yellow(s)
	}
	return s
}

// Restarts highlights non-zero restart counts.
func Restarts(s string, n int32) string {
	if n > 0 {
		return Yellow(s)
	}
	return Dim(s)
}

// RestartsCell colors a server-rendered RESTARTS cell ("0", "3 (5m ago)").
func RestartsCell(s string) string {
	if strings.HasPrefix(s, "0") || s == "" {
		return Dim(s)
	}
	return Yellow(s)
}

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
	case "running", "deployed", "succeeded", "active", "bound", "true":
		return Green(s)
	case "completed", "normal", "superseded":
		return Dim(s)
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

// Table writes aligned columns (3-space gutter); the first row is the header.
// Widths use visible characters, so colored cells line up.
func Table(w io.Writer, rows [][]string) {
	var widths []int
	vis := make([][]int, len(rows))
	for i, r := range rows {
		vis[i] = make([]int, len(r))
		for j, c := range r {
			n := utf8.RuneCountInString(Strip(c))
			vis[i][j] = n
			if j >= len(widths) {
				widths = append(widths, 0)
			}
			widths[j] = max(widths[j], n)
		}
	}
	var b strings.Builder
	for i, r := range rows {
		for j, c := range r {
			if i == 0 {
				c = Bold(c)
			}
			b.WriteString(c)
			if j < len(r)-1 {
				b.WriteString(strings.Repeat(" ", widths[j]-vis[i][j]+3))
			}
		}
		b.WriteByte('\n')
	}
	_, _ = io.WriteString(w, b.String())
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

// readLine reads one answer; Ctrl-C (or EOF) aborts.
func readLine(prompt string) (string, bool) {
	fmt.Fprint(os.Stderr, prompt)
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt)
	defer signal.Stop(sig)
	type res struct {
		s   string
		err error
	}
	ch := make(chan res, 1)
	go func() {
		s, err := bufio.NewReader(os.Stdin).ReadString('\n')
		ch <- res{s, err}
	}()
	select {
	case <-sig:
		fmt.Fprintln(os.Stderr)
		return "", false
	case r := <-ch:
		if r.err != nil && r.s == "" {
			fmt.Fprintln(os.Stderr)
			return "", false
		}
		return strings.TrimSpace(r.s), true
	}
}

// Confirm asks y/N. Ctrl-C or anything but y/yes is a no.
func Confirm(prompt string) bool {
	a, ok := readLine(prompt + " [y/N] ")
	a = strings.ToLower(a)
	return ok && (a == "y" || a == "yes")
}

// ConfirmTyped requires typing want exactly.
func ConfirmTyped(prompt, want string) bool {
	a, ok := readLine(prompt)
	return ok && a == want
}
