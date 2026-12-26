package vcs

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

func (r *repo) withEnvironment() (*repo, error) {
	r.configItems()
	if r.cfgErr != nil {
		return nil, r.cfgErr
	}
	if dir := os.Getenv("GIT_WORK_TREE"); dir != "" {
		p, e := canonical(dir)
		if e != nil || !isDir(p) {
			return nil, errors.New("invalid worktree")
		}
		r.bare = false
		r.root = p
	}
	if path := os.Getenv("GIT_INDEX_FILE"); path != "" {
		p, e := filepath.Abs(path)
		if e != nil {
			return nil, e
		}
		if key(p) != key(r.file("index")) {
			for _, base := range []string{r.dir, r.commonDir()} {
				if rel, err := filepath.Rel(base, p); err == nil && filepath.IsLocal(rel) && (filepath.Base(rel) != rel || !strings.Contains(strings.ToLower(rel), "index") || strings.HasSuffix(strings.ToLower(rel), ".lock")) {
					return nil, errors.New("unsafe alternate index path")
				}
			}
			r.indexFile = p
		}
	}
	return r, nil
}
func Run(args []string, out io.Writer) error { return runGlobal(args, out, 0) }
func runGlobal(args []string, out io.Writer, depth int) error {
	vars := map[string]*string{}
	set := func(k, v string) {
		if _, ok := vars[k]; !ok {
			old, found := os.LookupEnv(k)
			if found {
				vars[k] = &old
			} else {
				vars[k] = nil
			}
		}
		os.Setenv(k, v)
	}
	defer func() {
		for k, v := range vars {
			if v == nil {
				os.Unsetenv(k)
			} else {
				os.Setenv(k, *v)
			}
		}
	}()
	for len(args) > 0 {
		k, v, inline := strings.Cut(args[0], "=")
		switch k {
		case "--no-pager", "--paginate", "--no-optional-locks", "--literal-pathspecs", "--no-replace-objects", "--no-lazy-fetch":
			if k == "--no-replace-objects" {
				set("GIT_NO_REPLACE_OBJECTS", "1")
			}
			if k == "--no-lazy-fetch" {
				set("GIT_NO_LAZY_FETCH", "1")
			}
			args = args[1:]
			continue
		case "-C", "-c", "--git-dir", "--work-tree", "--config-env":
			if !inline {
				if len(args) < 2 {
					return errors.New("missing global option value")
				}
				args = args[1:]
				v = args[0]
			}
			args = args[1:]
			switch k {
			case "-C":
				if v != "" {
					prev, e := os.Getwd()
					if e != nil {
						return e
					}
					if e = os.Chdir(v); e != nil {
						return e
					}
					defer os.Chdir(prev)
				}
			case "--git-dir":
				set("GIT_DIR", v)
			case "--work-tree":
				set("GIT_WORK_TREE", v)
			default:
				name, value, eq := strings.Cut(v, "=")
				if !eq {
					value = "true"
				}
				if k == "--config-env" {
					val, ok := os.LookupEnv(value)
					if !ok {
						return fmt.Errorf("missing environment variable %s", value)
					}
					value = val
				}
				if _, _, _, e := configKey(name); e != nil {
					return e
				}
				n, e := configCount()
				if e != nil {
					return e
				}
				set(fmt.Sprint("GIT_CONFIG_KEY_", n), name)
				set(fmt.Sprint("GIT_CONFIG_VALUE_", n), value)
				set("GIT_CONFIG_COUNT", strconv.Itoa(n+1))
			}
			continue
		}
		break
	}
	return runCommand(args, out, depth)
}
func runAlias(name string, args []string, out io.Writer, depth int) error {
	r, e := openRepo(".", true)
	if errors.Is(e, errNoRepo) {
		r = &repo{}
	} else if e != nil {
		return e
	}
	s := r.setting("alias", name)
	if s == "" {
		return fmt.Errorf("unknown command %q", name)
	}
	if strings.HasPrefix(s, "!") {
		return errors.New("shell aliases are disabled")
	}
	argv, e := literalArgs(s)
	if e != nil {
		return e
	}
	return runGlobal(append(argv, args...), out, depth+1)
}
func gitDate(v string) (time.Time, error) {
	if v == "" || v == "now" {
		return time.Now(), nil
	}
	parts := strings.Fields(strings.TrimPrefix(v, "@"))
	if len(parts) == 1 || len(parts) == 2 {
		if n, e := strconv.ParseInt(parts[0], 10, 64); e == nil && n >= 0 {
			loc := time.Local
			if len(parts) == 2 {
				z, e := time.Parse("-0700", parts[1])
				if e != nil {
					return time.Time{}, e
				}
				loc = z.Location()
			}
			return time.Unix(n, 0).In(loc), nil
		}
	}
	for _, pattern := range []string{time.RFC3339, time.RFC1123Z, "2006-01-02 15:04:05 -0700", "2006-01-02 15:04:05", "2006-01-02"} {
		if t, e := time.ParseInLocation(pattern, v, time.Local); e == nil {
			return t, nil
		}
	}
	return time.Time{}, errors.New("invalid Git date")
}
