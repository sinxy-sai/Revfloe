// Package vcs implements Revfloe's Git-compatible storage and commands.
package vcs

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
)

const metadata = ".revfloe"

var errNoRepo = errors.New("no Revfloe or Git repository")

type repo struct {
	sha256, tables              bool
	cfg                         *[]cfgEntry
	cfgErr                      error
	runOpts                     options
	replacements                map[string]string
	pushEnv                     []string
	pushURL                     string
	indexFile                   string
	stack                       *refStack
	sharedTables, privateTables *refStack
	graph                       *commitGraph
	multi                       *multiIndex
	bootstrap                   *wireSession
	graphChecked                bool
	common                      string // shared gitdir, only set for linked worktrees
	treeLimit                   *int
	omit                        *int64
	filter                      string
	promisor                    string
	receiving                   bool
	fetching                    bool
	promises                    map[string]bool
	emptyDirs                   []string
	shallow                     boundary
	pathRules                   *pathPolicy
	settings                    map[string]string
	attr                        *attributeSource

	tx           *transaction
	onCheckpoint func(string)
	root         string
	dir          string
	bare         bool
	packs        []*packIndex
	packCache    *packCache
}

func exists(p string) bool { _, err := os.Lstat(p); return err == nil }
func isDir(p string) bool  { st, err := os.Stat(p); return err == nil && st.IsDir() }
func (r *repo) commonDir() string {
	if r.common != "" {
		return r.common
	}
	return r.dir
}
func (r *repo) file(name string) string {
	if suffix, ok := strings.CutPrefix(name, "worktree-reftable/"); ok {
		return filepath.Join(r.dir, "reftable", suffix)
	}
	if name == "index" && r.indexFile != "" {
		return r.indexFile
	}
	dir := r.dir
	first, _, _ := strings.Cut(name, "/")
	switch first {
	case "reftable", "rr-cache", "refs", "packed-refs", "objects", "shallow", "config", "lfs", "worktrees", "modules", "revfloe.guard", "logs", "info", "hooks":
		if name != "logs/HEAD" && name != "info/sparse-checkout" {
			dir = r.commonDir()
		}
	}
	return filepath.Join(dir, filepath.FromSlash(name))
}

func canonical(p string) (string, error) {
	abs, err := filepath.Abs(p)
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(abs)
}

func key(s string) string {
	if runtime.GOOS == "windows" {
		return strings.ToLower(s)
	}
	return s
}

func validRef(name string) error {
	if name == "HEAD" {
		return nil
	}
	if !filepath.IsLocal(filepath.FromSlash(name)) || !strings.HasPrefix(name, "refs/") || safeName(name) != nil || strings.ContainsAny(name, " ~^?*[\t") ||
		strings.Contains(name, "..") || strings.Contains(name, "@{") {
		return fmt.Errorf("invalid ref %q", name)
	}
	for _, p := range strings.Split(name, "/") {
		if strings.HasPrefix(p, ".") || strings.HasSuffix(p, ".lock") || strings.HasSuffix(p, ".") {
			return fmt.Errorf("invalid ref %q", name)
		}
	}
	return nil
}

func branchRef(name string) (string, error) {
	if name == "HEAD" || strings.HasPrefix(name, "-") {
		return "", fmt.Errorf("invalid branch %q", name)
	}
	ref := "refs/heads/" + name
	return ref, validRef(ref)
}

// Initialization and immutable objects use unique temporary files. A process
// killed before rename must not leave a stale <oid>.lock blocking retries.
func atomicFile(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := mkdirDurable(dir); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, "tmp_revfloe_")
	if err != nil {
		return err
	}
	defer func() { f.Close(); os.Remove(f.Name()) }()
	if _, err = f.Write(data); err != nil {
		return err
	}
	if err = f.Sync(); err != nil {
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	return durableRename(f.Name(), path)
}
func write(path, data string) error { return atomicFile(path, []byte(data)) }

