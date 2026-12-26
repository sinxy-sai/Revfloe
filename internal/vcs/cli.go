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

const version = "0.6.0-dev"

var usage = map[string]string{
	"upload-pack":   "[--stateless-rpc] [--advertise-refs] <bare-repository>",
	"receive-pack":  "[--stateless-rpc] [--advertise-refs] <bare-repository>",
	"check-attr":    "[--cached | --source revision] [-z] (-a | attr...) [--stdin | -- path...]",
	"update-index":  "[--index-version 2|3|4 | --show-index-version | --[no-]skip-worktree | --[no-]assume-unchanged | --chmod=+x|-x] [path...]",
	"reflog":        "[show | list | exists | write | delete | drop | expire] [options] [ref]",
	"recover":       "[--status | --abort | --continue]",
	"serve":         "[--port number] [--allow-push] [--tls-cert file --tls-key file] [--auth]",
	"credential":    "<fill | approve | reject | capability>",
	"ls-remote":     "[--symref] [--heads] [--tags] [--refs] [remote | repository]",
	"restore":       "[--staged] [--worktree] [--source revision] <path...>",
	"reset":         "[--soft | --mixed | --hard] [revision]",
	"cherry-pick":   "<commit>",
	"revert":        "<commit>",
	"rebase":        "<upstream>",
	"config":        "<key> [value]",
	"init":          "[--git | --bare] [-b branch] [directory]",
	"clone":         "[--git] [-b branch] <repository> [directory]",
	"add":           "[-A | -N | --renormalize] [-f] [--sparse] [path...]",
	"rm":            "[-r] [--cached] [-f] <path...>",
	"commit":        "-m <message>",
	"status":        "[-s | --short | --porcelain]",
	"diff":          "[--cached | --staged] [--name-only]",
	"log":           "[-g] [--oneline] [-n count] [revision]",
	"branch":        "[--show-current | -d name | name [start]]",
	"switch":        "[-c name [start] | --detach revision | branch]",
	"checkout":      "[-b name [start] | branch | revision directory]",
	"merge":         "[--ff-only] [-m message] <revision> | --abort",
	"tag":           "[-a] [-m message] [name [revision]]",
	"remote":        "[-v | add name location | set-url [--push] name location | get-url [--push] name]",
	"fetch":         "[remote]",
	"push":          "[-u] [remote [branch]]",
	"pull":          "[--ff-only] [remote [branch]]",
	"ls-files":      "[-s] [-u | --resolve-undo] [-v | -t] [-z] [--eol] [path...]",
	"hash-object":   "[-w] [-t type] [--path name | --no-filters] <file>",
	"cat-file":      "(-p | -t | -s | type) <object>",
	"ls-tree":       "[-r] <tree-ish>",
	"rev-parse":     "[--show-toplevel | --git-dir | --abbrev-ref HEAD | revision]",
	"show-ref":      "",
	"check-ignore":  "<path...>",
	"merge-base":    "<revision> <revision>",
	"fsck":          "[--no-reflogs] [--full]",
	"count-objects": "[-v] [-H]",
	"verify-pack":   "[-v] [pack.idx...]",
	"repack":        "[-a] [-d] [--dry-run] [--window n] [--depth n]",
	"prune":         "[-n] [-v] [--expire date]",
	"gc":            "[--dry-run] [--auto] [--aggressive] [--prune date | --no-prune]",
	"pack-objects":  "--stdout [--all | --revs] [--delta-base-offset] [--window n] [--depth n]",
	"index-pack":    "--stdin",
	"show":          "[revision[:path]]",
}

