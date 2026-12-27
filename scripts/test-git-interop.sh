#!/bin/sh
# Native Git/Revfloe checks for a clean Linux test environment. All new
# repositories live in a unique subdirectory of the supplied scratch area.
set -eu
test "$#" -eq 2 || { echo "usage: sh scripts/test-git-interop.sh /path/to/revfloe /path/to/scratch" >&2; exit 2; }
case "$1" in /*) rv=$1 ;; *) rv=$PWD/$1 ;; esac
test -x "$rv"
mkdir -p "$2"
scratch=$(cd "$2" && pwd -P)
run=$(mktemp -d "$scratch/interop.XXXXXXXX")
echo "Test repositories in $run"
cd "$run"
unset GIT_DIR GIT_COMMON_DIR GIT_WORK_TREE GIT_INDEX_FILE GIT_OBJECT_DIRECTORY GIT_ALTERNATE_OBJECT_DIRECTORIES
export GIT_CONFIG_NOSYSTEM=1 GIT_CONFIG_GLOBAL="$run/.gitconfig" GIT_TERMINAL_PROMPT=0 HOME="$run" LC_ALL=C
mkdir bin
cat >bin/revfloe-test-upload <<'SH'
#!/bin/sh
exec "$REVFLOE_TEST_BINARY" upload-pack "$@"
SH
chmod +x bin/revfloe-test-upload
export PATH="$run/bin:$PATH" REVFLOE_TEST_BINARY="$rv"

# Exercise real protocol v2 negotiation, then verify the missing frontier
# before either client is allowed to populate it by lazy fetching.
git init -q -b main source
mkdir -p source/src/child
echo deep >source/src/child/item
echo root >source/README
git -C source add .
git -C source -c user.name=Tester -c user.email=tester@example.org commit -qm initial
git clone --bare -q source origin.git
for depth in 0 1 2; do
 dir=checkout-$depth
 git -c protocol.version=2 clone -q --filter=tree:$depth --no-checkout --no-local --upload-pack=revfloe-test-upload "$run/origin.git" "$dir"
 case "$depth" in
  0) spec='HEAD^{tree}' ;;
  1) spec=HEAD:src ;;
  2) spec=HEAD:src/child ;;
 esac
 missing=$(git -C source rev-parse "$spec")
 git -C "$dir" rev-list --objects --missing=print HEAD >list
 grep -Fqx "?$missing" list
 git -C "$dir" fsck --strict
 test "$("$rv" -C "$dir" show HEAD:src/child/item)" = deep
 "$rv" -C "$dir" promisor fetch
 "$rv" -C "$dir" promisor list >promised
 test ! -s promised
 git -C "$dir" fsck --strict
 echo "Git client with Revfloe upload-pack, tree:$depth OK"
done

# Make exactly 1,200 commits. Twelve touch src/check, the others touch
# one of twenty documents. Test matching files, a directory and a miss.
git init -q -b main history
cd history
awk 'BEGIN {
 for(i=0;i<1200;i++) {
  subject="v" i; p=(i%100==0)?"src/check":"docs/example-" (i%20)
  v="value " i "\n"
  printf "commit refs/heads/main\ncommitter Tester <tester@example.org> %d +0000\ndata %d\n%s\nM 100644 inline %s\ndata %d\n%s\n",1500000000+i,length(subject),subject,p,length(v),v
 }
}' >../commits
git fast-import --quiet <../commits
git rev-parse HEAD~600 >../base
"$rv" commit-graph write --stdin-commits --split --changed-paths <../base
"$rv" commit-graph write --reachable --split=no-merge --changed-paths
git commit-graph verify --no-progress
"$rv" commit-graph verify
test "$(wc -l <.git/objects/info/commit-graphs/commit-graph-chain)" -eq 2
for path in src/check docs/example-17 absent docs; do
 git rev-list HEAD -- "$path" >../native
 "$rv" rev-list HEAD -- "$path" >../bloom
 "$rv" -c core.commitGraph=false rev-list HEAD -- "$path" >../plain
 cmp ../native ../bloom
 cmp ../native ../plain
 echo "$path: $(wc -l <../native) commits OK"
done
