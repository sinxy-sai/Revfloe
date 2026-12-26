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

const version = "0.11.0-dev"

var usage = map[string]string{
	"submodule":         "[add [-b branch] repository [path] | init | sync | status | update [--init] [--remote] [--recursive]] [path...]",
	"lfs":               "track | untrack | ls-files | status | fsck | fetch | pull | checkout | push [remote] [revision]",
	"promisor":          "list | fetch",
	"sparse-checkout":   "init | set | add | list | reapply | disable [--cone | --no-cone] [--sparse-index | --no-sparse-index] [directory...]",
	"worktree":          "list [--porcelain] | add [-b branch | --detach] path [revision] | remove | lock | unlock | prune",
	"stash":             "[push [-u] [-k] [-m message] | list | show [-p] | apply | pop | drop | clear] [stash]",
	"clean":             "-n | -f [-d] [-x | -X] [-- paths...]",
	"blame":             "[-L start,end] [--porcelain | --line-porcelain] [revision] -- file",
	"bisect":            "start [bad [good...]] | good | bad | skip | reset | log | visualize | run <command> [args...]",
	"grep":              "[-invlFc] [--cached] pattern [revision] [-- paths...]",
	"archive":           "[--format tar|tar.gz|zip] [-o output] [--prefix prefix] revision [paths...]",
	"bundle":            "create file (--all | revision...) | verify file | list-heads file | unbundle file",
	"upload-pack":       "[--stateless-rpc] [--advertise-refs] <bare-repository>",
	"receive-pack":      "[--stateless-rpc] [--advertise-refs] <bare-repository>",
	"check-attr":        "[--cached | --source revision] [-z] (-a | attr...) [--stdin | -- path...]",
	"update-index":      "[--index-version 2|3|4 | --show-index-version | --[no-]skip-worktree | --[no-]assume-unchanged | --chmod=+x|-x] [path...]",
	"reflog":            "[show | list | exists | write | delete | drop | expire] [options] [ref]",
	"recover":           "[--status | --abort | --continue]",
	"serve":             "[--port number] [--allow-push] [--tls-cert file --tls-key file] [--auth]",
	"credential":        "<fill | approve | reject | capability>",
	"ls-remote":         "[--symref] [--heads] [--tags] [--refs] [--exit-code] [remote | repository] [pattern...]",
	"restore":           "[--staged [-p]] [--worktree] [--source revision | --ours | --theirs | --merge [--conflict style]] <path...>",
	"reset":             "[--soft | --mixed | --hard] [revision] | -p [revision] [-- paths...]",
	"cherry-pick":       "[-n] [-x] [-m parent] <commit... | range> | --continue | --skip | --abort | --quit",
	"revert":            "[-n] [-m parent] <commit... | range> | --continue | --skip | --abort | --quit",
	"rev-list":          "[--count | --objects | --parents] [--all | revision...] [-- paths...]",
	"apply":             "[--check | --stat] [--index | --cached | --3way] [-R] [-p n] [patch...]",
	"format-patch":      "[--stdout | -o directory] [-1 | --root] <revision | range>",
	"am":                "[--3way] [mailbox...] | --continue | --skip | --abort | --quit",
	"patch-id":          "[--stable | --unstable | --verbatim] < patch",
	"rerere":            "[status | remaining | diff | clear | forget <path...>]",
	"rebase":            "[-i | --interactive] [--todo file] [--autosquash] [--onto commit] [-r | --rebase-merges] [--autostash] [-x command] [<upstream> | --root] | --continue | --skip | --abort | --quit | --edit-todo | --show-current-patch",
	"config":            "<key> [value]",
	"init":              "[--git | --bare] [--object-format sha1|sha256] [--ref-format files|reftable] [-b branch] [directory]",
	"clone":             "[--git] [--recurse-submodules] [--sparse] [--filter spec] [-n] [-b branch] [-o origin] [--depth n | --shallow-since date | --shallow-exclude ref] [--single-branch | --no-single-branch] [--no-tags] <repository> [directory]",
	"add":               "[-A | -N | -p | -i | --renormalize] [-f] [--sparse] [path...]",
	"rm":                "[-r] [--cached] [-f] <path...>",
	"commit":            "[-m <message>] [--amend [--no-edit]]",
	"mv":                "<source> <destination>",
	"status":            "[-s | --short | --porcelain] [--find-renames[=n%] | --no-renames]",
	"diff":              "[--cached] [--name-only | --name-status | --check | --stat | --numstat] [-U n] [--word-diff] [--color] [--diff-algorithm name] [-C | -M[n%] | --no-renames] [--base | --ours | --theirs] [revision [revision]] [-- paths...]",
	"log":               "[-g] [--oneline] [--graph] [--decorate] [--all] [-n count] [--format text] [--author pattern] [--grep pattern] [--since date] [--follow] [-p] [revision...] [-- paths...]",
	"branch":            "[--show-current | -r | -a | -d name | -rd remote/branch | -u remote/branch [name] | --unset-upstream [name] | name [start]]",
	"switch":            "[-c name [start] | --detach revision | branch]",
	"checkout":          "[-b name [start] | branch | revision directory | --ours | --theirs | -m] [-- paths...]",
	"merge":             "[--ff-only | --no-ff | --squash] [--no-commit] [-s strategy] [-X option] [-m message] <revision...> | --continue | --abort | --quit",
	"tag":               "[-a] [-m message] [name [revision]]",
	"remote":            "[-v | add [-t branch] name url | rename old new | remove name | set-url | get-url | show | update | prune [-n] | set-head | set-branches]",
	"fetch":             "[--filter spec] [--refetch] [--all | remote [refspec...]] [--refmap=spec] [--prune] [--prune-tags] [--dry-run] [--tags | --no-tags] [--depth n | --deepen n | --unshallow]",
	"push":              "[-u] [--atomic] [--dry-run] [--force-with-lease[=ref:expected]] [--delete | --all | --tags] [remote [refspec...]]",
	"pull":              "[--ff-only | --rebase] [--autostash] [--prune] [--depth n | --deepen n | --unshallow] [remote [branch]]",
	"ls-files":          "[-s] [-u | --resolve-undo] [-v | -t] [-z] [--eol] [path...]",
	"hash-object":       "[-w] [-t type] [--path name | --no-filters] <file>",
	"cat-file":          "(-p | -t | -s | type) <object>",
	"ls-tree":           "[-r] <tree-ish>",
	"rev-parse":         "[--show-object-format | --show-ref-format | --show-toplevel | --git-dir | --is-shallow-repository | --abbrev-ref HEAD | revision]",
	"show-ref":          "",
	"check-ignore":      "<path...>",
	"merge-base":        "[--all] <revision> <revision>",
	"fsck":              "[--no-reflogs] [--full]",
	"count-objects":     "[-v] [-H]",
	"verify-pack":       "[-v] [pack.idx...]",
	"repack":            "[-a] [-d] [--dry-run] [--window n] [--depth n]",
	"prune":             "[-n] [-v] [--expire date]",
	"gc":                "[--dry-run] [--auto] [--aggressive] [--prune date | --no-prune]",
	"pack-objects":      "--stdout [--all | --revs] [--delta-base-offset] [--window n] [--depth n]",
	"fsmonitor--daemon": "start | run | status | stop | query [2] [token]",
	"maintenance":       "run [--auto | --schedule=hourly|daily|weekly] [--task=name...] | start [--interval=duration] | stop | status",
	"pack-refs":         "[--all]",
	"refs":              "verify | optimize",
	"commit-graph":      "write [--reachable | --stdin-commits] [--append] | verify",
	"multi-pack-index":  "write [--bitmap] | verify | repack | expire",
	"bitmap":            "write | verify",
	"index-pack":        "--stdin",
	"show":              "[revision[:path]]",
}