func help(out io.Writer) {
	fmt.Fprintln(out, "Revfloe", version, "— distributed version control")
	fmt.Fprintln(out, "Usage: revfloe [-C directory] <command> [options]")
	fmt.Fprintln(out, "\nStart       init  clone  remote  config")
	fmt.Fprintln(out, "Work        add  rm  status  diff  commit  check-ignore  check-attr")
	fmt.Fprintln(out, "History     log  reflog  show  branch  switch  checkout  merge  tag")
	fmt.Fprintln(out, "Edit        restore  reset  revert  cherry-pick  rebase  recover")
	fmt.Fprintln(out, "Sync        ls-remote  fetch  pull  push  credential  serve")
	fmt.Fprintln(out, "Services    upload-pack  receive-pack")
	fmt.Fprintln(out, "Storage     count-objects  repack  gc  prune  verify-pack  pack-objects  index-pack")
	fmt.Fprintln(out, "Inspect     ls-files  update-index  ls-tree  cat-file  hash-object  rev-parse  show-ref  merge-base  fsck")
	fmt.Fprintln(out, "\nRun revfloe <command> --help for usage.")
}

type options map[string]string

func (o options) has(k string) bool { _, ok := o[k]; return ok }
func (o options) get(k, def string) string {
	if o.has(k) {
		return o[k]
	}
	return def
}

func parseOptions(cmd string, args []string) (options, []string, error) {
	flags := map[string]string{
		"upload-pack":  "--stateless-rpc --advertise-refs",
		"receive-pack": "--stateless-rpc --advertise-refs",
		"check-attr":   "--all -a --cached --source: --stdin -z",
		"update-index": "--index-version: --show-index-version --assume-unchanged --no-assume-unchanged --skip-worktree --no-skip-worktree --chmod:",
		"recover":      "--status --abort --continue",
		"reflog":       "--all --single-worktree --date: --format: --pretty: --oneline -n: --max-count: --no-abbrev --dry-run --verbose --rewrite --updateref --stale-fix --expire: --expire-unreachable:",
		"serve":        "--port: --allow-push --tls-cert: --tls-key: --auth",
		"ls-remote":    "--heads --branches -h --tags -t --refs --symref",
		"restore":      "--staged -S --worktree -W --source: -s:", "reset": "--soft --mixed --hard",
		"init": "--git --bare -b: --initial-branch:", "clone": "--git -b: --branch:",
		"add": "-A --all -f --force --renormalize -N --intent-to-add --sparse", "rm": "-r --cached -f --force", "commit": "-m: --message:",
		"status": "-s --short --porcelain", "diff": "--cached --staged --name-only",
		"log": "--oneline -n: --max-count: -g --walk-reflogs", "fsck": "--no-reflogs --full",
		"count-objects": "-v --verbose -H --human-readable -vH",
		"verify-pack":   "-v --verbose",
		"repack":        "-a -A --all -d --delete -ad -da -Ad -dA -n --dry-run --window: --depth:",
		"prune":         "-n --dry-run -v --verbose --expire:",
		"gc":            "--prune: --no-prune --aggressive --auto --dry-run -n",
		"pack-objects":  "--stdout --revs --all --delta-base-offset --window: --depth:",
		"index-pack":    "--stdin", "branch": "--show-current -d",
		"switch": "-c --create --detach", "checkout": "-b --detach", "merge": "--ff-only --abort -m:",
		"tag": "-a -m:", "remote": "-v --verbose --push", "push": "-u --set-upstream", "pull": "--ff-only",
		"ls-files": "--stage -s --eol -t -v -z -u --unmerged --resolve-undo", "hash-object": "-w -t: --no-filters --path:", "cat-file": "-t -s -p",
		"ls-tree": "-r", "rev-parse": "--show-toplevel --git-dir --abbrev-ref --revfloe-type:",
	}
	if cmd == "reflog" && len(args) > 0 && (args[0] == "expire" || args[0] == "delete") {
		flags[cmd] = strings.Replace(flags[cmd], " -n: ", " -n ", 1)
	}
	allowed := map[string]bool{}
	for _, name := range strings.Fields(flags[cmd]) {
		allowed[strings.TrimSuffix(name, ":")] = strings.HasSuffix(name, ":")
	}
	argsOut := []string{}
	opts := options{}
	for i := 0; i < len(args); i++ {
		token := args[i]
		if token == "--" {
			if cmd == "check-attr" {
				opts["--"] = strconv.Itoa(len(argsOut))
			}
			argsOut = append(argsOut, args[i+1:]...)
			break
		}
		if !strings.HasPrefix(token, "-") || token == "-" {
			argsOut = append(argsOut, token)
			continue
		}
		flag, v, inline := strings.Cut(token, "=")
		needs, ok := allowed[flag]
		if !ok {
			return nil, nil, fmt.Errorf("unknown option %s", flag)
		}
		if needs && !inline {
			i++
			if i >= len(args) {
				return nil, nil, fmt.Errorf("missing argument for %s", flag)
			}
			v = args[i]
		}
		if !needs && inline {
			return nil, nil, fmt.Errorf("unexpected value for %s", flag)
		}
		opts[flag] = v
	}
	return opts, argsOut, nil
}

