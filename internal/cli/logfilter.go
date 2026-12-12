package cli

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"strings"
	"unicode"

	"github.com/bhat-ganesh/reel/internal/ui"
)

// logFilter is `reel logs --grep`: keep (or with --invert, drop) lines matching a regexp.
// A nil *logFilter keeps everything, so callers don't need to special-case "no filter".
type logFilter struct {
	re      *regexp.Regexp
	pattern string
	ci      bool // smart-case turned on case-insensitive matching
	invert  bool
}

func newLogFilter(pattern string, invert bool) (*logFilter, error) {
	if pattern == "" {
		if invert {
			return nil, errors.New("--invert needs --grep")
		}
		return nil, nil
	}
	f := &logFilter{pattern: pattern, ci: smartCaseInsensitive(pattern), invert: invert}
	expr := pattern
	if f.ci {
		expr = "(?i)" + expr
	}
	re, err := regexp.Compile(expr)
	if err != nil {
		// the (?i) prefix is ours, not theirs: keep it out of the message
		return nil, fmt.Errorf("--grep %q: %s", pattern, strings.Replace(err.Error(), "`(?i)", "`", 1))
	}
	f.re = re
	return f, nil
}

// smartCaseInsensitive: a pattern with no uppercase letters matches any case ("error" finds
// ERROR and Error); one with an uppercase letter is exact. Escapes like \S don't count.
func smartCaseInsensitive(p string) bool {
	esc := false
	for _, r := range p {
		switch {
		case esc:
			esc = false
		case r == '\\':
			esc = true
		case unicode.IsUpper(r):
			return false
		}
	}
	return true
}

// keep reports whether a plain (uncolored) log line passes the filter.
func (f *logFilter) keep(line string) bool {
	if f == nil {
		return true
	}
	return f.re.MatchString(line) != f.invert
}

// render colors a kept line and highlights the matches (not when inverting: nothing matched).
func (f *logFilter) render(line string) string {
	if !ui.Color {
		return line
	}
	out := ui.LogLine(line)
	if f != nil && !f.invert {
		out = ui.Highlight(out, f.re)
	}
	return out
}

// announce tells the person what is being filtered, once, on stderr. Following with a
// filter that hasn't matched yet is silent, which otherwise looks like a hang.
func (f *logFilter) announce(follow bool) {
	if f == nil {
		return
	}
	verb, mode := "showing", "searching"
	if f.invert {
		verb = "hiding"
	}
	tail := ""
	if follow {
		mode, tail = "following", " · Ctrl-C to stop"
	}
	flags := ""
	if f.ci {
		flags = "i"
	}
	fmt.Fprintln(os.Stderr, ui.Dim(fmt.Sprintf("🔎 %s, %s lines matching /%s/%s%s", mode, verb, f.pattern, flags, tail)))
}

// pumpLines copies log lines to stdout, filtering and coloring them. It flushes whenever the
// input has nothing more buffered, so following stays live.
func pumpLines(r io.Reader, f *logFilter) error {
	br := bufio.NewReaderSize(r, 64<<10)
	w := bufio.NewWriterSize(os.Stdout, 32<<10)
	defer func() { _ = w.Flush() }()
	for {
		line, err := br.ReadString('\n')
		if line != "" {
			if text := strings.TrimRight(line, "\r\n"); f.keep(text) {
				_, _ = w.WriteString(f.render(text))
				_ = w.WriteByte('\n')
			}
		}
		if br.Buffered() == 0 {
			_ = w.Flush()
		}
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
	}
}
