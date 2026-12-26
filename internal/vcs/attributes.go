package vcs

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

// An empty state means unspecified. Attribute values retain their "=" so
// that text=set is distinct from the boolean attribute text.
type attributes map[string]string

func (a attributes) value(key string) string { return strings.TrimPrefix(a[key], "=") }
func (a attributes) display(key string) string {
	switch a[key] {
	case "+":
		return "set"
	case "-":
		return "unset"
	case "":
		return "unspecified"
	}
	return a.value(key)
}

type attrRule struct {
	match       *regexp.Regexp
	macro       string
	assignments []string
}

type attrMode int

const (
	fromWork attrMode = iota
	fromIndex
	fromCheckout
	fromTree
)

type attributeSource struct {
	r             *repo
	source, prior snapshot
	mode          attrMode
	cache         map[string][]attrRule
	lower, upper  []attrRule
	macros        map[string][]string
	order         []string
	known         map[string]bool
	ready         bool
}

func (r *repo) attributesFor(files snapshot, mode attrMode) *attributeSource {
	return &attributeSource{
		r: r, source: files, mode: mode, cache: map[string][]attrRule{},
		macros: map[string][]string{"binary": {"-diff", "-merge", "-text"}},
		order:  []string{"binary", "diff", "merge", "text"},
		known:  map[string]bool{"binary": true, "diff": true, "merge": true, "text": true},
	}
}

func (r *repo) workAttrs() (*attributeSource, error) {
	if r.attr == nil {
		idx, err := r.readIndex()
		if err != nil {
			return nil, err
		}
		r.attr = r.attributesFor(idx.attrSource(), fromWork)
	}
	return r.attr, nil
}

var attrName = regexp.MustCompile("^[a-zA-Z0-9_.][a-zA-Z0-9_.-]*$")

// Translate Git's pathname globs once per attributes file. A single star
// cannot cross a slash. A ** component may span zero or more directories.
func globPattern(p string, fold bool) (*regexp.Regexp, error) {
	var b strings.Builder
	if fold {
		b.WriteString("(?i)")
	}
	b.WriteString("^")
	if !strings.Contains(p, "/") {
		b.WriteString("(?:.*/)?")
	}
	p = strings.TrimPrefix(p, "/")
	for i := 0; i < len(p); {
		switch p[i] {
		case '*':
			start := i
			for i < len(p) && p[i] == '*' {
				i++
			}
			if i-start >= 2 && (start == 0 || p[start-1] == '/') && (i == len(p) || p[i] == '/') {
				if i == len(p) {
					b.WriteString(".*")
				} else {
					b.WriteString("(?:.*/)?")
					i++
				}
			} else {
				b.WriteString("[^/]*")
			}
		case '?':
			b.WriteString("[^/]")
			i++
		case '[':
			start := i
			i++
			if i < len(p) && (p[i] == '!' || p[i] == '^') {
				i++
			}
			if i < len(p) && p[i] == ']' {
				i++
			}
			for i < len(p) && p[i] != ']' {
				if strings.HasPrefix(p[i:], "[:") {
					if end := strings.Index(p[i:], ":]"); end >= 0 {
						i += end + 2
						continue
					}
				}
				if p[i] == '\\' && i+1 < len(p) {
					i++
				}
				i++
			}
			if i == len(p) {
				b.WriteString("\\[")
				i = start + 1
				continue
			}
			class := p[start+1 : i]
			if strings.HasPrefix(class, "!") || strings.HasPrefix(class, "^") {
				class = "^/" + class[1:]
			}
			b.WriteString("[" + class + "]")
			i++
		case '\\':
			i++
			if i < len(p) {
				b.WriteString(regexp.QuoteMeta(p[i : i+1]))
				i++
			}
		default:
			b.WriteString(regexp.QuoteMeta(p[i : i+1]))
			i++
		}
	}
	b.WriteString("$")
	return regexp.Compile(b.String())
}

func attrPattern(line string) (string, []string, error) {
	line = strings.TrimSpace(line)
	if line == "" || line[0] == '#' {
		return "", nil, nil
	}
	if line[0] == '"' {
		q, err := strconv.QuotedPrefix(line)
		if err != nil {
			return "", nil, err
		}
		name, err := strconv.Unquote(q)
		return name, strings.Fields(line[len(q):]), err
	}
	f := strings.Fields(line)
	return f[0], f[1:], nil
}