func Run(args []string, out io.Writer) error {
	if len(args) >= 2 && args[0] == "-C" {
		previous, err := os.Getwd()
		if err != nil {
			return err
		}
		if err = os.Chdir(args[1]); err != nil {
			return err
		}
		defer os.Chdir(previous)
		args = args[2:]
	}
	if len(args) == 0 || args[0] == "--help" || args[0] == "-h" || args[0] == "help" {
		help(out)
		return nil
	}
	if args[0] == "--version" || args[0] == "version" {
		fmt.Fprintln(out, "revfloe", version)
		return nil
	}
	cmd := args[0]
	syntax, ok := usage[cmd]
	if !ok {
		return fmt.Errorf("unknown command %q", cmd)
	}
	invalid := fmt.Errorf("usage: revfloe %s %s", cmd, syntax)
	if len(args) > 1 && (args[1] == "-h" && cmd != "ls-remote" || args[1] == "--help") {
		fmt.Fprintln(out, invalid)
		return nil
	}
	opt, a, err := parseOptions(cmd, args[1:])
	if err != nil {
		return err
	}
	arg := func(i int, def string) string {
		if i < len(a) {
			return a[i]
		}
		return def
	}
	switch cmd {
	case "upload-pack", "receive-pack":
		if len(a) != 1 {
			return invalid
		}
		return packService(cmd, a[0], opt, os.Stdin, out)
	case "credential":
		if len(a) != 1 {
			return invalid
		}
		return credentialCommand(a[0], os.Stdin, out)
	case "ls-remote":
		if len(a) > 1 {
			return invalid
		}
		return lsRemote(arg(0, "origin"), opt, out)
	case "init":
		if len(a) > 1 || opt.has("--bare") && opt.has("--git") {
			return invalid
		}
		r, err := initRepo(arg(0, "."), opt.get("-b", opt.get("--initial-branch", "master")), opt.has("--bare"), opt.has("--git"))
		if err == nil {
			fmt.Fprintln(out, "Initialized empty repository in", r.dir)
		}
		return err
	case "clone":
		if len(a) < 1 || len(a) > 2 {
			return invalid
		}
		return cloneRepo(a[0], arg(1, ""), opt.get("-b", opt["--branch"]), opt.has("--git"), out)
	case "hash-object":
		if len(a) != 1 {
			return invalid
		}
		return hashObject(a[0], opt, out)
	}
	r, err := discover(".", true, cmd == "recover")
	if err != nil {
		return err
	}
	if r.bare {
		switch cmd {
		case "restore", "reset", "revert", "cherry-pick", "rebase", "add", "rm", "diff", "status", "switch", "checkout", "merge", "pull", "commit", "ls-files", "update-index", "check-ignore":
			return errors.New("a worktree is required")
		}
	}
	if cmd == "recover" {
		if len(a) != 0 || len(opt) > 1 {
			return invalid
		}
		return r.recoverTransaction(opt.has("--status"), opt.has("--continue"), out)
	}
	execute := func(out io.Writer) error { return r.execute(cmd, opt, a, out, invalid) }
	mutating := false
	switch cmd {
	case "commit", "add", "rm", "reset", "switch", "restore", "cherry-pick", "rebase", "revert", "merge":
		mutating = true
	case "update-index":
		mutating = !opt.has("--show-index-version")
	case "branch", "tag":
		mutating = len(a) > 0
	case "checkout":
		mutating = len(a) != 2 || opt.has("-b")
	case "reflog":
		mutating = isLogMutation(arg(0, ""))
	}
	if !mutating {
		return execute(out)
	}
	var report strings.Builder
	if err = r.mutate(cmd, func() error { return execute(&report) }); err != nil {
		return err
	}
	_, err = io.WriteString(out, report.String())
	return err
}

