package vcs

import (
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

type pathPolicy struct {
	fold, compose, ntfs, hfs, fileMode bool
}

func (r *repo) paths() pathPolicy {
	if r.pathRules == nil {
		win, mac := runtime.GOOS == "windows", runtime.GOOS == "darwin"
		r.pathRules = &pathPolicy{
			fold:     win || r.boolean("core", "ignorecase", mac),
			compose:  r.boolean("core", "precomposeunicode", mac),
			ntfs:     win || r.boolean("core", "protectntfs", false),
			hfs:      mac || r.boolean("core", "protecthfs", false),
			fileMode: !win && r.boolean("core", "filemode", true),
		}
	}
	return *r.pathRules
}

func (r *repo) boolean(section, field string, fallback bool) bool {
	switch strings.ToLower(r.setting(section, field)) {
	case "true", "yes", "on", "1":
		return true
	case "false", "no", "off", "0":
		return false
	}
	return fallback
}

func foldPath(s string) string {
	return strings.Map(func(c rune) rune {
		if c < 128 {
			return unicode.ToUpper(c)
		}
		// SimpleFold cycles through the equivalent runes. Choose a stable key.
		for next := unicode.SimpleFold(c); next < c; next = unicode.SimpleFold(c) {
			c = next
		}
		return c
	}, s)
}

func (r *repo) pathKey(s string) string {
	rules := r.paths()
	if rules.compose {
		s = norm.NFC.String(s)
	}
	if rules.fold {
		s = foldPath(s)
	}
	return s
}

// Resolve aliases when users enable case folding or NFC on a filesystem
// which doesn't do it natively. Worktree writes validate this lookup first.
func (r *repo) work(name string) string {
	p, _ := r.resolveWork(name)
	return p
}

func (r *repo) resolveWork(name string) (string, error) {
	p := filepath.Join(r.root, filepath.FromSlash(name))
	rules := r.paths()
	if name == "" || (!rules.compose && (!rules.fold || runtime.GOOS == "windows")) || exists(p) {
		return p, nil
	}
	current := r.root
	for _, component := range strings.Split(name, "/") {
		parent, err := os.Lstat(current)
		if errors.Is(err, os.ErrNotExist) {
			current = filepath.Join(current, component)
			continue
		}
		if err != nil {
			return p, err
		}
		if !parent.IsDir() || parent.Mode()&os.ModeSymlink != 0 {
			return p, fmt.Errorf("unsafe parent: %s", current)
		}
		selected := component
		if !exists(filepath.Join(current, component)) {
			items, err := os.ReadDir(current)
			if err != nil {
				return p, err
			}
			key := r.pathKey(component)
			for _, d := range items {
				if r.pathKey(d.Name()) != key {
					continue
				}
				if selected != component {
					return p, fmt.Errorf("ambiguous path %q: %s and %s", name, selected, d.Name())
				}
				selected = d.Name()
			}
		}
		current = filepath.Join(current, selected)
	}
	return current, nil
}

func stripHFS(s string) string {
	return strings.Map(func(c rune) rune {
		if c >= 0x200c && c <= 0x200f || c >= 0x202a && c <= 0x202e || c >= 0x206a && c <= 0x206f || c == 0xfeff {
			return -1
		}
		return c
	}, s)
}

func reserved(name string) bool {
	n := strings.TrimRight(strings.ToLower(stripHFS(name)), " .")
	if n == ".git" || n == metadata {
		return true
	}
	// Short aliases of metadata directories on Windows.
	for _, prefix := range []string{"git~", "revflo~"} {
		if rest, ok := strings.CutPrefix(n, prefix); ok && rest != "" && strings.Trim(rest, "0123456789") == "" {
			return true
		}
	}
	return false
}

func ntfsUnsafe(name string) bool {
	if strings.ContainsAny(name, "<>:\"\\|?*") || strings.TrimRight(name, " .") != name {
		return true
	}
	for _, c := range name {
		if c < 32 {
			return true
		}
	}
	stem, _, _ := strings.Cut(strings.ToUpper(name), ".")
	stem = strings.TrimRight(stem, " ")
	switch stem {
	case "CON", "PRN", "AUX", "NUL", "CONIN$", "CONOUT$":
		return true
	}
	if strings.HasPrefix(stem, "COM") || strings.HasPrefix(stem, "LPT") {
		tail := []rune(stem[3:])
		return len(tail) == 1 && strings.ContainsRune("123456789¹²³", tail[0])
	}
	return false
}

func safeName(name string) error {
	if name == "" || strings.HasPrefix(name, "/") || strings.ContainsAny(name, "\\:\x00\r\n") || !utf8.ValidString(name) {
		return fmt.Errorf("unsafe path %q", name)
	}
	for _, component := range strings.Split(name, "/") {
		if component == "" || component == "." || component == ".." || reserved(component) {
			return fmt.Errorf("unsafe path %q", name)
		}
	}
	return nil
}

func (r *repo) validatePath(name string) error {
	if err := safeName(name); err != nil {
		return err
	}
	rules := r.paths()
	for _, part := range strings.Split(name, "/") {
		if rules.ntfs && ntfsUnsafe(part) || rules.hfs && strings.Trim(stripHFS(part), ".") == "" {
			return fmt.Errorf("unsupported filesystem path %q", name)
		}
	}
	if !filepath.IsLocal(filepath.FromSlash(name)) {
		return fmt.Errorf("non-local path %q", name)
	}
	return nil
}

// Check every directory spelling as well as each leaf. On a folding
// filesystem, Foo/a and foo/b would otherwise silently share one directory.
type pathSet struct {
	names map[string]string
	files map[string]bool
}

func newPathSet() pathSet { return pathSet{map[string]string{}, map[string]bool{}} }
func (s pathSet) add(r *repo, name string) error {
	if err := r.validatePath(name); err != nil {
		return err
	}
	for p := name; p != "."; p = path.Dir(p) {
		k := r.pathKey(p)
		if old, found := s.names[k]; found {
			if old != p || s.files[k] != (p == name) {
				return fmt.Errorf("path collision: %q and %q", old, name)
			}
			break
		}
		s.names[k], s.files[k] = p, p == name
	}
	return nil
}

func (r *repo) checkIndexPaths(idx *index) error {
	names := newPathSet()
	aliases := map[string]string{}
	for name, entries := range idx.entries {
		if len(entries) == 0 {
			return fmt.Errorf("empty index record: %s", name)
		}
		key := r.pathKey(name)
		if old, ok := aliases[key]; ok && old != name {
			return fmt.Errorf("index path collision: %q and %q", old, name)
		}
		aliases[key] = name
		// Files and directories may be represented by different conflict stages.
		if entries[0].stage != 0 {
			if err := r.validatePath(name); err != nil {
				return err
			}
			continue
		}
		if err := names.add(r, name); err != nil {
			return err
		}
	}
	return nil
}
func (r *repo) checkSnapshot(files snapshot) error {
	names := newPathSet()
	for name := range files {
		if err := names.add(r, name); err != nil {
			return err
		}
	}
	return nil
}