func initRepo(path, branch string, bare, native bool) (*repo, error) {
	return createRepo(path, branch, bare, native, false, false)
}
func createRepo(path, branch string, bare, native, sha256, tables bool) (*repo, error) {
	ref, err := branchRef(branch)
	if err != nil {
		return nil, err
	}
	if err = os.MkdirAll(path, 0755); err != nil {
		return nil, err
	}
	root, err := canonical(path)
	if err != nil {
		return nil, err
	}
	dir := filepath.Join(root, metadata)
	if native {
		dir = filepath.Join(root, ".git")
	}
	if bare {
		dir = root
		entries, err := os.ReadDir(dir)
		if err != nil {
			return nil, err
		}
		if len(entries) > 0 {
			return nil, fmt.Errorf("%s is not empty", root)
		}
	} else {
		if exists(filepath.Join(root, ".git")) || exists(filepath.Join(root, metadata)) {
			return nil, fmt.Errorf("repository already exists in %s", root)
		}
		if err = os.Mkdir(dir, 0755); err != nil {
			return nil, err
		}
	}
	r := &repo{root: root, dir: dir, bare: bare, sha256: sha256, tables: tables}
	for _, p := range []string{"objects/pack", "objects/info", "refs/heads", "refs/tags", "info"} {
		if err = os.MkdirAll(r.file(p), 0755); err != nil {
			return nil, err
		}
	}
	config := fmt.Sprintf("[core]\n\trepositoryformatversion = 0\n\tbare = %t\n\tfilemode = %t\n", bare, runtime.GOOS != "windows")
	if runtime.GOOS == "windows" || runtime.GOOS == "darwin" {
		config += "\tignorecase = true\n"
	}
	if runtime.GOOS == "darwin" {
		config += "\tprecomposeunicode = true\n"
	}
	if sha256 || tables {
		config = strings.Replace(config, "repositoryformatversion = 0", "repositoryformatversion = 1", 1) + "[extensions]\n"
		if sha256 {
			config += "\tobjectformat = sha256\n"
		}
		if tables {
			config += "\trefstorage = reftable\n"
		}
	}
	if err = write(r.file("config"), config); err != nil {
		return nil, err
	}
	if tables {
		return r, r.initTable(ref)
	}
	if err = write(r.file("HEAD"), "ref: "+ref+"\n"); err != nil {
		return nil, err
	}
	return r, nil
}

func openRepo(path string, walk bool) (*repo, error) {
	return discover(path, walk, false)
}
func discover(path string, walk, recovery bool) (*repo, error) {
	if walk && path == "." && os.Getenv("GIT_DIR") != "" {
		dir, e := filepath.Abs(os.Getenv("GIT_DIR"))
		if e != nil {
			return nil, e
		}
		r, e := discover(dir, false, true)
		if e != nil {
			return nil, e
		}
		if !recovery {
			state, e := r.journalState()
			if e != nil {
				return nil, e
			}
			if state == "active" {
				return nil, interrupted
			}
		}
		return r.withEnvironment()
	}
	p, err := canonical(path)
	if err != nil {
		return nil, err
	}
	var ceilings []string
	for _, c := range filepath.SplitList(os.Getenv("GIT_CEILING_DIRECTORIES")) {
		if filepath.IsAbs(c) {
			if path, err := canonical(c); err == nil {
				c = path
			}
			ceilings = append(ceilings, key(filepath.Clean(c)))
		}
	}
	for {
		for _, d := range []string{metadata, ".git", ""} {
			dir := filepath.Join(p, d)
			if d != "" && !exists(dir) {
				continue
			}
			if d == "" && !(exists(filepath.Join(dir, "HEAD")) && isDir(filepath.Join(dir, "objects"))) {
				continue
			}
			common := ""
			if d != "" && !isDir(dir) {
				dir, common, err = followGitfile(dir)
				if err != nil {
					return nil, err
				}
			}
			if !isDir(dir) || !exists(filepath.Join(dir, "HEAD")) {
				return nil, fmt.Errorf("unsupported repository: %s", dir)
			}
			r := &repo{root: p, dir: dir, bare: d == "", common: common}
			if state, err := r.journalState(); err != nil {
				return nil, err
			} else if state == "active" && !recovery {
				return nil, interrupted
			}
			if v := r.config("core", "repositoryformatversion"); v != "" && v != "0" && v != "1" {
				return nil, fmt.Errorf("unsupported repository version %s", v)
			}
			if d == "" && strings.EqualFold(r.config("core", "bare"), "false") {
				if walk {
					return nil, errors.New("run the command from the worktree, outside its metadata directory")
				}
				r.bare = false
				r.root = filepath.Dir(p)
			}
			if exists(r.file("commondir")) && common == "" {
				return nil, errors.New("invalid linked worktree")
			}
			if err = r.repositoryExtensions(); err != nil {
				return nil, err
			}
			if err := r.loadShallow(); err != nil && !recovery {
				return nil, err
			}
			if !recovery {
				r.configItems()
				if r.cfgErr != nil {
					return nil, r.cfgErr
				}
			}
			if walk && path == "." {
				return r.withEnvironment()
			}
			return r, nil
		}
		parent := filepath.Dir(p)
		for _, ceiling := range ceilings {
			if ceiling == key(parent) {
				return nil, fmt.Errorf("%w at %s", errNoRepo, path)
			}
		}
		if !walk || parent == p {
			return nil, fmt.Errorf("%w at %s", errNoRepo, path)
		}
		p = parent
	}
}

