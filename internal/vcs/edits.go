package vcs

import (
	"fmt"
	"io"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// Myers stores just the diagonals reached at each edit distance. Bound the
// trace on unrelated files and use the existing bounded LCS/anchor fallback.
func shortest(a, b []string) []lineEdit {
	var trace [][]int
	n, m := len(a), len(b)
	for d := 0; d <= min(1536, n+m); d++ {
		layer := make([]int, d+1)
		for i := 0; i <= d; i++ {
			k, x := 2*i-d, 0
			if d > 0 {
				prev := trace[d-1]
				if i == 0 || i < d && prev[i-1] < prev[i] {
					x = prev[i]
				} else {
					x = prev[i-1] + 1
				}
			}
			y := x - k
			for x < n && y < m && a[x] == b[y] {
				x++
				y++
			}
			layer[i] = x
			if x < n || y < m {
				continue
			}
			var back []lineEdit
			for ; d > 0; d-- {
				prev := trace[d-1]
				insert := i == 0 || i < d && prev[i-1] < prev[i]
				if !insert {
					i--
				}
				x = prev[i]
				y = x - (2*i - d + 1)
				e := lineEdit{x, x, nil}
				if insert {
					e.replacement = b[y : y+1]
				} else {
					e.end++
				}
				if t := len(back); t > 0 && e.end == back[t-1].start {
					last := &back[t-1]
					last.start = x
					last.replacement = b[y : y+len(e.replacement)+len(last.replacement)]
				} else {
					back = append(back, e)
				}
			}
			slices.Reverse(back)
			return back
		}
		trace = append(trace, layer)
	}
	return lineEdits(a, b)
}

// Split around the longest common run supported by an infrequent line.
// Limiting candidate chains avoids quadratic scans of repetitive input.
func histogram(a, b []string, depth int) []lineEdit {
	if depth >= 48 || len(a) == 0 || len(b) == 0 {
		return shortest(a, b)
	}
	at := map[string][]int{}
	for i, v := range a {
		if len(at[v]) <= 64 {
			at[v] = append(at[v], i)
		}
	}
	x, y, size, rare := 0, 0, 0, 65
	budget := 8 * (len(a) + len(b))
	for j, s := range b {
		ii := at[s]
		if len(ii) > rare || len(ii) > 64 {
			continue
		}
		for _, i := range ii {
			if budget <= 0 {
				break
			}
			l, r := 0, 1
			for i > l && j > l && a[i-l-1] == b[j-l-1] {
				l++
			}
			for i+r < len(a) && j+r < len(b) && a[i+r] == b[j+r] {
				r++
			}
			budget -= l + r
			if len(ii) < rare || l+r > size {
				x, y, size, rare = i-l, j-l, l+r, len(ii)
			}
		}
		if budget <= 0 {
			break
		}
	}
	if size == 0 {
		return shortest(a, b)
	}
	out := histogram(a[:x], b[:y], depth+1)
	for _, e := range histogram(a[x+size:], b[y+size:], depth+1) {
		e.start += x + size
		e.end += x + size
		out = append(out, e)
	}
	return out
}

func changes(a, b []string, o options) []lineEdit {
	orig := b
	if o.has("-w") || o.has("--ignore-all-space") || o.has("-b") || o.has("--ignore-space-change") || o.has("--ignore-space-at-eol") || o.has("--ignore-cr-at-eol") {
		norm := func(in []string) []string {
			out := make([]string, len(in))
			for i, v := range in {
				end := ""
				if strings.HasSuffix(v, "\n") {
					end = "\n"
					v = strings.TrimSuffix(v, end)
				}
				switch {
				case o.has("-w") || o.has("--ignore-all-space"):
					v = strings.Join(strings.Fields(v), "")
				case o.has("-b") || o.has("--ignore-space-change"):
					v = strings.Join(strings.Fields(v), " ")
				case o.has("--ignore-space-at-eol"):
					v = strings.TrimRight(v, " \t\r")
				default:
					v = strings.TrimSuffix(v, "\r")
				}
				out[i] = v + end
			}
			return out
		}
		a, b = norm(a), norm(b)
	}
	var edits []lineEdit
	switch o["--diff-algorithm"] {
	case "minimal":
		edits = lineEdits(a, b)
	case "patience":
		edits = anchoredEdits(a, b, 0)
		if len(edits) == 1 && edits[0].start == 0 && edits[0].end == len(a) && len(edits[0].replacement) == len(b) {
			edits = shortest(a, b)
		}
	case "histogram":
		edits = histogram(a, b, 0)
	default:
		edits = shortest(a, b)
	}
	offset := 0
	for i, e := range edits {
		edits[i].replacement = orig[e.start+offset : e.start+offset+len(e.replacement)]
		offset += len(e.replacement) - (e.end - e.start)
	}
	return edits
}

type hunk struct {
	start, end, next, count int
	edits                   []lineEdit
}

func hunks(n int, edits []lineEdit, context int) []hunk {
	var out []hunk
	delta := 0
	for len(edits) > 0 {
		i := 1
		for i < len(edits) && edits[i].start-edits[i-1].end <= 2*context {
			i++
		}
		lo, hi := max(0, edits[0].start-context), min(n, edits[i-1].end+context)
		start := lo + delta
		for _, e := range edits[:i] {
			delta += len(e.replacement) - (e.end - e.start)
		}
		out = append(out, hunk{lo, hi, start, hi + delta - start, edits[:i]})
		edits = edits[i:]
	}
	return out
}
func patchSpan(start, n int) string {
	if n != 0 {
		start++
	}
	if n == 1 {
		return strconv.Itoa(start)
	}
	return fmt.Sprintf("%d,%d", start, n)
}
func paint(s, code string, o options) string {
	if o["--color"] != "always" || o.has("--no-color") {
		return s
	}
	return "\x1b[" + code + "m" + s + "\x1b[m"
}

var wordTokens = regexp.MustCompile("\\S+|[\\t ]+|\\n")

func wordChange(w io.Writer, a, b []string, o options) {
	x, y := wordTokens.FindAllString(strings.Join(a, ""), -1), wordTokens.FindAllString(strings.Join(b, ""), -1)
	emit := func(v string, kind string) {
		if v == "" {
			return
		}
		if o["--word-diff"] == "porcelain" {
			for _, part := range strings.SplitAfter(v, "\n") {
				body := strings.TrimSuffix(part, "\n")
				if body != "" {
					fmt.Fprintln(w, kind+body)
				}
				if len(body) != len(part) {
					fmt.Fprintln(w, "~")
				}
			}
			return
		}
		if kind == " " {
			fmt.Fprint(w, v)
			return
		}
		code, l, r := "31", "[-", "-]"
		if kind == "+" {
			code, l, r = "32", "{+", "+}"
		}
		trail := ""
		if strings.HasSuffix(v, "\n") {
			v = strings.TrimSuffix(v, "\n")
			trail = "\n"
		}
		if o["--word-diff"] != "color" && v != "" {
			v = l + v + r
		}
		fmt.Fprint(w, paint(v, code, o), trail)
	}
	cursor := 0
	for _, e := range shortest(x, y) {
		emit(strings.Join(x[cursor:e.start], ""), " ")
		emit(strings.Join(x[e.start:e.end], ""), "-")
		emit(strings.Join(e.replacement, ""), "+")
		cursor = e.end
	}
	emit(strings.Join(x[cursor:], ""), " ")
	if o["--word-diff"] != "porcelain" && !strings.HasSuffix(strings.Join(b, ""), "\n") && (len(b) > 0 || !strings.HasSuffix(strings.Join(a, ""), "\n")) {
		fmt.Fprintln(w)
	}
}

func (h hunk) print(w io.Writer, old []string, o options) {
	fmt.Fprintln(w, paint(fmt.Sprintf("@@ -%s +%s @@", patchSpan(h.start, h.end-h.start), patchSpan(h.next, h.count)), "36", o))
	printLines := func(prefix string, ll []string) {
		for _, s := range ll {
			if prefix == " " && o["--word-diff"] == "porcelain" {
				fmt.Fprintln(w, prefix+strings.TrimSuffix(s, "\n"))
				fmt.Fprintln(w, "~")
				continue
			}
			t := prefix + strings.TrimSuffix(s, "\n")
			if prefix != " " {
				code := "31"
				if prefix == "+" {
					code = "32"
				}
				t = paint(t, code, o)
			}
			fmt.Fprintln(w, t)
			if !strings.HasSuffix(s, "\n") {
				fmt.Fprintln(w, "\\ No newline at end of file")
			}
		}
	}
	p := h.start
	for _, e := range h.edits {
		printLines(" ", old[p:e.start])
		if o.has("--word-diff") && o["--word-diff"] != "none" {
			wordChange(w, old[e.start:e.end], e.replacement, o)
		} else {
			printLines("-", old[e.start:e.end])
			printLines("+", e.replacement)
		}
		p = e.end
	}
	printLines(" ", old[p:h.end])
}

func quotePatch(p string) string {
	if strings.ContainsAny(p, "\\\"\n\r\t") {
		return strconv.Quote(p)
	}
	return p
}

type diffSummary struct{ files, added, removed int }

func (d *diffSummary) file(w io.Writer, p string, add, del int, binary bool, o options) {
	d.files++
	d.added += add
	d.removed += del
	if o.has("--numstat") {
		if binary {
			fmt.Fprintf(w, "-\t-\t%s\n", p)
		} else {
			fmt.Fprintf(w, "%d\t%d\t%s\n", add, del, p)
		}
	}
	if o.has("--stat") {
		if binary {
			fmt.Fprintf(w, " %s | Bin\n", p)
			return
		}
		fmt.Fprintf(w, " %s | %d %s%s\n", p, add+del, paint(strings.Repeat("+", min(add, 50)), "32", o), paint(strings.Repeat("-", min(del, 50)), "31", o))
	}
}
func (d diffSummary) total(w io.Writer, o options) {
	if d.files == 0 || !(o.has("--stat") || o.has("--shortstat")) {
		return
	}
	plural := func(n int) string {
		if n == 1 {
			return ""
		}
		return "s"
	}
	fmt.Fprintf(w, " %d file%s changed", d.files, plural(d.files))
	if d.added > 0 || d.removed == 0 {
		fmt.Fprintf(w, ", %d insertion%s(+)", d.added, plural(d.added))
	}
	if d.removed > 0 || d.added == 0 {
		fmt.Fprintf(w, ", %d deletion%s(-)", d.removed, plural(d.removed))
	}
	fmt.Fprintln(w)
}
func diffSetup(o options) (int, error) {
	switch o["--diff-algorithm"] {
	case "", "default", "myers", "minimal", "histogram", "patience":
	default:
		return 0, fmt.Errorf("unknown diff algorithm")
	}
	switch o["--color"] {
	case "", "never", "auto", "always":
	default:
		return 0, fmt.Errorf("invalid color setting")
	}
	switch o["--word-diff"] {
	case "", "plain", "none", "color", "porcelain":
	default:
		return 0, fmt.Errorf("invalid word diff")
	}
	n, err := strconv.Atoi(o.get("-U", o.get("--unified", "3")))
	if err != nil || n < 0 || n > 1000000 {
		return 0, fmt.Errorf("invalid context size")
	}
	return n, nil
}