func (r *repo) execute(cmd string, opt options, a []string, out io.Writer, invalid error) error {
	arg := func(i int, def string) string {
		if i < len(a) {
			return a[i]
		}
		return def
	}

	ref, _, err := r.head()
	if err != nil {
		return err
	}
	active := strings.TrimPrefix(ref, "refs/heads/")
	switch cmd {
	case "reflog":
		return r.reflog(opt, a, out)
	case "serve":
		if len(a) != 0 {
			return invalid
		}
		return r.serve(opt, out)
	case "check-attr":
		return r.checkAttr(a, opt, out)
	case "update-index":
		return r.updateIndex(a, opt, out)
	case "config":
		if len(a) < 1 || len(a) > 2 {
			return invalid
		}
		a[0] = strings.ToLower(a[0])
		switch a[0] {
		case "user.name", "user.email", "core.autocrlf", "core.logallrefupdates", "core.eol", "core.safecrlf", "core.ignorecase", "core.filemode", "core.protectntfs", "core.protecthfs", "core.precomposeunicode", "core.attributesfile", "index.version", "index.skiphash", "gc.auto", "gc.autopacklimit", "gc.pruneexpire", "protocol.version":
		default:
			return invalid
		}
		section, key, _ := strings.Cut(a[0], ".")
		if len(a) == 1 {
			v := r.setting(section, key)
			if v == "" {
				return fmt.Errorf("%s is not configured", a[0])
			}
			fmt.Fprintln(out, v)
			return nil
		}
		if a[0] == "core.logallrefupdates" && a[1] != "true" && a[1] != "false" && a[1] != "always" {
			return invalid
		}
		if a[0] == "core.autocrlf" && a[1] != "true" && a[1] != "false" && a[1] != "input" {
			return invalid
		}
		switch a[0] {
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
		case "gc.auto", "gc.autopacklimit":
			if n, err := strconv.Atoi(a[1]); err != nil || n < 0 {
				return invalid
			}
		case "gc.pruneexpire":
			if _, err := logTime(a[1], time.Now()); err != nil {
				return invalid
			}
		case "core.attributesfile":
			a[1] = filepath.ToSlash(a[1])
		case "core.ignorecase", "core.filemode", "core.protectntfs", "core.protecthfs", "core.precomposeunicode", "index.skiphash":
			if a[1] != "true" && a[1] != "false" {
				return invalid
			}
		}
		if strings.TrimSpace(a[1]) == "" || strings.ContainsAny(a[1], "\"<>#;\\") {
			return invalid
		}
		return r.appendConfig(section, key, a[1])
	case "restore":
		if len(a) == 0 {
			return invalid
		}
		staged := opt.has("--staged") || opt.has("-S")
		return r.restore(a, opt.get("--source", opt["-s"]), staged, !staged || opt.has("--worktree") || opt.has("-W"))
	case "reset":
		if len(a) > 1 || len(opt) > 1 {
			return invalid
		}
		return r.reset(arg(0, "HEAD"), opt.has("--soft"), opt.has("--hard"))
	case "revert", "cherry-pick", "rebase":
		if len(a) != 1 {
			return invalid
		}
		return r.replay(cmd, a[0], out)
	case "add":
		if len(a) == 0 && (opt.has("-A") || opt.has("--all") || opt.has("--renormalize")) {
			a = []string{r.root}
		}
		if len(a) == 0 {
			return invalid
		}
		return r.add(a, opt)
	case "rm":
		if len(a) == 0 {
			return invalid
		}
		return r.remove(a, opt.has("--cached"), opt.has("-r"), opt.has("-f") || opt.has("--force"))
	case "status":
		if len(a) > 0 {
			return invalid
		}
		return r.status(out, len(opt) > 0)
	case "commit":
		if len(a) != 0 {
			return invalid
		}
		return r.commitIndex(opt.get("-m", opt["--message"]), out)
	case "diff":
		if len(a) > 0 {
			return invalid
		}
		return r.diff(out, opt.has("--cached") || opt.has("--staged"), opt.has("--name-only"))
	case "check-ignore":
		cache := ignoreRules{}
		for _, p := range a {
			rel, err := r.relative(p)
			if err != nil {
				return err
			}
			if r.ignored(rel, cache) {
				fmt.Fprintln(out, p)
			}
		}
		return nil
	case "branch":
		if opt.has("--show-current") {
			if ref != "HEAD" {
				fmt.Fprintln(out, active)
			}
			return nil
		}
		if len(a) == 0 {
			return printRefs(r, out, "refs/heads/")
		}
		if len(a) > 2 {
			return invalid
		}
		return r.branch(a[0], arg(1, ""), opt.has("-d"))
	case "switch", "checkout":
		if len(a) < 1 || len(a) > 2 {
			return invalid
		}
		create := opt.has("-c") || opt.has("--create") || opt.has("-b")
		if cmd == "checkout" && len(a) == 2 && !create {
			return r.export(a[0], a[1])
		}
		if !create && len(a) != 1 {
			return invalid
		}
		return r.switchBranch(a[0], arg(1, ""), create, opt.has("--detach"))
	case "merge":
		if opt.has("--abort") {
			if len(a) > 0 || len(opt) > 1 {
				return invalid
			}
			return r.abortMerge()
		}
		if len(a) != 1 {
			return invalid
		}
		id, err := r.resolve(a[0])
		if err != nil {
			return err
		}
		return r.merge(id, a[0], opt["-m"], opt.has("--ff-only"), out)
	case "merge-base":
		if len(a) != 2 {
			return invalid
		}
		left, err := r.resolve(a[0])
		if err != nil {
			return err
		}
		right, err := r.resolve(a[1])
		if err != nil {
			return err
		}
		id, err := r.base(left, right)
		if err != nil {
			return err
		}
		if id == "" {
			return errors.New("no common ancestor")
		}
		fmt.Fprintln(out, id)
	case "remote":
		if opt.has("--push") && arg(0, "") != "set-url" && arg(0, "") != "get-url" {
			return invalid
		}
		if len(a) == 3 && a[0] == "set-url" {
			return r.setRemoteURL(a[1], a[2], opt.has("--push"))
		}
		if len(a) == 0 {
			return r.remotes(out, len(opt) != 0)
		}
		if len(a) == 3 && a[0] == "add" {
			return r.addRemote(a[1], a[2])
		}
		if len(a) == 2 && a[0] == "get-url" {
			loc, err := r.remoteLocation(a[1], opt.has("--push"))
			if err == nil {
				fmt.Fprintln(out, loc)
			}
			return err
		}
		return invalid
	case "fetch", "pull", "push":
		if len(a) > 2 || cmd == "fetch" && len(a) > 1 {
			return invalid
		}
		name := arg(0, r.config(branchSection(active), "remote"))
		if name == "" {
			name = "origin"
		}
		branch := arg(1, active)
		if cmd == "push" {
			return r.push(name, branch, opt.has("-u") || opt.has("--set-upstream"), out)
		}
		if _, err := r.fetch(name, out); err != nil {
			return err
		}
		if cmd == "pull" {
			if ref == "HEAD" {
				return errors.New("pull requires an active branch")
			}
			tracking := "refs/remotes/" + name + "/" + branch
			id, err := r.resolve(tracking)
			if err != nil {
				return err
			}
			return r.mutate("pull", func() error { return r.merge(id, tracking, "", opt.has("--ff-only"), out) })
		}
	case "ls-files":
		return r.listFiles(opt, a, out)
	case "show-ref":
		return printRefs(r, out, "")
	case "tag":
		if len(a) == 0 {
			return printRefs(r, out, "refs/tags/")
		}
		if len(a) > 2 {
			return invalid
		}
		name := "refs/tags/" + a[0]
		if err = validRef(name); err != nil {
			return err
		}
		id, err := r.resolve(arg(1, "HEAD"))
		if err != nil {
			return err
		}
		if opt.has("-a") || opt.has("-m") {
			obj, err := r.read(id)
			if err != nil {
				return err
			}
			who, err := r.signature("COMMITTER")
			if err != nil {
				return err
			}
			raw := fmt.Sprintf("object %s\ntype %s\ntag %s\ntagger %s\n\n%s\n", id, obj.kind, a[0], who, opt.get("-m", a[0]))
			id, err = r.put(object{"tag", []byte(raw)})
			if err != nil {
				return err
			}
		}
		return r.update(name, "", id, "tag: "+a[0])
	case "rev-parse":
		if opt.has("--git-dir") {
			fmt.Fprintln(out, r.dir)
			return nil
		}
		if opt.has("--show-toplevel") {
			fmt.Fprintln(out, r.root)
			return nil
		}
		if len(a) != 1 {
			return invalid
		}
		if opt.has("--abbrev-ref") && a[0] == "HEAD" {
			fmt.Fprintln(out, active)
			return nil
		}
		id, err := r.resolve(a[0])
		if err != nil {
			return err
		}
		if kind := opt["--revfloe-type"]; kind != "" {
			id, err = r.peel(id, kind)
			if err != nil {
				return err
			}
		}
		fmt.Fprintln(out, id)
	case "cat-file", "ls-tree", "log", "show":
		if cmd == "log" && (opt.has("-g") || opt.has("--walk-reflogs")) {
			delete(opt, "-g")
			delete(opt, "--walk-reflogs")
			return r.reflog(opt, append([]string{"show"}, a...), out)
		}
		if len(a) > 1 && cmd != "cat-file" || cmd == "cat-file" && (len(a) < 1 || len(a) > 2) {
			return invalid
		}
		return r.inspect(cmd, a, opt, out)
	case "gc", "repack", "prune", "count-objects", "verify-pack", "pack-objects", "index-pack":
		return r.storageCommand(cmd, opt, a, os.Stdin, out, invalid)
	case "fsck":
		if len(a) != 0 {
			return invalid
		}
		ids, err := r.roots(!opt.has("--no-reflogs"), false)
		if err != nil {
			return err
		}
		if opt.has("--full") {
			if err = r.verifyPacks(nil, false, out); err != nil {
				return err
			}
			loose, err := r.looseObjects()
			if err != nil {
				return err
			}
			for id := range loose {
				if _, err := r.readLoose(id); err != nil {
					return err
				}
			}
		}
		verified, err := r.reachable(ids, nil)
		if err != nil {
			return err
		}
		fmt.Fprintf(out, "Verified %d reachable objects\n", len(verified))
	default:
		return invalid
	}
	return nil
}