func configValue(file, section, field string) string {
	f, err := os.Open(file)
	if err != nil {
		return ""
	}
	defer f.Close()
	scan := bufio.NewScanner(f)
	current, value := "", ""
	for scan.Scan() {
		line := strings.TrimSpace(scan.Text())
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			current = strings.TrimSpace(line[1 : len(line)-1])
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok && strings.EqualFold(strings.TrimSpace(k), field) {
			ok = true
			v = "true"
		}
		if ok && (current == section || !strings.Contains(section, "\"") && strings.EqualFold(current, section)) && strings.EqualFold(strings.TrimSpace(k), field) {
			value = strings.Trim(strings.TrimSpace(v), "\"")
		}
	}
	return value
}

func (r *repo) config(section, field string) string {
	if section != "extensions" && !(section == "core" && (field == "bare" || field == "repositoryformatversion")) {
		k := sectionKey(section, field)
		s := ""
		for _, v := range r.configItems() {
			if v.key == k && (v.scope == "local" || v.scope == "worktree" || v.scope == "command") {
				s = v.value
			}
		}
		return s
	}
	config := r.file("config")
	if section != "extensions" && strings.EqualFold(configValue(config, "extensions", "worktreeconfig"), "true") {
		if v := configValue(r.file("config.worktree"), section, field); v != "" {
			return v
		}
	}
	return configValue(config, section, field)
}

func (r *repo) setting(section, name string) string {
	if r.settings == nil {
		r.settings = map[string]string{}
	}
	key := section + "\x00" + name
	if v, ok := r.settings[key]; ok {
		return v
	}
	value := ""
	want := sectionKey(section, name)
	for _, item := range r.configItems() {
		if item.key == want {
			value = item.value
		}
	}
	r.settings[key] = value
	return value
}

func configHome() string {
	if p := os.Getenv("XDG_CONFIG_HOME"); p != "" {
		return p
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".config")
}

func configPaths() []string {
	files := []string{}
	if override, ok := os.LookupEnv("GIT_CONFIG_GLOBAL"); ok {
		if override != "" {
			files = append(files, override)
		}
	} else {
		home, _ := os.UserHomeDir()
		files = append(files, filepath.Join(home, ".gitconfig"), filepath.Join(configHome(), "git", "config"))
	}
	if os.Getenv("GIT_CONFIG_NOSYSTEM") != "1" {
		p, found := os.LookupEnv("GIT_CONFIG_SYSTEM")
		if !found {
			p = filepath.Join(systemConfigDir(), "gitconfig")
		}
		if p != "" {
			files = append(files, p)
		}
	}
	return files
}

func (r *repo) appendConfig(section string, pairs ...string) error {
	if strings.ContainsAny(section, "]\r\n") {
		return errors.New("invalid config section")
	}
	path := r.file("config")
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	text := "\n[" + section + "]\n"
	for i := 0; i < len(pairs); i += 2 {
		if strings.ContainsAny(pairs[i+1], "\r\n\x00") {
			return errors.New("invalid config value")
		}
		text += "\t" + pairs[i] + " = " + pairs[i+1] + "\n"
	}
	return r.mutate("config", func() error {
		if err := r.expect("config", data); err != nil {
			return err
		}
		return r.setMeta("config", append(data, text...))
	})
}