func (s *attributeSource) parse(data []byte, top bool) ([]attrRule, error) {
	var rules []attrRule
	data = bytes.TrimPrefix(data, []byte{0xef, 0xbb, 0xbf})
	for _, line := range strings.Split(string(data), "\n") {
		pattern, tokens, err := attrPattern(line)
		if err != nil {
			return nil, err
		}
		if pattern == "" || len(tokens) == 0 || pattern[0] == '!' || strings.HasSuffix(pattern, "/") {
			continue
		}
		rule := attrRule{assignments: tokens}
		if strings.HasPrefix(pattern, "[attr]") {
			rule.macro = pattern[6:]
			if !top || !attrName.MatchString(rule.macro) {
				continue
			}
		} else {
			rule.match, err = globPattern(pattern, s.r.paths().fold)
			if err != nil {
				return nil, fmt.Errorf("invalid attributes pattern %q: %w", pattern, err)
			}
		}
		valid := true
		for _, tok := range tokens {
			k, _, _ := strings.Cut(tok, "=")
			k = strings.TrimPrefix(strings.TrimPrefix(k, "-"), "!")
			if !attrName.MatchString(k) || strings.HasPrefix(k, "builtin_") {
				valid = false
				break
			}
			if !s.known[k] {
				s.known[k] = true
				s.order = append(s.order, k)
			}
		}
		if valid {
			rules = append(rules, rule)
		}
	}
	return rules, nil
}