func (r *repo) export(rev, dest string) error {
	id, err := r.resolve(rev)
	if err != nil {
		return err
	}
	files, err := r.files(id)
	if err != nil {
		return err
	}
	if err = os.MkdirAll(dest, 0755); err != nil {
		return err
	}
	entries, err := os.ReadDir(dest)
	if err != nil {
		return err
	}
	if len(entries) > 0 {
		return errors.New("export directory is not empty")
	}
	root, err := canonical(dest)
	if err != nil {
		return err
	}
	if err = r.checkSnapshot(files); err != nil {
		return err
	}
	source := r.attributesFor(files, fromTree)
	for _, name := range keys(files) {
		e := files[name]
		if e.mode != 0100644 && e.mode != 0100755 {
			return fmt.Errorf("unsupported file: %s", name)
		}
		o, err := r.read(e.id)
		if err != nil {
			return err
		}
		p := filepath.Join(root, filepath.FromSlash(name))
		if err = os.MkdirAll(filepath.Dir(p), 0755); err != nil {
			return err
		}
		if exists(p) {
			return fmt.Errorf("duplicate file: %s", name)
		}
		data, err := source.checkout(name, e, o.data)
		if err != nil {
			return err
		}
		if err = os.WriteFile(p, data, os.FileMode(e.mode&0777)); err != nil {
			return err
		}
	}
	return nil
}

