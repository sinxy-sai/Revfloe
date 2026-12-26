package vcs

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

type fragment struct {
	noContext bool
	old, new  []string
	at, next  int
}
type filePatch struct {
	requireContext         bool
	from, to, base, result string
	oldMode, mode          uint32
	added, deleted, copy   bool
	parts                  []fragment
	binary                 []binaryPart
}

var spanRE = regexp.MustCompile("^@@ -([0-9]+)(?:,([0-9]+))? \\+([0-9]+)(?:,([0-9]+))? @@")
var errPatch = errors.New("corrupt or unsupported patch")

func hunkLines(ll []string) (old, new []string, e error) {
	for i, line := range ll {
		if line == "" {
			return nil, nil, errPatch
		}
		if strings.HasPrefix(line, "\\ ") {
			if i == 0 || ll[i-1][0] == '\\' {
				return nil, nil, errPatch
			}
			continue
		}
		s := line[1:]
		if i+1 < len(ll) && strings.HasPrefix(ll[i+1], "\\ ") {
			s = strings.TrimSuffix(s, "\n")
		}
		switch line[0] {
		case '-':
			old = append(old, s)
		case '+':
			new = append(new, s)
		case ' ':
			old = append(old, s)
			new = append(new, s)
		default:
			return nil, nil, errPatch
		}
	}
	return
}
func parseFragment(ll []string) (fragment, int, error) {
	var h fragment
	m := spanRE.FindStringSubmatch(ll[0])
	if m == nil {
		return h, 0, errPatch
	}
	var n [4]int
	for i, s := range m[1:] {
		if s == "" {
			s = "1"
		}
		x, e := strconv.Atoi(s)
		if e != nil || x > 1<<31-1 {
			return h, 0, errPatch
		}
		n[i] = x
	}
	h.at, h.next = n[0], n[2]
	if n[1] > 0 {
		h.at--
	}
	if n[3] > 0 {
		h.next--
	}
	if h.at < 0 || h.next < 0 {
		return h, 0, errPatch
	}
	i := 1
	for i < len(ll) && (n[1] > 0 || n[3] > 0) {
		switch ll[i][0] {
		case ' ':
			n[1]--
			n[3]--
		case '+':
			n[3]--
		case '-':
			n[1]--
		default:
			return h, 0, errPatch
		}
		i++
		if i < len(ll) && strings.HasPrefix(ll[i], "\\ ") {
			i++
		}
	}
	if n[1] != 0 || n[3] != 0 || i == 1 {
		return h, 0, errPatch
	}
	var e error
	h.noContext = true
	for _, line := range ll[1:i] {
		if strings.HasPrefix(line, " ") {
			h.noContext = false
			break
		}
	}
	h.old, h.new, e = hunkLines(ll[1:i])
	return h, i, e
}
func patchName(s string, strip int, dir string) (string, error) {
	s, _, _ = strings.Cut(s, "\t")
	if strings.HasPrefix(s, "\"") {
		v, e := strconv.Unquote(s)
		if e != nil {
			return "", e
		}
		s = v
	}
	if s == "/dev/null" {
		return "", nil
	}
	if strings.HasPrefix(s, "/") || strings.Contains(s, "\\") || strings.ContainsRune(s, 0) {
		return "", errPatch
	}
	for ; strip > 0; strip-- {
		_, s, _ = strings.Cut(s, "/")
		if s == "" {
			return "", errPatch
		}
	}
	if dir != "" {
		s = strings.TrimSuffix(dir, "/") + "/" + s
	}
	if safeName(s) != nil {
		return "", fmt.Errorf("unsafe patch path %q", s)
	}
	return s, nil
}
func headerPaths(s string) (string, string) {
	if strings.HasPrefix(s, "\"") {
		a, e := strconv.QuotedPrefix(s)
		if e != nil {
			return "", ""
		}
		return a, strings.TrimPrefix(s[len(a):], " ")
	}
	for i, c := range s {
		if c == ' ' {
			l, h := s[:i], s[i+1:]
			_, a, _ := strings.Cut(l, "/")
			_, b, _ := strings.Cut(h, "/")
			if a != "" && a == b {
				return l, h
			}
		}
	}
	l, h, _ := strings.Cut(s, " ")
	return l, h
}
func parsePatch(raw string, o options) ([]filePatch, error) {
	strip, e := strconv.Atoi(o.get("-p", "1"))
	if e != nil || strip < 0 || strip > 1024 {
		return nil, errors.New("invalid path strip count")
	}
	dir := o["--directory"]
	var out []filePatch
	var f *filePatch
	start := func() { out = append(out, filePatch{}); f = &out[len(out)-1] }
	ll := lines([]byte(raw))
	for i := 0; i < len(ll); {
		line := strings.TrimSuffix(ll[i], "\n")
		i++
		switch {
		case strings.HasPrefix(line, "diff --git "):
			start()
			a, b := headerPaths(line[11:])
			f.from, _ = patchName(a, strip, dir)
			f.to, _ = patchName(b, strip, dir)
		case strings.HasPrefix(line, "--- ") && i < len(ll) && strings.HasPrefix(ll[i], "+++ "):
			if f == nil || len(f.parts) > 0 {
				start()
			}
			f.from, e = patchName(line[4:], strip, dir)
			if e != nil {
				return nil, e
			}
			f.to, e = patchName(strings.TrimSuffix(ll[i][4:], "\n"), strip, dir)
			if e != nil {
				return nil, e
			}
			f.added = f.from == ""
			f.deleted = f.to == ""
			i++
		case f == nil:
			continue
		case strings.HasPrefix(line, "@@"):
			h, n, e := parseFragment(ll[i-1:])
			if e != nil {
				return nil, fmt.Errorf("%w at line %d", e, i)
			}
			if len(f.parts) > 0 {
				last := f.parts[len(f.parts)-1]
				if h.at < last.at+len(last.old) || h.next < last.next+len(last.new) {
					return nil, errPatch
				}
			}
			f.parts = append(f.parts, h)
			i += n - 1
		case strings.HasPrefix(line, "index "):
			parts := strings.Fields(line)
			if len(parts) < 2 {
				return nil, errPatch
			}
			f.base, f.result, _ = strings.Cut(parts[1], "..")
			for _, id := range []string{f.base, f.result} {
				if len(id) < 4 || len(id) > 64 || strings.Trim(id, "0123456789abcdef") != "" {
					return nil, errPatch
				}
			}
		case strings.HasPrefix(line, "rename from "), strings.HasPrefix(line, "copy from "), strings.HasPrefix(line, "rename to "), strings.HasPrefix(line, "copy to "):
			k, v, _ := strings.Cut(line, " ")
			f.copy = k == "copy"
			kind, v, _ := strings.Cut(v, " ")
			name, e := patchName(v, max(0, strip-1), dir)
			if e != nil || name == "" {
				return nil, errPatch
			}
			if kind == "to" {
				f.to = name
			} else {
				f.from = name
			}
		case strings.HasPrefix(line, "old mode "), strings.HasPrefix(line, "new mode "), strings.HasPrefix(line, "new file mode "), strings.HasPrefix(line, "deleted file mode "):
			_, v, _ := strings.Cut(line, "mode ")
			n, e := strconv.ParseUint(v, 8, 32)
			if e != nil || !checkoutMode(uint32(n)) {
				return nil, errPatch
			}
			if strings.HasPrefix(line, "new") {
				f.mode = uint32(n)
			} else {
				f.oldMode = uint32(n)
			}
			f.added = strings.HasPrefix(line, "new file")
			f.deleted = strings.HasPrefix(line, "deleted file")
		case line == "GIT binary patch":
			for i < len(ll) && len(f.binary) < 2 {
				typ, v, _ := strings.Cut(strings.TrimSpace(ll[i]), " ")
				if typ != "delta" && typ != "literal" {
					break
				}
				n, e := strconv.Atoi(v)
				if e != nil {
					return nil, errPatch
				}
				i++
				lo := i
				for i < len(ll) && strings.TrimSpace(ll[i]) != "" {
					i++
				}
				data, e := decode85(ll[lo:i], n)
				if e != nil {
					return nil, e
				}
				i++
				f.binary = append(f.binary, binaryPart{typ == "delta", data})
			}
			if len(f.binary) == 0 {
				return nil, errPatch
			}
		case strings.HasPrefix(line, "Binary files "):
			return nil, errors.New("missing binary payload, use diff --binary")
		case len(f.parts) > 0 && (strings.HasPrefix(line, "+") || strings.HasPrefix(line, "-") && line != "-- "):
			return nil, errPatch
		}
	}
	if len(out) == 0 {
		return nil, errors.New("no patches found")
	}
	for i := range out {
		p := &out[i]
		if len(p.binary) > 0 && len(p.parts) > 0 {
			return nil, errPatch
		}
		if p.added {
			p.from = ""
		}
		if p.deleted {
			p.to = ""
		}
		if p.from == "" && !p.added || p.to == "" && !p.deleted || p.from == "" && p.to == "" || p.from == p.to && len(p.binary)+len(p.parts) == 0 && p.mode == 0 {
			return nil, errPatch
		}
		if o.has("-R") || o.has("--reverse") {
			if len(p.binary) == 1 {
				return nil, errPatch
			}
			slices.Reverse(p.binary)
			if p.copy {
				p.copy = false
				p.from = p.to
				p.to = ""
				p.deleted = true
				p.parts = nil
				p.binary = nil
				p.oldMode = p.mode
				p.base = p.result
				continue
			}
			p.to, p.from = p.from, p.to
			p.mode, p.oldMode = p.oldMode, p.mode
			p.base, p.result = p.result, p.base
			p.deleted, p.added = p.added, p.deleted
			for j, h := range p.parts {
				p.parts[j] = fragment{h.noContext, h.new, h.old, h.next, h.at}
			}
		}
	}
	return out, nil
}
func (p filePatch) apply(data []byte) ([]byte, error) {
	if len(p.binary) > 0 {
		b := p.binary[0]
		if b.delta {
			x, e := applyDelta(object{"blob", data}, b.raw)
			return x.data, e
		}
		return b.raw, nil
	}
	if len(p.parts) == 0 {
		return data, nil
	}
	old := lines(data)
	var out strings.Builder
	pos, shift := 0, 0
	for _, h := range p.parts {
		if p.requireContext && h.noContext && (h.at != 0 || len(h.old) != len(old)) {
			return nil, errors.New("zero-context patch requires --unidiff-zero")
		}
		i := h.at + shift
		fits := func(j int) bool {
			return j >= pos && j <= len(old)-len(h.old) && slices.Equal(h.old, old[j:j+len(h.old)])
		}
		if !fits(i) {
			if len(h.old) == 0 || i > len(old)+100000 || i < -100000 {
				return nil, errPatch
			}
			found := false
			for d := 1; d <= len(old)+max(0, i); d++ {
				if fits(i + d) {
					i += d
					found = true
					break
				}
				if fits(i - d) {
					i -= d
					found = true
					break
				}
			}
			if !found {
				return nil, fmt.Errorf("patch does not apply to %s:%d", p.from, h.at+1)
			}
		}
		shift = i - h.at
		out.WriteString(strings.Join(old[pos:i], ""))
		out.WriteString(strings.Join(h.new, ""))
		pos = i + len(h.old)
	}
	out.WriteString(strings.Join(old[pos:], ""))
	if p.deleted && out.Len() != 0 {
		return nil, errors.New("deletion leaves content")
	}
	return []byte(out.String()), nil
}