func readAttrFile(name string) ([]byte, bool, error) {
	st, err := os.Lstat(name)
	if errors.Is(err, os.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	if !st.Mode().IsRegular() {
		return nil, false, nil
	}
	if st.Size() > 100<<20 {
		return nil, false, fmt.Errorf("oversized attributes file: %s", name)
	}
	data, err := os.ReadFile(name)
	return data, true, err
}

func (s *attributeSource) external(name string) ([]attrRule, error) {
	if name == "" {
		return nil, nil
	}
	b, _, err := readAttrFile(name)
	if err != nil {
		return nil, err
	}
	return s.parse(b, true)
}

func isAttrPath(name string) bool { return path.Base(name) == ".gitattributes" }

func (s *attributeSource) directory(dir string) ([]attrRule, error) {
	if rules, ok := s.cache[dir]; ok {
		return rules, nil
	}
	name := path.Join(dir, ".gitattributes")
	e, tracked := s.source[name]
	var data []byte
	var have bool
	var err error
	if !s.r.bare && (s.mode == fromWork || s.mode == fromCheckout && !tracked && s.prior[name].id == "") {
		if err = s.r.checkPath(name); err != nil {
			return nil, err
		}
		data, have, err = readAttrFile(s.r.work(name))
		if err != nil {
			return nil, err
		}
	}
	if !have && tracked && (e.mode == 0100644 || e.mode == 0100755) {
		o, err := s.r.read(e.id)
		if err != nil {
			return nil, err
		}
		if o.kind != "blob" {
			return nil, errors.New("expected attributes blob")
		}
		data = o.data
	}
	rules, err := s.parse(data, dir == "")
	if err == nil {
		s.cache[dir] = rules
	}
	return rules, err
}

func (s *attributeSource) init() error {
	if s.ready {
		return nil
	}
	if os.Getenv("GIT_ATTR_NOSYSTEM") != "1" {
		rules, err := s.external(filepath.Join(systemConfigDir(), "gitattributes"))
		if err != nil {
			return err
		}
		s.lower = rules
	}
	global := s.r.setting("core", "attributesfile")
	if global == "" {
		global = filepath.Join(configHome(), "git", "attributes")
	} else if strings.HasPrefix(global, "~/") {
		home, _ := os.UserHomeDir()
		global = filepath.Join(home, global[2:])
	} else if !filepath.IsAbs(global) {
		global = s.r.work(global)
	}
	rules, err := s.external(global)
	if err != nil {
		return err
	}
	s.lower = append(s.lower, rules...)
	root, err := s.directory("")
	if err != nil {
		return err
	}
	s.upper, err = s.external(s.r.file("info/attributes"))
	if err != nil {
		return err
	}
	for _, list := range [][]attrRule{s.lower, root, s.upper} {
		for _, rule := range list {
			if rule.macro != "" {
				s.macros[rule.macro] = rule.assignments
			}
		}
	}
	s.ready = true
	return nil
}

func (s *attributeSource) collect(name string) (attributes, error) {
	if err := s.init(); err != nil {
		return nil, err
	}
	result := attributes{}
	// Walk high to low priority. An explicit !name masks lower settings.
	var assign func([]string)
	assign = func(tokens []string) {
		for i := len(tokens) - 1; i >= 0; i-- {
			token := tokens[i]
			k, v, has := strings.Cut(token, "=")
			state := "+"
			if has {
				state = "=" + v
			}
			if k[0] == '-' {
				k = k[1:]
				state = "-"
			} else if k[0] == '!' {
				k = k[1:]
				state = ""
			}
			if _, seen := result[k]; seen {
				continue
			}
			result[k] = state
			if state == "+" {
				if expansion := s.macros[k]; expansion != nil {
					assign(expansion)
				}
			}
		}
	}
	apply := func(rules []attrRule, rel string) {
		for i := len(rules) - 1; i >= 0; i-- {
			rule := rules[i]
			if rule.match != nil && rule.match.MatchString(rel) {
				assign(rule.assignments)
			}
		}
	}
	apply(s.upper, name)
	for dir := path.Dir(name); ; dir = path.Dir(dir) {
		if dir == "." {
			dir = ""
		}
		rules, err := s.directory(dir)
		if err != nil {
			return nil, err
		}
		if dir == "" {
			apply(rules, name)
			break
		}
		apply(rules, strings.TrimPrefix(name, dir+"/"))
	}
	apply(s.lower, name)
	return result, nil
}

func (r *repo) checkAttr(args []string, opt options, out io.Writer) error {
	all := opt.has("--all") || opt.has("-a")
	// Without a separator Git takes one attribute followed by one or more paths.
	split := 1
	if opt.has("--stdin") {
		split = len(args)
	}
	if opt.has("--") {
		split, _ = strconv.Atoi(opt["--"])
	}
	if all {
		split = 0
	}
	if split < 0 || split > len(args) || !all && split == 0 {
		return errors.New("check-attr requires attributes and paths")
	}
	names, paths := args[:split], args[split:]
	for _, k := range names {
		if !attrName.MatchString(k) {
			return fmt.Errorf("invalid attribute %s", k)
		}
	}
	if opt.has("--stdin") {
		if len(paths) != 0 {
			return errors.New("cannot combine --stdin and paths")
		}
		rd := bufio.NewReader(os.Stdin)
		sep := byte('\n')
		if opt.has("-z") {
			sep = 0
		}
		for {
			p, err := rd.ReadString(sep)
			if p != "" {
				p = strings.TrimSuffix(p, string(sep))
				if sep == '\n' {
					p = strings.TrimSuffix(p, "\r")
				}
				paths = append(paths, p)
			}
			if err == io.EOF {
				break
			}
			if err != nil {
				return err
			}
		}
	} else if len(paths) == 0 {
		return errors.New("missing paths")
	}
	var files snapshot
	var idx *index
	mode := fromWork
	if opt.has("--source") {
		if opt.has("--cached") {
			return errors.New("choose --source or --cached")
		}
		id, err := r.resolve(opt["--source"])
		if err != nil {
			return err
		}
		files, err = r.files(id)
		if err != nil {
			return err
		}
		mode = fromTree
	} else {
		var err error
		idx, err = r.readIndex()
		if err != nil {
			return err
		}
		files = idx.attrSource()
		if opt.has("--cached") {
			mode = fromIndex
		}
	}
	reader := r.attributesFor(files, mode)
	for _, arg := range paths {
		rel, err := r.relative(arg)
		if err != nil {
			return err
		}
		attrs, err := reader.collect(rel)
		if err != nil {
			return err
		}
		if all {
			names = reader.order
		}
		for _, k := range names {
			if k == "builtin_objectmode" {
				var m uint32
				if mode == fromIndex || r.bare {
					if idx != nil {
						m = idx.normal(rel).mode
					} else {
						m = files[rel].mode
					}
				} else {
					st, err := os.Lstat(r.work(rel))
					if err != nil {
						return err
					}
					switch {
					case st.Mode()&os.ModeSymlink != 0:
						m = 0120000
					case st.IsDir():
						m = 0040000
					case st.Mode().IsRegular():
						m = 0100644
						if r.paths().fileMode && st.Mode()&0111 != 0 || !r.paths().fileMode && idx != nil && idx.normal(rel).mode == 0100755 {
							m = 0100755
						}
					}
				}
				if m != 0 {
					attrs[k] = fmt.Sprintf("=%06o", m)
				}
			}
			if all && attrs[k] == "" {
				continue
			}
			if opt.has("-z") {
				fmt.Fprintf(out, "%s\x00%s\x00%s\x00", arg, k, attrs.display(k))
			} else {
				fmt.Fprintf(out, "%s: %s: %s\n", arg, k, attrs.display(k))
			}
		}
	}
	return nil
}
