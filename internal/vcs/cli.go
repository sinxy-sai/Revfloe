package vcs

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

const version = "0.13.0-dev"

var usage = map[string]string{
	"difftool":          "[-y] [-t name | -x command] [--cached] [revisions] [-- paths...]",
	"mergetool":         "[-y] [-t name] [-- paths...]",
	"describe":          "[--tags | --all] [--long | --exact-match] [--always] [--dirty] [revision...]",
	"shortlog":          "[-sne] [--all] [revision...]",
	"notes":             "[--ref name] [list | show | add | append | edit | remove | copy | prune | get-ref] [options] [object...]",
	"range-diff":        "[--no-patch] <old-range> <new-range> | <base> <old> <new>",
	"show-branch":       "[--list | --merge-base] [--all] [revision...]",
	"submodule":         "[add [-b branch] repository [path] | init | sync | status | update [--init] [--remote] [--recursive]] [path...]",
	"lfs":               "track | untrack | ls-files | status | fsck | fetch | pull | checkout | push | lock | locks | unlock | migrate",
	"promisor":          "list | fetch",
	"sparse-checkout":   "init | set | add | list | reapply | disable [--cone | --no-cone] [--sparse-index | --no-sparse-index] [directory...]",
	"worktree":          "list [--porcelain] | add [-b branch | --detach] path [revision] | remove | lock | unlock | prune",
	"stash":             "[push [-u] [-k] [-p] [-m message] [-- paths...] | list | show [-p] | apply | pop | drop | clear] [stash]",
	"clean":             "-n | -f [-d] [-x | -X] [-- paths...]",
	"blame":             "[-L start,end] [--porcelain | --line-porcelain] [revision] -- file",
	"bisect":            "start [bad [good...]] | good | bad | skip | reset | log | visualize | run <command> [args...]",
	"grep":              "[-invlFc] [--cached] pattern [revision] [-- paths...]",
	"archive":           "[--format tar|tar.gz|zip] [-o output] [--prefix prefix] revision [paths...]",
	"bundle":            "create file (--all | revision...) | verify file | list-heads file | unbundle file",
	"lfs-transfer":      "<bare-repository> <upload | download>",
	"upload-pack":       "[--stateless-rpc] [--advertise-refs] <bare-repository>",
	"receive-pack":      "[--stateless-rpc] [--advertise-refs] <bare-repository>",
	"check-attr":        "[--cached | --source revision] [-z] (-a | attr...) [--stdin | -- path...]",
	"update-index":      "[--split-index | --no-split-index | --index-version 2|3|4 | --show-index-version | --[no-]skip-worktree | --[no-]assume-unchanged | --chmod=+x|-x] [path...]",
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
	"config":            "[--system | --global | --local | --worktree | --file path] [--list | --get | --get-all | --add | --unset] [key [value]]",
	"init":              "[--git | --bare] [--object-format sha1|sha256] [--ref-format files|reftable] [-b branch] [directory]",
	"clone":             "[--git | --bare | --mirror] [--bundle-uri uri] [--recurse-submodules] [--sparse] [--filter spec] [-n] [-b branch] [-o origin] [--depth n | --shallow-since date | --shallow-exclude ref] [--single-branch | --no-single-branch] [--no-tags] <repository> [directory]",
	"add":               "[-A | -N | -p | -i | --renormalize] [-f] [--sparse] [path...]",
	"rm":                "[-r] [--cached] [-f] <path...>",
	"commit":            "[-a] [--fixup commit] [-m message | -F path] [-S[key]] [--no-verify] [--amend [--no-edit]]",
	"mv":                "<source> <destination>",
	"status":            "[-s | --short | --porcelain[=v1|v2]] [-z] [--branch] [-u[no|normal|all]] [--find-renames[=n%] | --no-renames]",
	"diff":              "[--cached] [--name-only | --name-status | --check | --stat | --numstat] [-U n] [--word-diff] [--color] [--diff-algorithm name] [-C | -M[n%] | --no-renames] [--base | --ours | --theirs] [revision [revision]] [-- paths...]",
	"log":               "[-g] [--oneline] [--graph] [--decorate] [--all] [-n count] [--format text] [--author pattern] [--grep pattern] [--since date] [--follow] [-p] [revision...] [-- paths...]",
	"branch":            "[--show-current | -r | -a | -d/-D name... | -m/-M [old] new | -rd remote/branch | -u remote/branch [name] | --unset-upstream [name] | name [start]]",
	"switch":            "[-c name [start] | --detach revision | branch]",
	"checkout":          "[-b name [start] | branch | revision directory | --ours | --theirs | -m] [-- paths...]",
	"merge":             "[--ff-only | --no-ff | --squash] [--no-commit] [-s strategy] [-X option] [-m message] <revision...> | --continue | --abort | --quit",
	"tag":               "[-a | -s] [-f] [-m message] [name [revision]] | -d name...",
	"remote":            "[-v | add [-t branch] name url | rename old new | remove name | set-url | get-url | show | update | prune [-n] | set-head | set-branches]",
	"fetch":             "[--filter spec] [--refetch] [--all | remote [refspec...]] [--refmap=spec] [--prune] [--prune-tags] [--dry-run] [--tags | --no-tags] [--depth n | --deepen n | --unshallow]",
	"push":              "[-u] [--mirror] [--signed] [-o option] [--atomic] [--dry-run] [--force-with-lease[=ref:expected]] [--delete | --all | --tags] [remote [refspec...]]",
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
	"refs":              "verify | optimize | migrate --ref-format=(files|reftable) [--dry-run]",
	"verify-commit":     "[--raw] [-v] <commit>...",
	"verify-tag":        "[--raw] [-v] <tag>...",
	"hook":              "run <hook-name> [-- args...]",
	"commit-graph":      "write [--reachable | --stdin-commits] [--append] [--split[=replace]] [--changed-paths] | verify",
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
	fmt.Fprintln(out, "Review      describe  shortlog  notes  range-diff  show-branch  difftool  mergetool")
	fmt.Fprintln(out, "Edit        restore  reset  revert  cherry-pick  rebase  recover")
	fmt.Fprintln(out, "Patches     apply  format-patch  am  patch-id  rerere")
	fmt.Fprintln(out, "Sync        ls-remote  fetch  pull  push  credential  serve")
	fmt.Fprintln(out, "Projects    submodule  lfs  sparse-checkout  worktree  promisor")
	fmt.Fprintln(out, "Utilities   stash  clean  blame  bisect  grep  archive  bundle")
	fmt.Fprintln(out, "Services    upload-pack  receive-pack  lfs-transfer  fsmonitor--daemon  maintenance")
	fmt.Fprintln(out, "Indexes     refs  pack-refs  commit-graph  multi-pack-index  bitmap")
	fmt.Fprintln(out, "Storage     count-objects  repack  gc  prune  verify-pack  pack-objects  index-pack")
	fmt.Fprintln(out, "Inspect     ls-files  update-index  ls-tree  cat-file  hash-object  rev-parse  show-ref  merge-base  fsck")
	fmt.Fprintln(out, "Trust       verify-commit  verify-tag")
	fmt.Fprintln(out, "References  for-each-ref  symbolic-ref  update-ref  check-ref-format  replace  name-rev")
	fmt.Fprintln(out, "Objects     read-tree  write-tree  commit-tree  mktree  mktag  unpack-objects  prune-packed")
	fmt.Fprintln(out, "Compare     diff-index  diff-tree  diff-files  merge-tree  merge-file  cherry")
	fmt.Fprintln(out, "Exchange    fast-import  fast-export  send-email")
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
		"lfs":             "--all --dry-run -n --name-only -l --long -f --force --json --verify --id: --path: --remote: --include: --everything --yes --include-ref:",
		"sparse-checkout": "--cone --no-cone --stdin --no-sparse-index --sparse-index",
		"worktree":        "-b: --detach --lock --reason: --porcelain -n --dry-run",
		"stash":           "--no-keep-index -u --include-untracked -a --all -k --keep-index --index -m: --message: -p --patch --name-only",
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
		"init": "--git --bare -b: --initial-branch: --object-format: --ref-format:", "clone": "--object-format: --ref-format: --git --recursive --recurse-submodules --sparse --filter: --no-checkout -n -b: --branch: --depth: --shallow-since: --shallow-exclude: --single-branch --no-single-branch --no-tags -o: --origin:", "config": "--add --get-all --unset-all --get --get-regexp --unset --replace-all --global --local --system --worktree --file: -f: --includes --no-includes --list -l -z --null --show-origin --show-scope --name-only --bool --int --path --type: --all",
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
		"commit-graph":     "--reachable --stdin-commits --append --no-progress --split --changed-paths --no-changed-paths",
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
	flags["config"] += " --default:"
	flags["merge-base"] += " --is-ancestor"
	flags["ls-files"] += " --cached -c --others -o --exclude-standard --full-name --error-unmatch --modified -m --deleted -d"
	flags["branch"] += " -m -M --move -D --delete -f --force"
	flags["tag"] += " -d --delete -f --force"
	flags["refs"] += " --ref-format: --dry-run"
	flags["init"] += " --quiet -q --template:"
	flags["checkout"] += " --quiet -q"
	flags["switch"] += " --quiet -q"
	flags["update-index"] += " -q --quiet --add --remove --replace --force-remove --cacheinfo: --index-info --stdin --refresh -z --split-index --no-split-index"
	flags["mergetool"] = "-y --no-prompt -t: --tool:"
	flags["difftool"] = flags["mergetool"] + " --cached --staged -x: --extcmd: --trust-exit-code"
	flags["describe"] = "--all --tags --long --always --exact-match --abbrev: --match: --exclude: --first-parent --dirty"
	flags["shortlog"] = "-s --summary -e --email -n --numbered --all --branches --tags --no-merges --merges --committer -c --group: --since: --until:"
	flags["show-branch"] = "-a --all -r --remotes --list --merge-base --independent --sha1-name"
	flags["range-diff"] = "--no-patch -s --no-color"
	flags["notes"] = "--ref: -m: --message: -F: --file: -f --force -C: --reuse-message: --ignore-missing -n --dry-run -v --verbose"
	flags["commit"] += " -a --all --fixup: --allow-empty-message -S --gpg-sign --no-gpg-sign --no-verify -n --allow-empty -F: --file: -q --quiet"
	flags["tag"] += " -s --sign -u: --gpg-sign --no-gpg-sign -v --verify"
	flags["cat-file"] += " -e --batch --batch-check --batch-command --buffer -z -Z"
	flags["ls-tree"] += " -t -d --name-only --name-status --full-tree -z -l --long"
	flags["hash-object"] += " --stdin"
	flags["log"] += " -z --no-show-signature"
	flags["status"] += " -z -b --branch --show-stash --ignored -u --untracked-files --no-ahead-behind --ahead-behind"
	flags["diff"] += " --raw -z --no-ext-diff --no-textconv"
	flags["show-ref"] = "--exists --exclude-existing --verify --quiet -q --head -s --hash --heads --branches --tags -d --dereference"
	flags["remote"] += " --all"
	flags["clone"] += " --mirror --bare --bundle-uri:"
	flags["push"] += " --no-verify --mirror -o: --push-option: --signed --no-signed"
	flags["merge"] += " -S --gpg-sign --no-gpg-sign --no-verify"
	flags["verify-commit"] = "-v --verbose --raw"
	flags["verify-tag"] = flags["verify-commit"]
	flags["log"] += " --show-signature"
	flags["show"] += " --show-signature"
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
	flags[cmd] += " " + plumbFlags[cmd]
	allowed := map[string]bool{}
	for _, name := range strings.Fields(flags[cmd]) {
		allowed[strings.TrimSuffix(name, ":")] = strings.HasSuffix(name, ":")
	}
	argsOut := []string{}
	opts := options{}
	for i := 0; i < len(args); i++ {
		token := args[i]
		if cmd == "commit" && (token == "-am") {
			opts["-a"] = ""
			token = "-m"
		}
		if cmd == "status" {
			if strings.HasPrefix(token, "-u") && len(token) > 2 {
				token = "--untracked-files=" + token[2:]
			}
			k, v, has := strings.Cut(token, "=")
			if k == "--untracked-files" || k == "-u" {
				if !has {
					v = "all"
				}
				if v != "no" && v != "all" && v != "normal" {
					return nil, nil, errors.New("invalid untracked mode")
				}
				opts["--untracked-files"] = v
				continue
			}
			if k == "--porcelain" {
				if has && v != "v1" && v != "v2" && v != "1" && v != "2" {
					return nil, nil, errors.New("invalid porcelain version")
				}
				opts[k] = v
				continue
			}
		}
		if cmd == "commit-graph" && (token == "--split=replace" || token == "--split=no-merge") {
			opts["--split"] = strings.TrimPrefix(token, "--split=")
			continue
		}
		if cmd == "describe" && strings.HasPrefix(token, "--dirty=") {
			opts["--dirty"] = strings.TrimPrefix(token, "--dirty=")
			continue
		}
		if cmd == "cat-file" {
			if k, v, ok := strings.Cut(token, "="); ok && (k == "--batch" || k == "--batch-check" || k == "--batch-command") {
				opts[k] = v
				continue
			}
		}
		if (cmd == "commit" || cmd == "merge") && (strings.HasPrefix(token, "-S") && len(token) > 2 || strings.HasPrefix(token, "--gpg-sign=")) {
			key := strings.TrimPrefix(strings.TrimPrefix(token, "-S"), "--gpg-sign=")
			opts["--sign-key"] = key
			opts["-S"] = ""
			continue
		}
		if cmd == "config" && len(argsOut) == 1 && (token == "--no-tags" || token == "--tags") {
			argsOut = append(argsOut, token)
			continue
		}
		if token == "--" {
			if history || cmd == "reset" && (opts.has("-p") || opts.has("--patch")) || cmd == "stash" || cmd == "check-attr" || strings.HasPrefix(cmd, "diff") || cmd == "grep" || cmd == "blame" {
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
		if len(token) > 2 && token[1] != '-' && token[2] != '=' && allowed[token[:2]] && strings.Contains("nUSGmpxo", token[1:2]) {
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
		if history || strings.HasPrefix(cmd, "diff") || cmd == "status" {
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
		if (cmd == "status" || cmd == "ls-files" || cmd == "ls-tree" || cmd == "clean" || cmd == "grep" || cmd == "stash" || cmd == "shortlog" || cmd == "repack") && len(token) > 2 && token[1] != '-' {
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
		if cmd == "push" && flag == "--signed" {
			if inline && v != "if-asked" && v != "true" && v != "false" {
				return nil, nil, errors.New("invalid signing mode")
			}
			opts[flag] = v
			continue
		}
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
		if cmd == "commit-tree" && (flag == "-m" || flag == "-p") || cmd == "merge-file" && flag == "-L" || cmd == "send-email" && (flag == "--to" || flag == "--cc") {
			if opts.has(flag) {
				v = opts[flag] + "\x00" + v
			}
		}
		if cmd == "push" && (flag == "-o" || flag == "--push-option") {
			if unsafeText(v) || v == "" || len(v) > maxPacket-5 {
				return nil, nil, errors.New("invalid push option")
			}
			flag = "--push-option"
			if opts.has(flag) {
				v = opts[flag] + "\n" + v
			}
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

func runCommand(args []string, out io.Writer, depth int) error {
	if depth > 16 {
		return errors.New("recursive alias")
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
		return runAlias(cmd, args[1:], out, depth)
	}
	if cmd == "config" && (len(args) < 2 || args[1] != "--help") {
		r, e := openRepo(".", true)
		if e != nil && os.Getenv("GIT_DIR") == "" && exists("HEAD") && isDir("objects") {
			if inside, err := openRepo(".", false); err == nil {
				r, e = inside, nil
			}
		}
		if errors.Is(e, errNoRepo) {
			r = &repo{}
		} else if e != nil {
			return e
		}
		return r.configCommand(args[1:], out)
	}
	invalid := fmt.Errorf("usage: revfloe %s %s", cmd, syntax)
	if len(args) > 1 && (args[1] == "-h" && cmd != "ls-remote" || args[1] == "--help") {
		fmt.Fprintln(out, invalid)
		return nil
	}
	if cmd == "lfs-transfer" {
		if len(args) != 3 || (args[2] != "upload" && args[2] != "download") {
			return invalid
		}
		r, e := openRepo(args[1], false)
		if e != nil {
			return e
		}
		if !r.bare {
			return errors.New("expected bare LFS repository")
		}
		return r.serveLFSSSH(&lfsWire{in: os.Stdin, out: out}, args[2] == "upload")
	}
	if cmd == "rev-parse" {
		return revParseCommand(args[1:], out)
	}
	if _, ok := plumbFlags[cmd]; ok {
		return plumbing(cmd, args[1:], out, invalid)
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
		if !opt.has("--bare") && os.Getenv("REVFLOE_GIT_LAYOUT") == "1" {
			opt["--git"] = ""
		}
		if len(a) > 1 || opt.has("--bare") && opt.has("--git") {
			return invalid
		}
		if opt["--template"] != "" {
			return errors.New("custom init templates are not supported")
		}
		branch := os.Getenv("GIT_TEST_DEFAULT_INITIAL_BRANCH_NAME")
		if branch == "" {
			branch = (&repo{}).setting("init", "defaultbranch")
		}
		if branch == "" {
			branch = "master"
		}
		algo := os.Getenv("GIT_DEFAULT_HASH")
		if algo == "" {
			algo = "sha1"
		}
		r, err := initFormat(arg(0, "."), opt.get("-b", opt.get("--initial-branch", branch)), opt.has("--bare"), opt.has("--git"), opt.get("--object-format", algo), opt.get("--ref-format", "files"))
		if err == nil && !opt.has("-q") && !opt.has("--quiet") {
			fmt.Fprintln(out, "Initialized empty repository in", r.dir)
		}
		return err
	case "clone":
		if !opt.has("--bare") && !opt.has("--mirror") && os.Getenv("REVFLOE_GIT_LAYOUT") == "1" {
			opt["--git"] = ""
		}
		if len(a) < 1 || len(a) > 2 {
			return invalid
		}
		return cloneRepo(a[0], arg(1, ""), opt, out)
	case "bundle":
		if len(a) > 0 && a[0] == "list-heads" {
			return (&repo{}).bundleCommand(a, opt, out)
		}
	case "hash-object":
		if opt.has("--stdin") {
			if len(a) != 0 {
				return invalid
			}
			return hashObject("", opt, out)
		}
		if len(a) != 1 {
			return invalid
		}
		return hashObject(a[0], opt, out)
	}
	r, err := discover(".", true, cmd == "recover")
	if err != nil {
		return err
	}
	if cmd == "tag" && opt.has("-u") {
		opt["--sign-key"] = opt["-u"]
	}
	r.runOpts = opt
	switch cmd {
	case "show", "log", "rev-list", "cat-file", "diff", "ls-tree", "blame", "grep", "rev-parse":
		if err = r.loadReplacements(); err != nil {
			return err
		}
	}
	if cmd == "tag" && (opt.has("-v") || opt.has("--verify")) {
		cmd = "verify-tag"
	}
	if r.bare {
		switch cmd {
		case "mergetool", "difftool", "am", "rerere", "apply", "submodule", "sparse-checkout", "stash", "clean", "bisect", "restore", "reset", "revert", "cherry-pick", "rebase", "add", "mv", "rm", "diff", "status", "switch", "checkout", "merge", "pull", "commit", "ls-files", "update-index", "check-ignore":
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
	if cmd == "pull" {
		_, before, _ := r.head()
		if e := execute(out); e != nil {
			return e
		}
		if _, after, e := r.head(); e == nil && before != after && !opt.has("--rebase") {
			r.postHook("post-merge", nil, nil, "0")
		}
		return nil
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
	var oldTip string
	if cmd == "switch" || cmd == "checkout" || cmd == "merge" || cmd == "pull" {
		_, oldTip, _ = r.head()
	}
	if cmd == "commit" && !opt.has("--no-verify") && !opt.has("-n") && !opt.has("-a") && !opt.has("--all") {
		if err = r.hook("pre-commit", nil, nil); err != nil {
			return err
		}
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
	switch cmd {
	case "commit":
		r.postHook("post-commit", nil, nil)
	case "checkout", "switch":
		_, now, _ := r.head()
		r.postHook("post-checkout", nil, nil, r.logOID(oldTip), r.logOID(now), "1")
	case "merge":
		_, now, _ := r.head()
		if oldTip != now || opt.has("--squash") {
			flag := "0"
			if opt.has("--squash") {
				flag = "1"
			}
			r.postHook("post-merge", nil, nil, flag)
		}
	}
	if cmd == "commit" && r.boolean("maintenance", "auto", false) {
		_ = r.runMaintenance(options{"--auto": ""}, io.Discard)
	}
	_, err = io.WriteString(out, func() string {
		if cmd == "commit" && (opt.has("-q") || opt.has("--quiet")) {
			return ""
		}
		return report.String()
	}())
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
	case "mergetool":
		return r.mutate(cmd, func() error { return r.mergeTool(a, opt, out) })
	case "difftool":
		opt["difftool"] = ""
		return r.diff(out, opt, a)
	case "describe":
		return r.describe(a, opt, out)
	case "shortlog":
		return r.shortlog(a, opt, out)
	case "notes":
		return r.notes(a, opt, out)
	case "range-diff":
		return r.rangeDiff(a, opt, out)
	case "show-branch":
		return r.showBranch(a, opt, out)
	case "verify-commit", "verify-tag":
		if len(a) == 0 {
			return invalid
		}
		for _, rev := range a {
			id, e := r.resolve(rev)
			if e != nil {
				return e
			}
			if e = r.verifyObject(strings.TrimPrefix(cmd, "verify-"), id, opt, out); e != nil {
				return e
			}
		}
		return nil
	case "hook":
		if len(a) < 2 || a[0] != "run" || r.hookPath(a[1]) == "" {
			return invalid
		}
		return r.hook(a[1], os.Stdin, nil, a[2:]...)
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
			var paths []string
			for _, v := range a {
				p, e := r.relative(v)
				if e != nil {
					return e
				}
				paths = append(paths, r.pathKey(p))
			}
			opt["paths"] = strings.Join(paths, "\x00")
		}
		return r.status(out, opt)
	case "commit":
		if len(a) != 0 {
			return invalid
		}
		message := opt.get("-m", opt["--message"])
		if p := opt.get("-F", opt["--file"]); p != "" {
			var b []byte
			if p == "-" {
				b, err = io.ReadAll(os.Stdin)
			} else {
				b, err = os.ReadFile(p)
			}
			if err != nil {
				return err
			}
			message = string(b)
		}
		if opt.has("--fixup") {
			if opt.has("--amend") || opt.has("-F") || opt.has("--file") {
				return invalid
			}
			id, e := r.commitID(opt["--fixup"])
			if e != nil {
				return e
			}
			c, e := r.getCommit(id)
			if e != nil {
				return e
			}
			head := "fixup! " + strings.Split(c.message, "\n")[0]
			if message != "" {
				head += "\n\n" + message
			}
			message = head
		}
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
		remote := opt.has("-r") || opt.has("--remotes") || opt.has("-rd") || opt.has("-dr")
		move := opt.has("-m") || opt.has("-M") || opt.has("--move")
		del := opt.has("-D") || opt.has("--delete") || opt.has("-d") || opt.has("-rd") || opt.has("-dr")
		force := opt.has("-f") || opt.has("--force")
		if move || del || force {
			if len(a) == 0 || move && del || remote && !del || opt.has("--show-current") || opt.has("-a") || opt.has("--all") || opt.has("-u") || opt.has("--set-upstream-to") || opt.has("--unset-upstream") {
				return invalid
			}
			if remote {
				return r.dropTracking(a)
			}
			if del {
				return r.removeNamed(a, headsPrefix, force || opt.has("-D"), out)
			}
			if len(a) > 2 {
				return invalid
			}
			if move {
				old := active
				if len(a) == 2 {
					old = a[0]
				}
				return r.renameBranch(old, a[len(a)-1], force || opt.has("-M"))
			}
			return r.resetBranch(a[0], arg(1, "HEAD"))
		}
		if opt.has("-u") || opt.has("--set-upstream-to") || opt.has("--unset-upstream") {
			if len(opt) != 1 || len(a) > 1 {
				return invalid
			}
			return r.setTracking(arg(0, active), opt.get("-u", opt["--set-upstream-to"]), opt.has("--unset-upstream"))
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
		return r.branch(a[0], arg(1, ""))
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
		detach := opt.has("--detach")
		if cmd == "checkout" && !create && !detach && a[0] != "-" && !strings.HasPrefix(a[0], "@{-") {
			if id, e := r.ref(headsPrefix + a[0]); e == nil && id == "" {
				if _, e = r.commitID(a[0]); e == nil {
					detach = true
				}
			}
		}
		return r.switchBranch(a[0], arg(1, ""), create, detach)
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
		if opt.has("--is-ancestor") {
			ok, e := r.fastForward(left, right)
			if e != nil {
				return e
			}
			if !ok {
				return ErrNoMatch
			}
			return nil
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
		if len(opt)+len(a) > 0 {
			return r.listRefs(cmd, a, opt, out)
		}
		return printRefs(r, out, "")
	case "tag":
		if opt.has("-d") || opt.has("--delete") {
			if len(a) == 0 || len(opt) != 1 {
				return invalid
			}
			return r.removeNamed(a, "refs/tags/", true, out)
		}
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
		if opt.has("-a") || opt.has("-m") || r.wantSign("tag") {
			obj, err := r.read(id)
			if err != nil {
				return err
			}
			who, err := r.signature("COMMITTER")
			if err != nil {
				return err
			}
			raw := fmt.Sprintf("object %s\ntype %s\ntag %s\ntagger %s\n\n%s\n", id, obj.kind, a[0], who, opt.get("-m", a[0]))
			id, err = r.storeTag([]byte(raw))
			if err != nil {
				return err
			}
		}
		old := ""
		if opt.has("-f") || opt.has("--force") {
			old, err = r.ref(name)
			if err != nil {
				return err
			}
		}
		return r.update(name, old, id, "tag: "+a[0])
	case "cat-file", "ls-tree", "rev-list", "log", "show":
		if cmd == "cat-file" && (opt.has("--batch") || opt.has("--batch-check") || opt.has("--batch-command")) {
			if len(a) > 0 {
				return invalid
			}
			return r.batchObjects(opt, out)
		}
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
		if cmd == "ls-tree" && len(a) > 1 {
			opt["paths"] = strings.Join(a[1:], "\x00")
			a = a[:1]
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
		if a[0] == "migrate" {
			return r.migrateRefs(opt, out)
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
			if exists(r.file(graphPath)) || exists(r.file(graphChain)) {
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
	id, err := r.objectExpr(name)
	if err != nil {
		return err
	}
	if opt.has("-e") {
		_, err = r.read(id)
		return err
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
	if cmd == "cat-file" && opt.has("-t") {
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
			tree, err = r.flattenTree(id, opt.has("-t") || opt.has("-d"))
		} else {
			tree, err = r.decodeTree(obj.data)
		}
		if err != nil {
			return err
		}
		for _, p := range treeOrder(tree) {
			if !matchListedPath(p, opt) {
				continue
			}
			e := tree[p]
			if cmd == "ls-tree" && opt.has("-d") && e.mode != 040000 {
				continue
			}
			kind := "blob"
			if e.mode == 040000 {
				kind = "tree"
			} else if e.mode == 0160000 {
				kind = "commit"
			}
			if !opt.has("--name-only") && !opt.has("--name-status") {
				fmt.Fprintf(out, "%06o %s %s", e.mode, kind, e.id)
				if opt.has("-l") || opt.has("--long") {
					size := "-"
					if kind == "blob" {
						b, e := r.read(e.id)
						if e != nil {
							return e
						}
						size = strconv.Itoa(len(b.data))
					}
					fmt.Fprintf(out, " %7s", size)
				}
				fmt.Fprint(out, "\t")
			}
			sep := "\n"
			if opt.has("-z") {
				sep = "\x00"
			}
			fmt.Fprint(out, r.machinePath(p, opt.has("-z")), sep)
		}
		return nil
	}
	_, err = out.Write(obj.data)
	return err
}