func (r *repo) inspect(cmd string, args []string, opt options, out io.Writer) error {
	name := "HEAD"
	if len(args) > 0 {
		name = args[len(args)-1]
	}
	name, filename, hasFile := strings.Cut(name, ":")
	id, err := r.resolve(name)
	if err != nil {
		return err
	}
	if hasFile {
		tree, err := r.files(id)
		if err != nil {
			return err
		}
		item, ok := tree[filename]
		if !ok {
			return fmt.Errorf("unknown path %s", filename)
		}
		id = item.id
	}
	if cmd == "log" {
		id, err = r.peel(id, "commit")
		if err != nil {
			return err
		}
		count, err := strconv.Atoi(opt.get("-n", opt.get("--max-count", "-1")))
		if err != nil {
			return err
		}
		pending := []string{id}
		seen := map[string]bool{}
		for len(pending) > 0 && count != 0 {
			id = pending[0]
			pending = pending[1:]
			if seen[id] {
				continue
			}
			seen[id] = true
			count--
			o, err := r.read(id)
			if err != nil {
				return err
			}
			c, err := decodeCommit(o)
			if err != nil {
				return err
			}
			if opt.has("--oneline") {
				fmt.Fprintln(out, id[:7], strings.Split(c.message, "\n")[0])
			} else {
				fmt.Fprintf(out, "commit %s\n%s\n", id, o.data)
			}
			pending = append(pending, c.parents...)
		}
		return nil
	}
	if cmd == "ls-tree" {
		id, err = r.peel(id, "tree")
	} else if len(args) == 2 {
		id, err = r.peel(id, args[0])
	}
	if err != nil {
		return err
	}
	obj, err := r.read(id)
	if err != nil {
		return err
	}
	if opt.has("-t") {
		fmt.Fprintln(out, obj.kind)
		return nil
	}
	if opt.has("-s") {
		fmt.Fprintln(out, len(obj.data))
		return nil
	}
	if cmd == "ls-tree" || obj.kind == "tree" && opt.has("-p") {
		var tree snapshot
		if opt.has("-r") {
			tree, err = r.files(id)
		} else {
			tree, err = decodeTree(obj.data)
		}
		if err != nil {
			return err
		}
		for _, p := range treeOrder(tree) {
			e := tree[p]
			kind := "blob"
			if e.mode == 040000 {
				kind = "tree"
			} else if e.mode == 0160000 {
				kind = "commit"
			}
			fmt.Fprintf(out, "%06o %s %s\t%s\n", e.mode, kind, e.id, p)
		}
		return nil
	}
	_, err = out.Write(obj.data)
	return err
}