func (r *repo) packedRefs() (map[string]string, error) {
	m := map[string]string{}
	b, err := os.ReadFile(r.file("packed-refs"))
	if errors.Is(err, os.ErrNotExist) {
		return m, nil
	}
	if err != nil {
		return nil, err
	}
	for _, line := range strings.Split(string(b), "\n") {
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, "^") {
			continue
		}
		oid, name, ok := strings.Cut(strings.TrimSpace(line), " ")
		if !ok || !r.validID(oid) || validRef(name) != nil {
			return nil, errors.New("invalid packed-refs")
		}
		m[name] = oid
	}
	return m, nil
}

func (r *repo) ref(name string) (string, error) {
	for depth := 0; depth < 16; depth++ {
		if err := validRef(name); err != nil {
			return "", err
		}
		path := r.file(name)
		b, err := r.refBytes(name)
		if r.tables && errors.Is(err, os.ErrNotExist) {
			return "", nil
		}
		if errors.Is(err, os.ErrNotExist) || !r.tables && isDir(path) {
			if r.tx != nil && r.tx.packed != nil {
				return r.tx.packed[name], nil
			}
			m, e := r.packedRefs()
			if e == nil && r.tx != nil {
				r.tx.packed = m
			}
			return m[name], e
		}
		if err != nil {
			return "", err
		}
		data := strings.TrimSpace(string(b))
		if strings.HasPrefix(data, "ref: ") {
			name = data[5:]
			continue
		}
		if !r.validID(data) {
			return "", fmt.Errorf("invalid ref %s", name)
		}
		return data, nil
	}
	return "", errors.New("symbolic ref loop")
}

func (r *repo) head() (string, string, error) {
	data, err := r.refBytes("HEAD")
	if err != nil {
		return "", "", err
	}
	name := strings.TrimSpace(string(data))
	if strings.HasPrefix(name, "ref: refs/heads/") {
		name = name[5:]
		id, err := r.ref(name)
		return name, id, err
	}
	if !r.validID(name) {
		return "", "", errors.New("invalid HEAD")
	}
	return "HEAD", name, nil
}

func (r *repo) refs() (map[string]string, error) {
	if r.tables {
		t, e := r.refStack()
		if e != nil {
			return nil, e
		}
		out := map[string]string{}
		for k := range t.refs {
			if !strings.HasPrefix(k, "refs/") {
				continue
			}
			id, e := r.ref(k)
			if e != nil {
				return nil, e
			}
			if id != "" {
				out[k] = id
			}
		}
		return out, nil
	}
	m, err := r.packedRefs()
	if err != nil {
		return nil, err
	}
	err = filepath.WalkDir(r.file("refs"), func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || strings.HasSuffix(p, ".lock") {
			return nil
		}
		rel, err := filepath.Rel(r.commonDir(), p)
		if err != nil {
			return err
		}
		ref := filepath.ToSlash(rel)
		id, err := r.ref(ref)
		if err != nil {
			return err
		}
		if id != "" {
			m[ref] = id
		}
		return nil
	})
	return m, err
}

func keys[T any](m map[string]T) []string {
	result := make([]string, 0, len(m))
	for name := range m {
		result = append(result, name)
	}
	sort.Strings(result)
	return result
}

func printRefs(r *repo, w io.Writer, prefix string) error {
	refs, err := r.refs()
	if err != nil {
		return err
	}
	head, _, err := r.head()
	if err != nil {
		return err
	}
	for _, ref := range keys(refs) {
		if !strings.HasPrefix(ref, prefix) {
			continue
		}
		name := strings.TrimPrefix(ref, prefix)
		switch prefix {
		case "refs/heads/":
			mark := "  "
			if ref == head {
				mark = "* "
			}
			fmt.Fprintln(w, mark+name)
		case "refs/tags/":
			fmt.Fprintln(w, name)
		default:
			fmt.Fprintln(w, refs[ref], ref)
		}
	}
	return nil
}
