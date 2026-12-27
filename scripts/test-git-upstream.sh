#!/bin/sh
# Run in a disposable, offline Linux environment with a built Git source
# tree. The caller supplies its own writable scratch folder. No fallback to
# an installed Git binary for unimplemented Revfloe subcommands.
set -eu
if test "$#" -lt 3; then
 echo "usage: sh scripts/test-git-upstream.sh /path/to/git-src /path/to/revfloe /path/to/scratch [tNNNN-*.sh ...]" >&2
 exit 2
fi
source_dir=$(cd "$1" && pwd -P)
binary=$2
case "$binary" in /*) ;; *) binary=$PWD/$binary ;; esac
mkdir -p "$3"
report=$(cd "$3" && pwd -P)
shift 3
test -x "$source_dir/t/helper/test-tool"
test -x "$binary"
case "$report" in *" "*) echo "use a scratch directory without spaces" >&2; exit 2;; esac
cd "$source_dir/t"
test -f ./test-lib.sh
if test "$#" -eq 0; then set -- t[0-9][0-9][0-9][0-9]-*.sh; fi
for script in "$@"; do
 case "$script" in */*|*[!a-zA-Z0-9._-]*) echo "invalid script name" >&2; exit 2;; esac
 test -f "$script"
done
run=$(mktemp -d "$report/run.XXXXXXXX")
mkdir "$run/bin" "$run/logs" "$run/work"
cp "$binary" "$run/bin/revfloe"
# The harness probes git with no arguments and requires exit code 1.
# Set only the repository layout, never translate expected test output.
cat >"$run/bin/git" <<'SH'
#!/bin/sh
dir=${0%/*}
case "$1" in
 "") "$dir/revfloe"; exit 1 ;;
 --exec-path) echo "$dir"; exit 0 ;;
 *) exec "$dir/revfloe" "$@" ;;
esac
SH
chmod +x "$run/bin/git"
export run REVFLOE_GIT_LAYOUT=1 GIT_TEST_INSTALLED="$run/bin" GIT_TEST_EXEC_PATH="$run/bin" GIT_TEST_DEFAULT_INITIAL_BRANCH_NAME=master
export TEST_OUTPUT_DIRECTORY="$run/work" GIT_TERMINAL_PROMPT=0 LC_ALL=C
echo "Reports in $run"
printf '%s\n' "$@" | xargs -n1 -P "${JOBS:-4}" sh -c '
 t=$1
 status=0
 timeout -k 5 "${TEST_TIMEOUT:-120}" sh "./$t" --no-color >"$run/logs/$t.log" 2>&1 || status=$?
 printf "%s\t%d\n" "$t" "$status" >"$run/logs/$t.exit"
' sh
cat "$run"/logs/*.exit | sort >"$run/results.tsv"
awk -v total="$#" '
 $2==0 {pass++}
 $2==124 || $2==137 {timed++}
 END {
 printf "%d scripts requested, %d completed successfully, %d timed out, %d other nonzero/missing\n",total,pass,timed,total-pass-timed
 if (pass!=total) exit 1
 }' "$run/results.tsv"