func help(out io.Writer) {
	fmt.Fprintln(out, "Revfloe", version, "— distributed version control")
	fmt.Fprintln(out, "Usage: revfloe [-C directory] <command> [options]")
	fmt.Fprintln(out, "\nStart       init  clone  remote  config")
	fmt.Fprintln(out, "Work        add  mv  rm  status  diff  commit  check-ignore  check-attr")
	fmt.Fprintln(out, "History     log  rev-list  reflog  show  branch  switch  checkout  merge  tag")
	fmt.Fprintln(out, "Edit        restore  reset  revert  cherry-pick  rebase  recover")
	fmt.Fprintln(out, "Patches     apply  format-patch  am  patch-id  rerere")
	fmt.Fprintln(out, "Sync        ls-remote  fetch  pull  push  credential  serve")
	fmt.Fprintln(out, "Projects    submodule  lfs  sparse-checkout  worktree  promisor")
	fmt.Fprintln(out, "Utilities   stash  clean  blame  bisect  grep  archive  bundle")
	fmt.Fprintln(out, "Services    upload-pack  receive-pack  fsmonitor--daemon  maintenance")
	fmt.Fprintln(out, "Indexes     refs  pack-refs  commit-graph  multi-pack-index  bitmap")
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
		"submodule":       "--recursive --init --remote --no-fetch -b: --branch:",
		"lfs":             "--all --dry-run -n --name-only -l --long",
		"sparse-checkout": "--cone --no-cone --stdin --no-sparse-index --sparse-index",
		"worktree":        "-b: --detach --lock --reason: --porcelain -n --dry-run",
		"stash":           "-u --include-untracked -a --all -k --keep-index --index -m: --message: -p --patch --name-only",
		"clean":           "-f --force -n --dry-run -d -x -X -q --quiet",
		"blame":           "-L: -l -s -e --porcelain -p --line-porcelain --root",
		"bisect":          "--no-checkout",
		"grep":            "-n --line-number -i --ignore-case -v --invert-match -F --fixed-strings -E -l --files-with-matches -c --count -q --quiet -w -I --cached -e: --untracked",
		"archive":         "-o: --output: --format: --prefix:",
		"bundle":          "--all --branches --tags --version: -q --quiet",
		"upload-pack":     "--stateless-rpc --advertise-refs",
		"receive-pack":    "--stateless-rpc --advertise-refs",
		"check-attr":      "--all -a --cached --source: --stdin -z",
		"update-index":    "--index-version: --show-index-version --assume-unchanged --no-assume-unchanged --skip-worktree --no-skip-worktree --chmod:",
		"recover":         "--status --abort --continue",
		"reflog":          "--all --single-worktree --date: --format: --pretty: --oneline -n: --max-count: --no-abbrev --dry-run --verbose --rewrite --updateref --stale-fix --expire: --expire-unreachable:",
		"serve":           "--port: --allow-push --tls-cert: --tls-key: --auth",
		"ls-remote":       "--heads --branches -h --tags -t --refs --symref --exit-code",
		"restore":         "--staged -S --worktree -W --source: -s: --ours --theirs --merge -m --conflict:", "reset": "--soft --mixed --hard",
		"init": "--git --bare -b: --initial-branch: --object-format: --ref-format:", "clone": "--object-format: --ref-format: --git --recursive --recurse-submodules --sparse --filter: --no-checkout -n -b: --branch: --depth: --shallow-since: --shallow-exclude: --single-branch --no-single-branch --no-tags -o: --origin:", "config": "--add --get-all --unset-all",
		"add": "-A --all -f --force --renormalize -N --intent-to-add --sparse", "rm": "-r --cached -f --force", "commit": "-m: --message: --amend --no-edit", "rebase": "-i --interactive --todo: --onto: --root --autosquash --no-autosquash -X: --strategy-option: --continue --abort --skip --quit --edit-todo --show-current-patch",
		"status": "-s --short --porcelain --renames --no-renames --find-renames", "diff": "--cached --staged --name-only --name-status --check --find-renames --no-renames --base --ours --theirs",
		"log": "--oneline -n: --max-count: -g --walk-reflogs", "fsck": "--no-reflogs --full",
		"count-objects":    "-v --verbose -H --human-readable -vH",
		"verify-pack":      "-v --verbose",
		"repack":           "-a -A --all -b --write-bitmap-index -d --delete -ad -da -Ad -dA -n --dry-run --window: --depth: --threads:",
		"prune":            "-n --dry-run -v --verbose --expire:",
		"gc":               "--prune: --no-prune --aggressive --auto --dry-run -n --threads:",
		"pack-objects":     "--stdout --revs --all --delta-base-offset --window: --depth: --threads:",
		"maintenance":      "--auto --task: --schedule: --interval:",
		"pack-refs":        "--all",
		"commit-graph":     "--reachable --stdin-commits --append --no-progress",
		"multi-pack-index": "--no-progress --bitmap --batch-size:",
		"index-pack":       "--stdin", "branch": "--show-current -d -r --remotes -a --all -rd -dr -u: --set-upstream-to: --unset-upstream",
		"switch": "-c --create --detach", "checkout": "-b --detach --ours --theirs --merge -m --conflict:", "merge": "--ff-only --no-ff --no-commit --continue --abort --quit --allow-unrelated-histories -X: --strategy-option: -m: --message:", "merge-base": "--all -a",
		"tag": "-a -m:", "remote": "-v --verbose --push -a --auto -d --delete -n --dry-run -p --prune --add -t: --track:", "push": "-u --set-upstream -d --delete --all --branches --tags --atomic -n --dry-run --force -f --force-with-lease", "pull": "--ff-only --depth: --shallow-since: --shallow-exclude: --deepen: --unshallow --update-shallow -p --prune --no-prune -P --prune-tags --no-prune-tags --tags -t --no-tags -f --force", "fetch": "--filter: --no-filter --refetch --all -n --dry-run --atomic --refmap: --no-write-fetch-head -a --append --depth: --shallow-since: --shallow-exclude: --deepen: --unshallow --update-shallow -p --prune --no-prune -P --prune-tags --no-prune-tags --tags -t --no-tags -f --force",
		"ls-files": "--stage --sparse -s --eol -t -v -z -u --unmerged --resolve-undo", "hash-object": "-w -t: --no-filters --path:", "cat-file": "-t -s -p",
		"ls-tree": "-r", "rev-parse": "--show-object-format --show-ref-format --show-toplevel --git-dir --abbrev-ref --is-shallow-repository --revfloe-type:",
	}
	history := cmd == "log" || cmd == "show" || cmd == "rev-list" || cmd == "format-patch"
	if history {
		flags[cmd] += " --all --branches --tags --remotes --not --no-walk --first-parent --merges --no-merges --reverse --topo-order --date-order --skip: -n: --max-count: --since: --after: --until: --before: --author: --committer: --grep: -i --regexp-ignore-case --invert-grep -S: -G: --follow --parents --left-right --left-only --right-only --cherry-pick --cherry-mark --oneline --format: --pretty: --decorate --no-decorate --graph --abbrev-commit --no-abbrev-commit --no-patch -s"
	}
	if history || cmd == "diff" {
		flags[cmd] += " --stat --shortstat --numstat --name-status --name-only --no-renames --find-copies --find-copies-harder -p --patch --color --no-color --word-diff --color-words --binary --full-index --diff-algorithm: --patience --minimal --histogram -U: --unified: -w -b --ignore-all-space --ignore-space-change --ignore-space-at-eol --ignore-cr-at-eol"
	}
	control := " --continue --skip --abort --quit"
	flags["rev-list"] += " --objects --count --timestamp --use-bitmap-index --test-bitmap"
	flags["format-patch"] += " --stdout -o: --output-directory: --root --subject-prefix: --no-signature"
	flags["diff"] += " --quiet --exit-code"
	flags["add"] += " -p --patch -i --interactive"
	flags["reset"] += " -p --patch"
	flags["restore"] += " -p --patch"
	flags["apply"] = "--check --index --cached --3way -3 --reverse -R -p: --stat --numstat --directory: --unidiff-zero"
	flags["patch-id"] = "--stable --unstable --verbatim"
	flags["am"] = control + " --3way -3 --resolved -r --show-current-patch"
	flags["rerere"] = "--autoupdate --no-autoupdate"
	flags["cherry-pick"] = control + " -m: --mainline: -n --no-commit --allow-empty --no-edit -X: --strategy-option: -x --ff"
	flags["revert"] = control + " -m: --mainline: -n --no-commit --no-edit -X: --strategy-option:"
	flags["merge"] += " --squash -s: --strategy: --rerere-autoupdate --no-rerere-autoupdate"
	flags["rebase"] += " --rebase-merges -r --autostash --no-autostash -x: --exec: --keep-empty --empty: --force-rebase -f"
	flags["pull"] += " --rebase --no-rebase --autostash"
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
		if cmd == "config" && len(argsOut) == 1 && (token == "--no-tags" || token == "--tags") {
			argsOut = append(argsOut, token)
			continue
		}
		if token == "--" {
			if history || cmd == "reset" && (opts.has("-p") || opts.has("--patch")) || cmd == "check-attr" || cmd == "diff" || cmd == "grep" || cmd == "blame" {
				opts["--"] = strconv.Itoa(len(argsOut))
			}
			argsOut = append(argsOut, args[i+1:]...)
			break
		}
		if !strings.HasPrefix(token, "-") || token == "-" {
			argsOut = append(argsOut, token)
			continue
		}
		if history && len(token) > 1 && strings.Trim(token[1:], "0123456789") == "" {
			token = "-n=" + token[1:]
		}
		if len(token) > 2 && token[1] != '-' && token[2] != '=' && allowed[token[:2]] && strings.Contains("nUSGmpx", token[1:2]) {
			token = token[:2] + "=" + token[2:]
		}
		if history && token == "--not" {
			argsOut = append(argsOut, token)
			continue
		}
		if (cmd == "pull" && strings.HasPrefix(token, "--rebase=")) || (cmd == "rebase" && strings.HasPrefix(token, "--rebase-merges=")) {
			k, v, _ := strings.Cut(token, "=")
			opts[k] = v
			continue
		}
		if (cmd == "merge" || cmd == "rebase" || cmd == "revert" || cmd == "cherry-pick") && strings.HasPrefix(token, "-X") && len(token) > 2 && token[2] != '=' {
			token = "-X=" + token[2:]
		}
		if history || cmd == "diff" {
			k, v, has := strings.Cut(token, "=")
			switch k {
			case "--word-diff", "--color", "--decorate", "--find-copies":
				if !has {
					v = map[string]string{"--color": "always", "--decorate": "short", "--word-diff": "plain"}[k]
				}
				if k == "--word-diff" && v == "color" && !opts.has("--color") {
					opts["--color"] = "always"
				}
				opts[k] = v
				continue
			case "--color-words":
				opts["--color"] = "always"
				opts["--word-diff"] = "color"
				continue
			case "--patience", "--histogram", "--minimal":
				opts["--diff-algorithm"] = k[2:]
				continue
			}
			if strings.HasPrefix(token, "-C") {
				opts["--find-copies"] = strings.TrimPrefix(token[2:], "=")
				continue
			}
		}
		if history || cmd == "diff" || cmd == "status" {
			if token == "--renames" {
				token = "--find-renames"
			}
			if strings.HasPrefix(token, "-M") {
				token = "--find-renames=" + strings.TrimPrefix(strings.TrimPrefix(token, "-M"), "=")
			}
			if token == "--find-renames" || strings.HasPrefix(token, "--find-renames=") {
				delete(opts, "--no-renames")
				_, v, _ := strings.Cut(token, "=")
				opts["--find-renames"] = v
				continue
			}
		}
		if (cmd == "clean" || cmd == "grep" || cmd == "stash" || cmd == "repack") && len(token) > 2 && token[1] != '-' {
			for _, c := range token[1:] {
				k := "-" + string(c)
				if value, ok := allowed[k]; !ok || value {
					return nil, nil, fmt.Errorf("invalid flag %s", k)
				}
				opts[k] = ""
			}
			continue
		}
		flag, v, inline := strings.Cut(token, "=")
		if cmd == "push" && flag == "--force-with-lease" {
			if opts.has(flag) {
				return nil, nil, errors.New("specify one lease")
			}
			opts[flag] = v
			continue
		}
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
		if flag == "--task" {
			if unsafeText(v) || v == "" {
				return nil, nil, errors.New("invalid maintenance task")
			}
			if prior := opts[flag]; prior != "" {
				v = prior + "\n" + v
			}
		}
		if flag == "--refmap" {
			if unsafeText(v) {
				return nil, nil, errors.New("invalid refmap")
			}
			if prev := opts[flag]; prev != "" && v != "" {
				v = prev + "\n" + v
			}
		}
		if flag == "--shallow-exclude" {
			if !validExclude(v) {
				return nil, nil, errors.New("invalid shallow exclusion")
			}
			if prev := opts[flag]; prev != "" {
				v = prev + "\n" + v
			}
		}
		if cmd == "remote" && (flag == "-t" || flag == "--track") {
			if unsafeText(v) {
				return nil, nil, errors.New("invalid branch pattern")
			}
			if prev := opts["-t"]; prev != "" {
				v = prev + "\n" + v
			}
			flag = "-t"
		}
		if history && (flag == "--author" || flag == "--committer" || flag == "--grep") && opts.has(flag) {
			v = "(?:" + opts[flag] + ")|(?:" + v + ")"
		}
		if cmd == "rebase" && (flag == "-x" || flag == "--exec") {
			flag = "--exec"
			if opts.has(flag) {
				v = opts[flag] + "\n" + v
			}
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
	if cmd == "bisect" && len(args) > 2 && args[1] == "run" {
		r, err := openRepo(".", true)
		if err != nil {
			return err
		}
		return r.runBisect(args[2:], out)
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
	case "patch-id":
		if len(a) > 0 || len(opt) > 1 {
			return invalid
		}
		return patchIDs(os.Stdin, opt, out)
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
		if len(a) == 0 {
			return lsRemote("origin", opt, out)
		}
		return lsRemote(a[0], opt, out, a[1:]...)
	case "init":
		if len(a) > 1 || opt.has("--bare") && opt.has("--git") {
			return invalid
		}
		r, err := initFormat(arg(0, "."), opt.get("-b", opt.get("--initial-branch", "master")), opt.has("--bare"), opt.has("--git"), opt.get("--object-format", "sha1"), opt.get("--ref-format", "files"))
		if err == nil {
			fmt.Fprintln(out, "Initialized empty repository in", r.dir)
		}
		return err
	case "clone":
		if len(a) < 1 || len(a) > 2 {
			return invalid
		}
		return cloneRepo(a[0], arg(1, ""), opt, out)
	case "bundle":
		if len(a) > 0 && a[0] == "list-heads" {
			return (&repo{}).bundleCommand(a, opt, out)
		}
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
		case "am", "rerere", "apply", "submodule", "sparse-checkout", "stash", "clean", "bisect", "restore", "reset", "revert", "cherry-pick", "rebase", "add", "mv", "rm", "diff", "status", "switch", "checkout", "merge", "pull", "commit", "ls-files", "update-index", "check-ignore":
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
	case "apply":
		mutating = !opt.has("--check") && !opt.has("--stat") && !opt.has("--numstat")
	case "am", "rerere", "stash", "bisect", "clean", "sparse-checkout", "commit", "add", "mv", "rm", "reset", "switch", "restore", "cherry-pick", "rebase", "revert", "merge":
		mutating = true
	case "update-index":
		mutating = !opt.has("--show-index-version")
	case "branch", "tag":
		mutating = len(a) > 0 || opt.has("-u") || opt.has("--set-upstream-to") || opt.has("--unset-upstream")
	case "checkout":
		mutating = len(a) != 2 || opt.has("-b") || conflictChoice(opt)
	case "reflog":
		mutating = isLogMutation(arg(0, ""))
	}
	if opt.has("--rerere-autoupdate") || opt.has("--no-rerere-autoupdate") || cmd == "rerere" && (opt.has("--autoupdate") || opt.has("--no-autoupdate")) {
		if r.settings == nil {
			r.settings = map[string]string{}
		}
		r.settings["rerere\x00autoupdate"] = strconv.FormatBool(opt.has("--rerere-autoupdate") || opt.has("--autoupdate"))
	}
	if mutating || cmd == "pull" {
		if exists(r.file(sequenceFile)) || exists(r.file("CHERRY_PICK_HEAD")) || exists(r.file("REVERT_HEAD")) {
			switch cmd {
			case "rerere", "am", "cherry-pick", "revert", "add", "mv", "rm", "restore", "update-index":
			case "checkout":
				if !conflictChoice(opt) {
					return errors.New("sequence in progress")
				}
			default:
				return errors.New("sequence in progress, use --continue or --abort")
			}
		}
		if exists(r.file("rebase-merge")) || exists(r.file("rebase-apply")) || exists(r.file("sequencer")) {
			return errors.New("another Git history operation is in progress")
		}
		if exists(r.file(replayFile)) {
			switch cmd {
			case "rerere", "rebase", "add", "mv", "rm", "restore", "update-index", "commit":
			case "checkout":
				if !conflictChoice(opt) {
					return errors.New("rebase in progress")
				}
			default:
				return errors.New("rebase in progress. Run rebase --continue or rebase --abort")
			}
		}
	}
	if (cmd == "add" || cmd == "restore" || cmd == "reset") && (opt.has("-p") || opt.has("--patch") || opt.has("-i") || opt.has("--interactive")) {
		return r.mutate(cmd, func() error { return r.interactiveIndex(cmd, a, opt, os.Stdin, out) })
	} else if cmd == "reset" && opt.has("--") {
		return invalid
	}
	if cmd == "rebase" {
		return r.rebaseCommand(a, opt, out)
	}
	if !mutating {
		if e := execute(out); e != nil {
			return e
		}
		if cmd == "fetch" && r.boolean("maintenance", "auto", false) {
			_ = r.runMaintenance(options{"--auto": ""}, io.Discard)
		}
		return nil
	}
	var report strings.Builder
	if err = r.mutate(cmd, func() error { return execute(&report) }); err != nil {
		return err
	}
	for _, dir := range r.emptyDirs {
		if r.checkPath(dir) == nil {
			if st, e := os.Lstat(r.work(dir)); e == nil && st.IsDir() && st.Mode()&os.ModeSymlink == 0 {
				_ = os.Remove(r.work(dir))
			}
		}
	}
	if cmd == "commit" && r.boolean("maintenance", "auto", false) {
		_ = r.runMaintenance(options{"--auto": ""}, io.Discard)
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
	case "submodule":
		return r.moduleCommand(a, opt, out)
	case "lfs":
		return r.lfsCommand(a, opt, out)
	case "promisor":
		return r.promisorCommand(a, out)
	case "sparse-checkout":
		return r.sparseCommand(a, opt, out)
	case "worktree":
		return r.worktreeCommand(a, opt, out)
	case "stash":
		return r.stashCommand(a, opt, out)
	case "clean":
		return r.cleanCommand(a, opt, out)
	case "blame":
		return r.blameCommand(a, opt, out)
	case "bisect":
		return r.bisectCommand(a, opt, out)
	case "grep":
		return r.grepCommand(a, opt, out)
	case "archive":
		return r.archiveCommand(a, opt, out)
	case "bundle":
		return r.bundleCommand(a, opt, out)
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
		if len(a) > 0 && strings.HasPrefix(a[0], "remote.") {
			return r.remoteConfig(a, opt, out, invalid)
		}
		if len(opt) != 0 {
			return invalid
		}
		if len(a) < 1 || len(a) > 2 {
			return invalid
		}
		a[0] = strings.ToLower(a[0])
		switch a[0] {
		case "pack.threads", "checkout.workers", "checkout.thresholdforparallelism", "core.fsmonitor", "core.commitgraph", "core.multipackindex", "maintenance.auto", "maintenance.loose-objects.auto", "maintenance.incremental-repack.auto", "maintenance.commit-graph.auto", "rerere.enabled", "rerere.autoupdate", "rebase.autostash", "merge.directoryrenames", "diff.algorithm", "pull.rebase", "lfs.url", "core.symlinks", "user.name", "user.email", "core.autocrlf", "core.logallrefupdates", "core.eol", "core.safecrlf", "core.ignorecase", "core.filemode", "core.protectntfs", "core.protecthfs", "core.precomposeunicode", "core.attributesfile", "index.version", "index.skiphash", "gc.auto", "gc.autopacklimit", "gc.pruneexpire", "protocol.version", "merge.conflictstyle", "fetch.prune", "fetch.prunetags", "receive.denydeletes", "receive.denynonfastforwards", "rebase.autosquash", "merge.renames", "diff.renames", "status.renames", "diff.renamelimit", "merge.renamelimit":
		default:
			return invalid
		}
		section, key, _ := strings.Cut(a[0], ".")
		if task, ok := strings.CutSuffix(key, ".auto"); section == "maintenance" && ok {
			section = "maintenance \"" + task + "\""
			key = "auto"
		}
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
		if strings.TrimSpace(a[1]) == "" || strings.ContainsAny(a[1], "\"<>#;\\") {
			return invalid
		}
		return r.appendConfig(section, key, a[1])
	case "restore":
		if len(a) == 0 {
			return invalid
		}
		if conflictChoice(opt) {
			return r.restoreStages(a, opt)
		}
		staged := opt.has("--staged") || opt.has("-S")
		return r.restore(a, opt.get("--source", opt["-s"]), staged, !staged || opt.has("--worktree") || opt.has("-W"))
	case "reset":
		if len(a) > 1 || len(opt) > 1 {
			return invalid
		}
		return r.reset(arg(0, "HEAD"), opt.has("--soft"), opt.has("--hard"))
	case "revert", "cherry-pick", "am":
		return r.sequence(cmd, a, opt, out)
	case "rerere":
		return r.rerere(a, opt, out)
	case "apply":
		return r.applyCommand(a, opt, out)
	case "format-patch":
		return r.formatPatches(a, opt, out)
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
	case "mv":
		if len(a) != 2 {
			return invalid
		}
		return r.moveFile(a[0], a[1])
	case "status":
		if len(a) > 0 {
			return invalid
		}
		return r.status(out, opt)
	case "commit":
		if len(a) != 0 {
			return invalid
		}
		message := opt.get("-m", opt["--message"])
		if opt.has("--amend") {
			return r.amend(message, out)
		}
		if opt.has("--no-edit") && !exists(r.file("MERGE_HEAD")) {
			return invalid
		}
		if exists(r.file(replayFile)) {
			s, err := r.resumeState()
			if err != nil {
				return err
			}
			if s.Phase == "conflict" {
				return errors.New("finish the resolution with rebase --continue")
			}
			if err = r.commitIndex(message, out); err != nil {
				return err
			}
			head, err := r.watch("HEAD", false)
			if err != nil {
				return err
			}
			s.Head = strings.TrimSpace(string(head.After.data))
			s.Applied++
			return r.saveRebase(s)
		}
		return r.commitIndex(message, out)
	case "diff":
		return r.diff(out, opt, a)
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
		if opt.has("-u") || opt.has("--set-upstream-to") || opt.has("--unset-upstream") {
			if len(opt) != 1 || len(a) > 1 {
				return invalid
			}
			return r.setTracking(arg(0, active), opt.get("-u", opt["--set-upstream-to"]), opt.has("--unset-upstream"))
		}
		if opt.has("-rd") || opt.has("-dr") || opt.has("-d") && (opt.has("-r") || opt.has("--remotes")) {
			if len(a) == 0 {
				return invalid
			}
			return r.dropTracking(a)
		}
		if opt.has("-r") || opt.has("--remotes") || opt.has("-a") || opt.has("--all") {
			if len(opt) != 1 || len(a) > 0 {
				return invalid
			}
			return r.listTracking(out, opt.has("-a") || opt.has("--all"))
		}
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
		if conflictChoice(opt) {
			return r.restoreStages(a, opt)
		}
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
		if opt.has("--quit") {
			if len(a) != 0 || len(opt) != 1 {
				return invalid
			}
			if !exists(r.file("MERGE_HEAD")) || !exists(r.file("REVFLOE_MERGE")) {
				return errors.New("no Revfloe merge in progress")
			}
			return r.clearMerge()
		}
		if opt.has("--continue") {
			if len(a) != 0 || len(opt) != 1 {
				return invalid
			}
			if !exists(r.file("MERGE_HEAD")) {
				return errors.New("no merge in progress")
			}
			return r.commitIndex("", out)
		}
		if opt.has("--abort") {
			if len(a) > 0 || len(opt) > 1 {
				return invalid
			}
			return r.abortMerge()
		}
		if len(a) < 1 {
			return invalid
		}
		return r.mergeMany(a, opt, out)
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
		left, err = r.peel(left, "commit")
		if err != nil {
			return err
		}
		right, err = r.peel(right, "commit")
		if err != nil {
			return err
		}
		bases, err := r.bestBases([]string{left}, right)
		if err != nil {
			return err
		}
		if len(bases) > 0 {
			for _, id := range bases {
				fmt.Fprintln(out, id)
				if len(opt) == 0 {
					break
				}
			}
			return nil
		}
		return errors.New("no common ancestor")
	case "remote":
		return r.remoteCommand(a, opt, out, invalid)
	case "fetch", "pull", "push":
		if opt.has("--all") && cmd == "fetch" {
			if len(a) > 0 {
				return invalid
			}
			return r.fetchMany(nil, opt, out)
		}
		name := arg(0, r.config(branchSection(active), "remote"))
		if name == "" {
			name = "origin"
		}
		if !validRemoteName(name) {
			return invalid
		}
		var specs []string
		if len(a) > 1 {
			specs = a[1:]
		}
		if len(specs) == 2 && specs[0] == "tag" {
			tag := tagsPrefix + specs[1]
			if !pushDestination(tag) {
				return invalid
			}
			if opt.has("--delete") || opt.has("-d") {
				specs = []string{tag}
			} else {
				specs = []string{tag + ":" + tag}
			}
		}
		if cmd == "push" {
			return r.push(name, active, specs, opt, out)
		}
		if cmd == "pull" {
			if opt.has("--rebase") && opt.has("--no-rebase") || opt.has("--ff-only") && opt.has("--rebase") {
				return invalid
			}
			if len(specs) > 1 || ref == "HEAD" {
				return invalid
			}
			if len(specs) == 0 {
				branch := r.config(branchSection(active), "merge")
				if branch == "" {
					branch = headsPrefix + active
				}
				specs = []string{branch}
			}
			if strings.ContainsAny(specs[0], "*^") {
				return invalid
			}
		}
		if _, err := r.fetch(name, specs, opt, out); err != nil {
			return err
		}
		if cmd == "pull" {
			id, err := r.commitID("FETCH_HEAD")
			if err != nil {
				return err
			}
			kind := opt.get("--rebase", r.setting("pull", "rebase"))
			if !opt.has("--no-rebase") && kind != "false" && (opt.has("--rebase") || gitTrue(kind) || kind == "merges") {
				opts := options{}
				if opt.has("--autostash") {
					opts["--autostash"] = ""
				}
				switch kind {
				case "merges":
					opts["-r"] = ""
				case "", "true":
				default:
					return invalid
				}
				if opt.has("--ff-only") {
					return invalid
				}
				return r.rebaseCommand([]string{id}, opts, out)
			}
			label := name + "/" + strings.TrimPrefix(specs[0], headsPrefix)
			return r.mutate("pull", func() error { return r.merge(id, label, opt, out) })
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
		if opt.has("--show-object-format") {
			fmt.Fprintln(out, r.hashName())
			return nil
		}
		if opt.has("--show-ref-format") {
			fmt.Fprintln(out, r.refFormat())
			return nil
		}
		if opt.has("--is-shallow-repository") {
			if len(a) != 0 || len(opt) != 1 {
				return invalid
			}
			fmt.Fprintln(out, len(r.shallow) > 0)
			return nil
		}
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
	case "cat-file", "ls-tree", "rev-list", "log", "show":
		if cmd == "log" && (opt.has("-g") || opt.has("--walk-reflogs")) {
			delete(opt, "-g")
			delete(opt, "--walk-reflogs")
			return r.reflog(opt, append([]string{"show"}, a...), out)
		}
		if cmd == "log" || cmd == "rev-list" {
			return r.historyCommand(cmd, a, opt, out)
		}
		if cmd == "show" && opt.has("--") && opt["--"] == "0" {
			opt["--"] = "1"
			a = append([]string{"HEAD"}, a...)
		}
		if cmd == "show" && (len(a) == 0 || !strings.Contains(a[0], ":")) {
			if _, e := r.commitID(arg(0, "HEAD")); e == nil {
				opt["--no-walk"] = ""
				return r.historyCommand(cmd, a, opt, out)
			}
		}
		if len(a) > 1 && cmd != "cat-file" || cmd == "cat-file" && (len(a) < 1 || len(a) > 2) {
			return invalid
		}
		return r.inspect(cmd, a, opt, out)
	case "maintenance", monitorName:
		return r.serviceCommand(cmd, a, opt, out, invalid)
	case "pack-refs":
		if len(a) != 0 {
			return invalid
		}
		return r.packRefs()
	case "refs":
		if len(a) != 1 {
			return invalid
		}
		if a[0] == "optimize" {
			return r.packRefs()
		}
		if a[0] != "verify" {
			return invalid
		}
		refs, e := r.refs()
		if e != nil {
			return e
		}
		for _, id := range refs {
			if _, e = r.readLocal(id); e != nil {
				return e
			}
		}
		return nil
	case "commit-graph", "multi-pack-index", "bitmap":
		if len(a) != 1 || opt.has("--stdin-commits") && opt.has("--reachable") {
			return invalid
		}
		return r.storageIndex(cmd, a[0], opt, out)
	case "gc", "repack", "prune", "count-objects", "verify-pack", "pack-objects", "index-pack":
		return r.storageCommand(cmd, opt, a, os.Stdin, out, invalid)
	case "fsck":
		if len(a) != 0 {
			return invalid
		}
		if err := r.checkBoundary(r.shallow); err != nil {
			return err
		}
		ids, err := r.roots(!opt.has("--no-reflogs"), false)
		if err != nil {
			return err
		}
		if opt.has("--full") {
			if err = r.verifyBitmaps(false); err != nil {
				return err
			}
			if exists(r.file(graphPath)) {
				if err = r.verifyGraph(); err != nil {
					return err
				}
			}
			if exists(r.file(midxPath)) {
				if err = r.verifyMulti(); err != nil {
					return err
				}
			}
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
	if err = r.prefetchFiles(files, nil); err != nil {
		return err
	}
	source := r.attributesFor(files, fromTree)
	for _, name := range keys(files) {
		e := files[name]
		if e.mode == 0160000 {
			if err = mkdirDurable(filepath.Join(root, filepath.FromSlash(name))); err != nil {
				return err
			}
			continue
		}
		if !blobMode(e.mode) {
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
		if e.mode == 0120000 {
			if r.symlinks() {
				err = os.Symlink(string(o.data), p)
			} else {
				err = os.WriteFile(p, o.data, 0644)
			}
			if err != nil {
				return err
			}
			continue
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
	if name == "" && hasFile {
		name = ":" + filename
		hasFile = false
	}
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
			tree, err = r.decodeTree(obj.data)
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
