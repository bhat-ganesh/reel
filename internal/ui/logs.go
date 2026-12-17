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
	descKeyRe   = regexp.MustCompile(`^(\s*)([A-Z][A-Za-z0-9 ./_-]*):(\s|$)`)
	descLowerRe = regexp.MustCompile(`^(\s+)([a-z][a-z0-9._-]*):(\s{2,})`)        // aligned lowercase keys: cpu:  500m
	descDataRe  = regexp.MustCompile(`^(\s*)([A-Za-z0-9_.-]+):(\s+)(\d+ bytes)$`) // Secret "Data" entries
	descWordRe  = regexp.MustCompile(`\b(Running|Ready|Succeeded|Completed|True|Pending|Waiting|ContainerCreating|Terminated|False|Failed|Error|CrashLoopBackOff|OOMKilled|BackOff|Unhealthy|Warning|Normal)\b`)
)

// DescribeLine colorizes one line of kubectl-style describe output.
func DescribeLine(s string) string {
	if !Color {
		return s
	}
	if m := descDataRe.FindStringSubmatch(s); m != nil {
		return m[1] + Bold(m[2]) + ":" + m[3] + Dim(m[4])
	}
	if m := descLowerRe.FindStringSubmatch(s); m != nil {
		s = m[1] + Bold(m[2]) + ":" + s[len(m[0])-len(m[3]):]
	}
	if strings.HasPrefix(s, "====") && strings.Trim(s, "=") == "" {
		return Dim(s)
	}
	switch s {
	case "Data", "BinaryData":
		return paint("1;36", s)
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
