package vcs

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Entries keep their source, order and extent. Reads expand includes in
// place. Writes only touch the selected file, never the included files.
type cfgEntry struct {
	key, value, scope, origin string
	start, end                int
}
type cfgSource struct{ scope, file string }

var configWord = regexp.MustCompile("^[A-Za-z][A-Za-z0-9-]*$")

func configKey(raw string) (string, string, string, error) {
	sec, tail, ok := strings.Cut(raw, ".")
	field := tail
	sub := ""
	if j := strings.LastIndexByte(tail, '.'); j >= 0 {
		sub, field = tail[:j], tail[j+1:]
	}
	if !ok || !configWord.MatchString(sec) || !configWord.MatchString(field) || strings.ContainsAny(sub, "\x00\r\n") {
		return "", "", "", fmt.Errorf("invalid config key %q", raw)
	}
	sec, field = strings.ToLower(sec), strings.ToLower(field)
	key := sec + "."
	if sub != "" {
		key += sub + "."
		sec += " " + strconv.Quote(sub)
	}
	return key + field, sec, field, nil
}
func sectionKey(section, field string) string {
	sec, sub, _ := strings.Cut(strings.TrimSpace(section), " ")
	if sub != "" {
		v, e := strconv.Unquote(strings.TrimSpace(sub))
		if e == nil {
			sub = v
		}
		sub = "." + sub
	}
	return strings.ToLower(sec) + sub + "." + strings.ToLower(field)
}
func cfgValue(s string) (string, error) {
	quoted, esc := false, false
	var b strings.Builder
	keep := 0
	for _, c := range strings.TrimSpace(s) {
		if esc {
			switch c {
			case 't':
				c = '\t'
			case 'n':
				c = '\n'
			case 'b':
				c = '\b'
			case '"', '\\':
			default:
				b.WriteRune('\\')
			}
			b.WriteRune(c)
			esc = false
			keep = b.Len()
			continue
		}
		if c == '\\' {
			esc = true
			continue
		}
		if c == '"' {
			quoted = !quoted
			continue
		}
		if !quoted && (c == '#' || c == ';') {
			break
		}
		b.WriteRune(c)
		if quoted || c != ' ' && c != '\t' {
			keep = b.Len()
		}
	}
	if quoted || esc {
		return "", errors.New("bad quotation in config")
	}
	return b.String()[:keep], nil
}
func parseCfg(data []byte, s cfgSource) ([]cfgEntry, error) {
	var rows []cfgEntry
	sec := ""
	for i := 0; i < len(data); {
		start := i
		var line string
		for {
			end := bytes.IndexByte(data[i:], '\n')
			if end < 0 {
				end = len(data)
			} else {
				end += i + 1
			}
			part := strings.TrimSuffix(strings.TrimSuffix(string(data[i:end]), "\n"), "\r")
			i = end
			if (len(part)-len(strings.TrimRight(part, "\\")))%2 == 1 && i < len(data) {
				line += part[:len(part)-1]
				continue
			}
			line += part
			break
		}
		line = strings.TrimSpace(strings.TrimPrefix(line, "\ufeff"))
		if line == "" || line[0] == '#' || line[0] == ';' {
			continue
		}
		if line[0] == '[' {
			n := strings.LastIndexByte(line, ']')
			if n < 2 {
				return rows, errors.New("invalid config section")
			}
			sec = strings.TrimSpace(line[1:n])
			line = strings.TrimSpace(line[n+1:])
			if line == "" || line[0] == '#' || line[0] == ';' {
				continue
			}
		}
		key, raw, eq := strings.Cut(line, "=")
		key = strings.TrimSpace(key)
		if !eq {
			key = strings.Fields(key)[0]
			raw = "true"
		}
		if sec == "" || !configWord.MatchString(key) {
			return rows, fmt.Errorf("invalid key in %s", s.file)
		}
		v, e := cfgValue(raw)
		if e != nil {
			return rows, e
		}
		rows = append(rows, cfgEntry{sectionKey(sec, key), v, s.scope, s.file, start, i})
	}
	return rows, nil
}
func homePath(s string) string {
	if strings.HasPrefix(s, "~/") {
		h, _ := os.UserHomeDir()
		return filepath.Join(h, s[2:])
	}
	return s
}
func (r *repo) includeMatches(cond, from string, urls []string) bool {
	kind, pat, ok := strings.Cut(cond, ":")
	if !ok {
		return false
	}
	var targets []string
	switch strings.ToLower(kind) {
	case "gitdir", "gitdir/i":
		if r.dir == "" {
			return false
		}
		if strings.HasPrefix(pat, "./") {
			pat = filepath.Join(filepath.Dir(from), pat[2:])
		}
		pat = homePath(pat)
		if !filepath.IsAbs(pat) {
			pat = "**/" + pat
		}
		targets = []string{filepath.ToSlash(r.dir), filepath.ToSlash(r.dir) + "/"}
	case "onbranch":
		raw, e := r.refBytes("HEAD")
		if e != nil {
			return false
		}
		v, ok := strings.CutPrefix(strings.TrimSpace(string(raw)), "ref: refs/heads/")
		if !ok {
			return false
		}
		targets = []string{v}
	case "hasconfig":
		if !strings.HasPrefix(pat, "remote.*.url:") {
			return false
		}
		pat = strings.TrimPrefix(pat, "remote.*.url:")
		targets = urls
	default:
		return false
	}
	pat = filepath.ToSlash(pat)
	if strings.HasSuffix(pat, "/") {
		pat += "**"
	}
	re, err := globPattern("/"+strings.TrimPrefix(pat, "/"), strings.EqualFold(kind, "gitdir/i"))
	if err != nil {
		return false
	}
	for _, target := range targets {
		if re.MatchString(strings.TrimPrefix(target, "/")) {
			return true
		}
	}
	return false
}
func (r *repo) cfgSources(scope, path string) []cfgSource {
	if path != "" {
		return []cfgSource{{"command", path}}
	}
	var files []cfgSource
	add := func(where, p string) {
		if p != "" && (scope == "" || scope == where) {
			files = append(files, cfgSource{where, p})
		}
	}
	sys, ok := os.LookupEnv("GIT_CONFIG_SYSTEM")
	if !ok {
		sys = filepath.Join(systemConfigDir(), "gitconfig")
	}
	if os.Getenv("GIT_CONFIG_NOSYSTEM") != "1" || scope == "system" {
		add("system", sys)
	}
	if g, ok := os.LookupEnv("GIT_CONFIG_GLOBAL"); ok {
		add("global", g)
	} else {
		home, _ := os.UserHomeDir()
		add("global", filepath.Join(configHome(), "git", "config"))
		add("global", filepath.Join(home, ".gitconfig"))
	}
	if r.dir != "" {
		add("local", r.file("config"))
		if scope == "worktree" || strings.EqualFold(configValue(r.file("config"), "extensions", "worktreeconfig"), "true") {
			add("worktree", r.file("config.worktree"))
		}
	}
	return files
}
func (r *repo) configs(scope, path string, include bool) ([]cfgEntry, error) {
	files := r.cfgSources(scope, path)
	var out []cfgEntry
	var urls []string
	var visit func(cfgSource, int) error
	hasCond := false
	visit = func(file cfgSource, depth int) error {
		if depth > 10 {
			return errors.New("config include depth exceeded")
		}
		st, e := os.Stat(file.file)
		if os.IsNotExist(e) {
			return nil
		}
		if e != nil {
			return e
		}
		if !st.Mode().IsRegular() || st.Size() > 16<<20 {
			return fmt.Errorf("unsupported config file %s", file.file)
		}
		raw, e := os.ReadFile(file.file)
		if e != nil {
			return e
		}
		rows, e := parseCfg(raw, file)
		if e != nil {
			return e
		}
		for _, v := range rows {
			out = append(out, v)
			if len(out) > 200000 {
				return errors.New("too many config entries")
			}
			if !include {
				continue
			}
			cond := v.key == "include.path"
			if strings.HasPrefix(v.key, "includeif.") && strings.HasSuffix(v.key, ".path") {
				test := strings.TrimSuffix(strings.TrimPrefix(v.key, "includeif."), ".path")
				if strings.HasPrefix(test, "hasconfig:") {
					hasCond = true
				}
				cond = r.includeMatches(test, file.file, urls)
			}
			if cond {
				dest := homePath(v.value)
				if !filepath.IsAbs(dest) {
					dest = filepath.Join(filepath.Dir(file.file), dest)
				}
				if e = visit(cfgSource{file.scope, dest}, depth+1); e != nil {
					return e
				}
			}
		}
		return nil
	}
	for pass := 0; pass < 2; pass++ {
		out = nil
		for _, f := range files {
			if e := visit(f, 0); e != nil {
				return nil, e
			}
		}
		if !hasCond || pass == 1 {
			break
		}
		for _, v := range out {
			if strings.HasPrefix(v.key, "remote.") && strings.HasSuffix(v.key, ".url") {
				urls = append(urls, v.value)
			}
		}
	}
	if scope == "" && path == "" {
		n, e := configCount()
		if e != nil {
			return nil, e
		}
		for i := 0; i < n; i++ {
			k, _, _, e := configKey(os.Getenv(fmt.Sprint("GIT_CONFIG_KEY_", i)))
			if e != nil {
				return nil, e
			}
			val, ok := os.LookupEnv(fmt.Sprint("GIT_CONFIG_VALUE_", i))
			if !ok {
				return nil, errors.New("missing configuration value")
			}
			out = append(out, cfgEntry{k, val, "command", "", 0, 0})
		}
	}
	return out, nil
}
func configCount() (int, error) {
	s := os.Getenv("GIT_CONFIG_COUNT")
	if s == "" {
		return 0, nil
	}
	n, e := strconv.Atoi(s)
	if e != nil || n < 0 || n > 4096 {
		return 0, errors.New("bad GIT_CONFIG_COUNT")
	}
	return n, nil
}
func (r *repo) configItems() []cfgEntry {
	if r.cfg == nil {
		items, e := r.configs("", "", true)
		r.cfg = &items
		r.cfgErr = e
	}
	return *r.cfg
}
func (r *repo) writeConfig(file, key, value, action string, pattern *regexp.Regexp) error {
	k, sec, field, e := configKey(key)
	if e != nil {
		return e
	}
	if strings.ContainsAny(value, "\r\n\x00") {
		return errors.New("invalid configuration value")
	}
	raw, e := os.ReadFile(file)
	if e != nil && !os.IsNotExist(e) {
		return e
	}
	entries, e := parseCfg(raw, cfgSource{"", file})
	if e != nil {
		return e
	}
	var dst []byte
	at, n := 0, 0
	for _, v := range entries {
		if v.key != k || action == "--add" || pattern != nil && !pattern.MatchString(v.value) {
			continue
		}
		n++
		dst = append(dst, raw[at:v.start]...)
		at = v.end
	}
	if n > 1 && (action == "set" || action == "--unset") {
		return errors.New("multiple values, use --replace-all or --unset-all")
	}
	dst = append(dst, raw[at:]...)
	if action == "--unset" || action == "--unset-all" {
		if n == 0 {
			return ErrNoMatch
		}
	} else {
		if value == "" || strings.ContainsAny(value, "#;\"\\\t") || strings.TrimSpace(value) != value {
			value = strconv.Quote(value)
		}
		if len(dst) > 0 && dst[len(dst)-1] != '\n' {
			dst = append(dst, '\n')
		}
		dst = fmt.Appendf(dst, "[%s]\n\t%s = %s\n", sec, field, value)
	}
	for _, path := range []string{"config", "config.worktree"} {
		if r.dir != "" && file == r.file(path) {
			return r.mutate("config", func() error {
				if e := r.expect(path, raw); e != nil {
					return e
				}
				return r.setMeta(path, dst)
			})
		}
	}
	if err := mkdirDurable(filepath.Dir(file)); err != nil {
		return err
	}
	lock := file + ".lock"
	f, e := os.OpenFile(lock, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if e != nil {
		return e
	}
	defer func() {
		if f != nil {
			f.Close()
			os.Remove(lock)
		}
	}()
	now, e := os.ReadFile(file)
	if e != nil && !os.IsNotExist(e) || !bytes.Equal(now, raw) {
		return errors.New("config changed concurrently")
	}
	if _, e = f.Write(dst); e != nil {
		return e
	}
	if e = f.Sync(); e != nil {
		return e
	}
	if e = f.Close(); e != nil {
		return e
	}
	if e = durableRename(lock, file); e != nil {
		return e
	}
	f = nil
	return nil
}
func (r *repo) configCommand(args []string, w io.Writer) error {
	opt, a, e := parseOptions("config", args)
	if e != nil {
		return e
	}
	scope, action, path := "", "", opt.get("--file", opt["-f"])
	if path == "" && !opt.has("--system") && !opt.has("--global") && !opt.has("--local") && !opt.has("--worktree") {
		path = os.Getenv("GIT_CONFIG")
	}
	for _, k := range []string{"--system", "--global", "--local", "--worktree"} {
		if opt.has(k) {
			if scope != "" || path != "" {
				return errors.New("multiple config scopes")
			}
			scope = k[2:]
		}
	}
	for _, k := range []string{"--list", "-l", "--get", "--get-all", "--get-regexp", "--add", "--replace-all", "--unset", "--unset-all"} {
		if opt.has(k) {
			if action != "" {
				return errors.New("multiple config actions")
			}
			action = k
		}
	}
	if len(a) > 0 && action == "" {
		switch a[0] {
		case "get", "set", "list", "unset":
			action = "--" + a[0]
			a = a[1:]
		}
	}
	if action == "--set" {
		action = "set"
	}
	if opt.has("--all") && action == "--get" {
		action = "--get-all"
	}
	if opt.has("--all") && action == "--unset" {
		action = "--unset-all"
	}
	if action == "" {
		if len(a) == 2 {
			action = "set"
		} else {
			action = "--get"
		}
	}
	if action == "-l" {
		action = "--list"
	}
	if action != "--list" && len(a) == 0 || action == "--list" && len(a) != 0 {
		return errors.New("invalid config arguments")
	}
	if scope == "worktree" && !strings.EqualFold(configValue(r.file("config"), "extensions", "worktreeconfig"), "true") {
		scope = "local"
	}
	if action == "set" || action == "--replace-all" || action == "--add" || strings.HasPrefix(action, "--unset") {
		if scope == "" && path == "" {
			scope = "local"
		}
		files := r.cfgSources(scope, path)
		if len(files) == 0 {
			return errors.New("no configuration file for this scope")
		}
		file := files[len(files)-1].file
		if scope == "global" && len(files) == 2 && !exists(file) && exists(files[0].file) {
			file = files[0].file
		}
		n := 2
		if strings.HasPrefix(action, "--unset") {
			n = 1
		}
		if len(a) < n || len(a) > n+1 {
			return errors.New("invalid config value count")
		}
		var pat *regexp.Regexp
		if len(a) > n {
			pat, e = regexp.Compile(a[n])
			if e != nil {
				return e
			}
		}
		value := ""
		if n == 2 {
			value = a[1]
		}
		if scope == "local" && len(opt) == 0 && action == "set" && n == 2 && len(a) == 2 {
			if strings.HasPrefix(a[0], "remote.") && isRemoteSetting(a[0]) {
				return r.remoteConfig(a, opt, w, errors.New("invalid remote config"))
			}
			if e = r.validateSetting(a); e != nil {
				return e
			}
		}
		if scope == "local" && strings.HasPrefix(a[0], "remote.") && strings.HasSuffix(a[0], ".fetch") && (opt.has("--add") || opt.has("--unset-all") && len(a) == 1) {
			return r.remoteConfig(a, opt, w, errors.New("invalid remote config"))
		}
		return r.writeConfig(file, a[0], value, action, pat)
	}
	rows, e := r.configs(scope, path, opt.has("--includes") || scope == "" && path == "" && !opt.has("--no-includes"))
	if e != nil {
		return e
	}
	var re, match *regexp.Regexp
	key := ""
	if action != "--list" {
		if len(a) > 2 {
			return errors.New("too many config arguments")
		}
		if action == "--get-regexp" {
			re, e = regexp.Compile(a[0])
		} else {
			key, _, _, e = configKey(a[0])
		}
		if e != nil {
			return e
		}
		if len(a) > 1 {
			match, e = regexp.Compile(a[1])
			if e != nil {
				return e
			}
		}
	}
	var result []cfgEntry
	for _, v := range rows {
		if key != "" && v.key != key || re != nil && !re.MatchString(v.key) || match != nil && !match.MatchString(v.value) {
			continue
		}
		result = append(result, v)
	}
	if action != "--list" && len(result) == 0 {
		if action == "--get" && opt.has("--default") {
			result = []cfgEntry{{value: opt["--default"]}}
		} else {
			return ErrNoMatch
		}
	}
	if action == "--get" {
		result = result[len(result)-1:]
	}
	sep, end, field := "=", "\n", "\t"
	if action == "--get-regexp" {
		sep = " "
	}
	if opt.has("-z") || opt.has("--null") {
		sep, end, field = "\n", "\x00", "\x00"
	}
	for _, v := range result {
		if opt.has("--show-scope") {
			fmt.Fprint(w, v.scope, field)
		}
		if opt.has("--show-origin") {
			origin := "file:" + filepath.ToSlash(v.origin)
			if v.origin == "" {
				origin = "command line:"
			}
			fmt.Fprint(w, origin, field)
		}
		if opt.has("--name-only") {
			fmt.Fprint(w, v.key, end)
			continue
		}
		if action == "--list" || action == "--get-regexp" {
			fmt.Fprint(w, v.key, sep)
		}
		typ := opt["--type"]
		if opt.has("--bool") {
			typ = "bool"
		}
		if opt.has("--path") {
			typ = "path"
		}
		if opt.has("--int") {
			typ = "int"
		}
		switch typ {
		case "bool":
			switch strings.ToLower(v.value) {
			case "yes", "1", "true", "on":
				v.value = "true"
			case "no", "0", "false", "off", "":
				v.value = "false"
			default:
				return errors.New("invalid boolean")
			}
		case "path":
			v.value = homePath(v.value)
		case "int":
			s := strings.ToLower(v.value)
			shift := uint(0)
			for suffix, n := range map[string]uint{"k": 10, "m": 20, "g": 30} {
				if strings.HasSuffix(s, suffix) {
					shift = n
					s = strings.TrimSuffix(s, suffix)
					break
				}
			}
			num, e := strconv.ParseInt(s, 0, 64)
			if e != nil || num<<shift>>shift != num {
				return errors.New("invalid config integer")
			}
			num <<= shift
			v.value = fmt.Sprint(num)
		case "", "string":
		default:
			return errors.New("unsupported config type")
		}
		fmt.Fprint(w, v.value, end)
	}
	return nil
}

func isRemoteSetting(k string) bool {
	switch k[strings.LastIndexByte(k, '.')+1:] {
	case "push", "fetch", "tagopt", "prune", "prunetags":
		return true
	}
	return false
}
func (r *repo) validateSetting(a []string) error {
	invalid := errors.New("invalid configuration value")
	a = []string{strings.ToLower(a[0]), a[1]}
	if a[0] == "core.logallrefupdates" && a[1] != "true" && a[1] != "false" && a[1] != "always" {
		return invalid
	}
	if a[0] == "core.autocrlf" && a[1] != "true" && a[1] != "false" && a[1] != "input" {
		return invalid
	}
	switch a[0] {
	case "diff.algorithm":
		switch a[1] {
		case "default", "patience", "histogram", "myers", "minimal":
		default:
			return invalid
		}
	case "merge.directoryrenames":
		switch a[1] {
		case "true", "false", "conflict":
		default:
			return invalid
		}
	case "pull.rebase":
		switch a[1] {
		case "true", "false", "merges":
		default:
			return invalid
		}
	case "merge.conflictstyle":
		if a[1] != "merge" && a[1] != "diff3" && a[1] != "zdiff3" {
			return invalid
		}
	case "rerere.enabled", "rerere.autoupdate", "rebase.autostash", "fetch.prune", "fetch.prunetags", "receive.denydeletes", "receive.denynonfastforwards", "rebase.autosquash", "merge.renames", "diff.renames", "status.renames":
		if a[1] != "true" && a[1] != "false" {
			return invalid
		}
	case "merge.renamelimit", "diff.renamelimit":
		if n, e := strconv.Atoi(a[1]); e != nil || n < 1 {
			return invalid
		}
	case "protocol.version":
		if a[1] != "0" && a[1] != "1" && a[1] != "2" {
			return invalid
		}
	case "core.eol":
		if a[1] != "lf" && a[1] != "crlf" && a[1] != "native" {
			return invalid
		}
	case "core.safecrlf":
		if a[1] != "true" && a[1] != "false" && a[1] != "warn" {
			return invalid
		}
	case "index.version":
		if a[1] != "2" && a[1] != "3" && a[1] != "4" {
			return invalid
		}
	case "pack.threads", "checkout.workers":
		if n, e := strconv.Atoi(a[1]); e != nil || n < 0 || n > 32 {
			return invalid
		}
	case "maintenance.loose-objects.auto", "maintenance.incremental-repack.auto", "maintenance.commit-graph.auto", "checkout.thresholdforparallelism", "gc.auto", "gc.autopacklimit":
		if n, err := strconv.Atoi(a[1]); err != nil || n < 0 {
			return invalid
		}
	case "gc.pruneexpire":
		if _, err := logTime(a[1], time.Now()); err != nil {
			return invalid
		}
	case "core.attributesfile":
		a[1] = filepath.ToSlash(a[1])
	case "core.fsmonitor", "core.commitgraph", "core.multipackindex", "maintenance.auto", "core.symlinks", "core.ignorecase", "core.filemode", "core.protectntfs", "core.protecthfs", "core.precomposeunicode", "index.skiphash":
		if a[1] != "true" && a[1] != "false" {
			return invalid
		}
	}

	return nil
}
