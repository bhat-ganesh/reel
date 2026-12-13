package ui

import (
	"regexp"
	"strings"
)

// YAML colors YAML text line by line for a terminal (keys, strings, numbers, booleans,
// comments). It is a heuristic, not a parser: the text is never changed, only wrapped in
// color codes, and nothing happens when color is off (so pipes stay plain).
func YAML(s string) string {
	if !Color || s == "" {
		return s
	}
	lines := strings.Split(s, "\n")
	block := -1 // while inside a | or > block scalar: lines indented deeper than this are literal text
	for i, l := range lines {
		if block >= 0 {
			if strings.TrimSpace(l) == "" || indentOf(l) > block {
				continue // content of a block scalar: leave it exactly as is
			}
		}
		lines[i], block = yamlLine(l)
	}
	return strings.Join(lines, "\n")
}

func indentOf(l string) int { return len(l) - len(strings.TrimLeft(l, " ")) }

var (
	yamlKeyRe   = regexp.MustCompile(`^(\s*(?:-\s+)*)([^\s#][^#]*?):(\s+|$)(.*)$`) // indent, key, ":", gap, value
	yamlItemRe  = regexp.MustCompile(`^(\s*)(-)(\s+)(.+)$`)
	yamlNumRe   = regexp.MustCompile(`^[-+]?\d+(\.\d+)?$`)
	yamlBlockRe = regexp.MustCompile(`^[|>][+-]?\d*$`)
)

// yamlLine colors one line. The second result is the indent a following block scalar's
// content must exceed (or -1 when this line doesn't open one).
func yamlLine(l string) (string, int) {
	t := strings.TrimSpace(l)
	switch {
	case t == "":
		return l, -1
	case strings.HasPrefix(t, "#"), t == "---", t == "...":
		return Dim(l), -1
	}
	if m := yamlKeyRe.FindStringSubmatch(l); m != nil {
		return m[1] + Cyan(m[2]) + ":" + m[3] + yamlValue(m[4]), blockIndent(m[4], len(m[1]))
	}
	if m := yamlItemRe.FindStringSubmatch(l); m != nil {
		return m[1] + Dim(m[2]) + m[3] + yamlValue(m[4]), blockIndent(m[4], len(m[1]))
	}
	return l, -1
}

func blockIndent(value string, col int) int {
	if yamlBlockRe.MatchString(strings.TrimSpace(value)) {
		return col
	}
	return -1
}

func yamlValue(v string) string {
	t := strings.TrimSpace(v)
	switch {
	case t == "":
		return v
	case strings.HasPrefix(t, "#"), t == "{}", t == "[]":
		return Dim(v)
	case yamlBlockRe.MatchString(t):
		return Magenta(v)
	case t == "true" || t == "false" || t == "null" || t == "~":
		return Magenta(v)
	case yamlNumRe.MatchString(t):
		return Yellow(v)
	}
	return Green(v)
}
