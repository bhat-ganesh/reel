package ui

import (
	"fmt"
	"os"
	"sort"
	"strings"
	"unicode/utf8"

	"golang.org/x/term"
)

// A tiny inline fuzzy picker drawn on /dev/tty (so stdout can still be piped).
// Hand-rolled because full-screen TUI libraries cost ~15ms of init on every run.

const maxRows = 15

type picker struct {
	tty     *os.File
	prompt  string
	items   []string
	multi   bool
	query   []rune
	matches []int
	cursor  int
	marked  map[int]bool
	width   int
}

func runPicker(prompt string, items []string, query string, multi bool) ([]int, error) {
	tty, err := os.OpenFile("/dev/tty", os.O_RDWR, 0)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tty.Close() }()
	old, err := term.MakeRaw(int(tty.Fd()))
	if err != nil {
		return nil, err
	}
	defer func() { _ = term.Restore(int(tty.Fd()), old) }()

	p := &picker{tty: tty, prompt: prompt, items: items, multi: multi, query: []rune(query), marked: map[int]bool{}, width: 120}
	if w, _, err := term.GetSize(int(tty.Fd())); err == nil && w > 10 {
		p.width = w
	}
	p.filter()
	p.out("\x1b[?25l")                                                        // hide cursor
	p.out(strings.Repeat("\r\n", maxRows) + fmt.Sprintf("\x1b[%dA", maxRows)) // reserve space
	defer p.out("\x1b[?25h")
	defer p.clear()

	buf := make([]byte, 64)
	for {
		p.render()
		n, err := tty.Read(buf)
		if err != nil {
			return nil, err
		}
		b := buf[:n]
		switch {
		case n == 1 && (b[0] == 3 || b[0] == 27 || b[0] == 7): // ctrl-c, esc, ctrl-g
			return nil, ErrAborted
		case n == 1 && b[0] == 13: // enter
			if len(p.matches) == 0 {
				continue
			}
			if p.multi && len(p.marked) > 0 {
				var out []int
				for i := range p.marked {
					out = append(out, i)
				}
				sort.Ints(out)
				return out, nil
			}
			return []int{p.matches[p.cursor]}, nil
		case n == 1 && b[0] == 9: // tab
			if p.multi && len(p.matches) > 0 {
				i := p.matches[p.cursor]
				if p.marked[i] {
					delete(p.marked, i)
				} else {
					p.marked[i] = true
				}
				p.move(1)
			}
		case n == 1 && (b[0] == 127 || b[0] == 8): // backspace
			if len(p.query) > 0 {
				p.query = p.query[:len(p.query)-1]
				p.filter()
			}
		case n == 1 && b[0] == 21: // ctrl-u
			p.query = p.query[:0]
			p.filter()
		case n == 1 && (b[0] == 16 || b[0] == 11): // ctrl-p, ctrl-k
			p.move(-1)
		case n == 1 && (b[0] == 14 || b[0] == 10): // ctrl-n, ctrl-j
			p.move(1)
		case n >= 3 && b[0] == 27 && b[1] == '[' && b[2] == 'A':
			p.move(-1)
		case n >= 3 && b[0] == 27 && b[1] == '[' && b[2] == 'B':
			p.move(1)
		case b[0] >= 32 && b[0] != 127:
			for len(b) > 0 {
				r, size := utf8.DecodeRune(b)
				if r >= 32 {
					p.query = append(p.query, r)
				}
				b = b[size:]
			}
			p.filter()
		}
	}
}

func (p *picker) out(s string) { _, _ = p.tty.WriteString(s) }

func (p *picker) move(d int) {
	if len(p.matches) == 0 {
		return
	}
	p.cursor = (p.cursor + d + len(p.matches)) % len(p.matches)
}

// filter keeps items containing the query as a subsequence, best first:
// substring hits (earlier = better), then tighter subsequence spans.
func (p *picker) filter() {
	q := strings.ToLower(string(p.query))
	type hit struct{ i, score int }
	var hits []hit
	for i, it := range p.items {
		if s, ok := score(strings.ToLower(Strip(it)), q); ok {
			hits = append(hits, hit{i, s})
		}
	}
	sort.SliceStable(hits, func(a, b int) bool { return hits[a].score < hits[b].score })
	p.matches = p.matches[:0]
	for _, h := range hits {
		p.matches = append(p.matches, h.i)
	}
	p.cursor = 0
}

func score(s, q string) (int, bool) {
	if q == "" {
		return 0, true
	}
	if i := strings.Index(s, q); i >= 0 {
		return i, true
	}
	qi, start := 0, -1
	qr := []rune(q)
	for i, r := range s {
		if r == qr[qi] {
			if start < 0 {
				start = i
			}
			qi++
			if qi == len(qr) {
				return 10000 + (i - start), true
			}
		}
	}
	return 0, false
}

func (p *picker) clear() {
	p.out("\r\x1b[J")
}

func (p *picker) render() {
	var b strings.Builder
	b.WriteString("\r\x1b[J")
	b.WriteString("🔍 " + paintAlways("36;1", p.prompt+"> ") + string(p.query) + paintAlways("2", fmt.Sprintf("  %d/%d", len(p.matches), len(p.items))))
	if p.multi {
		b.WriteString(paintAlways("2", "  TAB mark · ENTER done"))
	}
	// window around the cursor
	start := 0
	if p.cursor >= maxRows {
		start = p.cursor - maxRows + 1
	}
	end := min(start+maxRows, len(p.matches))
	for row := start; row < end; row++ {
		i := p.matches[row]
		mark := "  "
		if p.marked[i] {
			mark = paintAlways("32", "• ")
		}
		line := p.items[i]
		plain := Strip(line)
		if utf8.RuneCountInString(plain) > p.width-4 {
			line = truncate(plain, p.width-4)
		}
		if row == p.cursor {
			line = paintAlways("7", "▶ "+truncate(plain, p.width-4))
		} else {
			line = "  " + line
		}
		b.WriteString("\r\n" + mark + line)
	}
	lines := end - start
	if lines > 0 {
		fmt.Fprintf(&b, "\x1b[%dA", lines)
	}
	p.out(b.String())
}

func truncate(s string, w int) string {
	if utf8.RuneCountInString(s) <= w || w < 4 {
		return s
	}
	r := []rune(s)
	return string(r[:w-1]) + "…"
}

func paintAlways(code, s string) string { return "\x1b[" + code + "m" + s + "\x1b[0m" }
