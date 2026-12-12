package ui

import (
	"regexp"
	"strings"
)

// Log colorizing adds color to a line without changing its text: levels,
// leading timestamps and JSON keys. Disabled automatically when piping.

var (
	levelRe = regexp.MustCompile(`(?i)\b(fatal|panic|critical|crit|error|err|warning|warn|info|notice|debug|trace)\b`)
	tsRe    = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}[T ]\d{2}:\d{2}:\d{2}(\.\d+)?(Z|[+-]\d{2}:?\d{2})?`)
	keyRe   = regexp.MustCompile(`"([A-Za-z0-9_.@-]+)":`)
)

func levelColor(l string) string {
	switch strings.ToLower(l) {
	case "fatal", "panic", "critical", "crit", "error", "err":
		return "1;31"
	case "warning", "warn":
		return "1;33"
	case "info", "notice":
		return "32"
	}
	return "2"
}

// LogLine colorizes one log line (no trailing newline).
func LogLine(s string) string {
	if !Color || s == "" {
		return s
	}
	if loc := tsRe.FindStringIndex(s); loc != nil {
		s = Dim(s[:loc[1]]) + s[loc[1]:]
	}
	if strings.HasPrefix(strings.TrimSpace(s), "{") || strings.Contains(s, `":`) {
		s = keyRe.ReplaceAllStringFunc(s, func(m string) string { return paint("36", m[:len(m)-1]) + ":" })
	}
	done := false // color only the first level token
	return levelRe.ReplaceAllStringFunc(s, func(m string) string {
		if done {
			return m
		}
		done = true
		return paint(levelColor(m), m)
	})
}

var (
	descKeyRe  = regexp.MustCompile(`^(\s*)([A-Z][A-Za-z0-9 ./-]*):(\s|$)`)
	descWordRe = regexp.MustCompile(`\b(Running|Ready|Succeeded|Completed|True|Pending|Waiting|ContainerCreating|Terminated|False|Failed|Error|CrashLoopBackOff|OOMKilled|BackOff|Unhealthy|Warning|Normal)\b`)
)

// DescribeLine colorizes one line of kubectl-style describe output.
func DescribeLine(s string) string {
	if !Color {
		return s
	}
	if m := descKeyRe.FindStringSubmatchIndex(s); m != nil {
		key := s[m[4]:m[5]]
		if m[3]-m[2] == 0 {
			key = paint("1;36", key) // top-level section
		} else {
			key = Bold(key)
		}
		s = s[:m[4]] + key + s[m[5]:]
	}
	return descWordRe.ReplaceAllStringFunc(s, func(w string) string {
		switch w {
		case "Running", "Ready", "Succeeded", "True", "Normal":
			return Green(w)
		case "Completed":
			return Dim(w)
		case "Pending", "Waiting", "ContainerCreating", "Terminated":
			return Yellow(w)
		case "Warning":
			return paint("1;33", w)
		}
		return Red(w)
	})
}

// Highlight puts regexp matches in reverse video. It works on an already colored line: the
// matches are found in the plain text, and reverse video is re-applied after every reset
// inside a match, so the level/key colors around it are untouched.
func Highlight(s string, re *regexp.Regexp) string {
	if !Color || re == nil || s == "" {
		return s
	}
	plain := Strip(s)
	var locs [][]int
	for _, l := range re.FindAllStringIndex(plain, -1) {
		if l[1] > l[0] {
			locs = append(locs, l)
		}
	}
	if len(locs) == 0 {
		return s
	}
	spans := ansiRe.FindAllStringIndex(s, -1)
	var out strings.Builder
	p, li, si, in := 0, 0, 0, false
	for i := 0; i < len(s); {
		if si < len(spans) && spans[si][0] == i { // an escape sequence: copy it, keep the highlight alive
			out.WriteString(s[i:spans[si][1]])
			i = spans[si][1]
			si++
			if in {
				out.WriteString("\x1b[7m")
			}
			continue
		}
		if in && p == locs[li][1] {
			out.WriteString("\x1b[27m")
			in = false
			li++
		}
		if !in && li < len(locs) && p == locs[li][0] {
			out.WriteString("\x1b[7m")
			in = true
		}
		out.WriteByte(s[i])
		i++
		p++
	}
	if in {
		out.WriteString("\x1b[27m")
	}
	return out.String()
}
