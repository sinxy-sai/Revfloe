package vcs

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func packPaths(t *testing.T, d string) []string {
	t.Helper()
	found, err := filepath.Glob(filepath.Join(d, ".git", "objects", "pack", "pack-*.pack"))
	if err != nil {
		t.Fatal(err)
	}
	return found
}
func TestRepackAndGarbageCollection(t *testing.T) {
	d := lab(t)
	runAt(t, d, "init", "--git", "-b", "main")
	one := recordFile(t, d, "item", "initial\n")
	runAt(t, d, "tag", "-a", "-m", "first", "v1")
	save(t, d, "attr", "in index")
	runAt(t, d, "add", "attr")
	staged := git(t, d, "rev-parse", ":attr")
	index := contents(t, d, ".git/index")
	original := runAt(t, d, "count-objects", "-v")
	runAt(t, d, "gc", "--dry-run", "--prune=now")
	equal(t, runAt(t, d, "count-objects", "-v"), original)
	runAt(t, d, "repack", "-d")
	p := packPaths(t, d)
	if len(p) != 1 {
		t.Fatal(p)
	}
	git(t, d, "verify-pack", "-v", p[0])
	equal(t, contents(t, d, ".git/index"), index)
	equal(t, git(t, d, "cat-file", "-p", staged), "in index")
	if !strings.Contains(runAt(t, d, "count-objects", "-v"), "count: 0\n") {
		t.Fatal("loose copies retained")
	}
	runAt(t, d, "repack", "-d")
	if len(packPaths(t, d)) != 1 {
		t.Fatal("empty incremental pack")
	}
	git(t, d, "commit", "-qm", "git commit")
	two := recordFile(t, d, "item", "new\n")
	runAt(t, d, "repack", "-d", "--window=0")
	if len(packPaths(t, d)) != 2 || !exists(p[0]) {
		t.Fatal("not incremental")
	}
	keep := strings.TrimSuffix(p[0], ".pack") + ".keep"
	save(t, filepath.Dir(keep), filepath.Base(keep), "protect")
	runAt(t, d, "gc", "--aggressive", "--prune=now")
	if !exists(p[0]) || len(packPaths(t, d)) != 2 {
		t.Fatal("removed kept pack")
	}
	if err := os.Remove(keep); err != nil {
		t.Fatal(err)
	}
	runAt(t, d, "repack", "-ad")
	if len(packPaths(t, d)) != 1 {
		t.Fatal("expected consolidation")
	}
	runAt(t, d, "gc", "--no-prune")
	runAt(t, d, "config", "gc.auto", "0")
	equal(t, runAt(t, d, "gc", "--auto"), "No automatic maintenance needed.")
	runAt(t, d, "config", "gc.pruneExpire", "2.weeks.ago")
	reject(t, d, "config", "gc.auto", "-1")
	reject(t, d, "config", "gc.pruneExpire", "bogus")
	equal(t, git(t, d, "rev-parse", "v1^{}"), one)
	equal(t, git(t, d, "rev-parse", "HEAD"), two)
	equal(t, runAt(t, d, "rev-parse", one[:10]), one)
	equal(t, runAt(t, d, "status", "-s"), "")
	git(t, d, "fsck", "--strict")
	git(t, d, "gc", "--prune=now")
	runAt(t, d, "fsck", "--full")
	runAt(t, d, "gc", "--prune=now")
	equal(t, git(t, d, "rev-parse", "HEAD"), two)
	git(t, d, "fsck", "--strict")
}

func TestGCProtection(t *testing.T) {
	d := lab(t)
	runAt(t, d, "init", "--git", "-b", "main")
	one := recordFile(t, d, "tracked", "one")
	saved := recordFile(t, d, "tracked", "two")
	runAt(t, d, "reset", "--hard", one)
	// The previous commit now survives only through its reflog.
	if err := os.Remove(filepath.Join(d, ".git", "ORIG_HEAD")); err != nil {
		t.Fatal(err)
	}
	r := testRepo(t, d)
	put := func(s string) string {
		id, err := r.put(object{"blob", []byte(s)})
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	stale, recent, orig, fetch := put("stale"), put("recent"), put("orig"), put("fetch")
	save(t, d, ".git/ORIG_HEAD", orig+"\n")
	save(t, d, ".git/FETCH_HEAD", fetch+"\t\tsaved\n")
	child := put("old child")
	tree, err := r.writeTree(snapshot{"old": entry{0100644, child}})
	if err != nil {
		t.Fatal(err)
	}
	old := time.Now().AddDate(0, 0, -30)
	for _, id := range []string{stale, child} {
		if err = os.Chtimes(r.objectPath(id), old, old); err != nil {
			t.Fatal(err)
		}
	}
	result := runAt(t, d, "prune", "-n")
	if !strings.Contains(result, stale) || strings.Contains(result, child) || !exists(r.objectPath(stale)) {
		t.Fatal(result)
	}
	runAt(t, d, "prune")
	if exists(r.objectPath(stale)) || !exists(r.objectPath(recent)) || !exists(r.objectPath(child)) {
		t.Fatal("expiration or recent closure")
	}
	runAt(t, d, "repack", "-d")
	runAt(t, d, "gc", "--prune=now")
	for _, id := range []string{recent, child, tree} {
		reject(t, d, "cat-file", "-t", id)
	}
	for _, id := range []string{one, saved, orig, fetch} {
		runAt(t, d, "cat-file", "-t", id)
	}
	equal(t, runAt(t, d, "rev-parse", "HEAD@{1}"), saved)
	equal(t, runAt(t, d, "status", "-s"), "")
	git(t, d, "fsck", "--strict", "--no-dangling")
}

func TestMaintenanceFailsClosed(t *testing.T) {
	d := lab(t)
	runAt(t, d, "init", "--git", "-b", "main")
	id := recordFile(t, d, "x", "one")
	runAt(t, d, "repack", "-d")
	p := packPaths(t, d)[0]
	r := testRepo(t, d)
	loose, err := r.put(object{"blob", []byte("orphan")})
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{".git/index.lock", ".git/refs/heads/main.lock", ".git/objects/info/alternates", ".git/objects/pack/multi-pack-index", ".git/gc.pid"} {
		save(t, d, path, "other writer")
		reject(t, d, "gc", "--prune=now")
		equal(t, contents(t, d, path), "other writer")
		if err = os.Remove(filepath.Join(d, path)); err != nil {
			t.Fatal(err)
		}
	}
	guard, err := r.guard()
	if err != nil {
		t.Fatal(err)
	}
	reject(t, d, "gc", "--prune=now")
	guard.Close()
	reject(t, d, "gc", "--prune=nonsense")
	reject(t, d, "repack", "--depth=129")
	reject(t, d, "gc", "--no-prune", "--prune=now")
	bytesBefore, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	broken := bytes.Clone(bytesBefore)
	broken[15] ^= 1
	if err = os.WriteFile(p, broken, 0600); err != nil {
		t.Fatal(err)
	}
	reject(t, d, "verify-pack")
	reject(t, d, "fsck", "--full")
	reject(t, d, "gc", "--prune=now")
	if !exists(r.objectPath(loose)) || !exists(p) {
		t.Fatal("retired data after corruption")
	}
	if err = os.WriteFile(p, bytesBefore, 0600); err != nil {
		t.Fatal(err)
	}
	r.onCheckpoint = func(point string) {
		if point == "pack:before-cleanup" {
			save(t, d, ".git/refs/tags/rescued", loose+"\n")
		}
	}
	if err = r.maintenance("gc", options{"--prune": "now"}, io.Discard); err == nil {
		t.Fatal("ignored changed roots")
	}
	equal(t, git(t, d, "rev-parse", "rescued"), loose)
	equal(t, git(t, d, "cat-file", "-p", loose), "orphan")
	equal(t, git(t, d, "rev-parse", "HEAD"), id)
	git(t, d, "fsck", "--strict")
}

func TestPackPublicationRetry(t *testing.T) {
	for _, point := range []string{"pack:data", "pack:index", "pack:before-cleanup"} {
		t.Run(point, func(t *testing.T) {
			d := lab(t)
			runAt(t, d, "init", "--git", "-b", "main")
			id := recordFile(t, d, "path", "before")
			r := testRepo(t, d)
			r.onCheckpoint = func(step string) {
				if step == point {
					panic(point)
				}
			}
			func() {
				defer func() {
					if recover() != point {
						t.Fatal("missed checkpoint")
					}
				}()
				r.maintenance("gc", options{}, io.Discard)
			}()
			if !exists(r.objectPath(id)) {
				t.Fatal("old object removed before publication completed")
			}
			equal(t, git(t, d, "cat-file", "-t", id), "commit")
			runAt(t, d, "gc")
			git(t, d, "fsck", "--strict")
			equal(t, runAt(t, d, "status", "-s"), "")
		})
	}
}
func TestCruftPackAges(t *testing.T) {
	d := lab(t)
	runAt(t, d, "init", "--git", "-b", "main")
	head := recordFile(t, d, "path", "one")
	r := testRepo(t, d)
	id, err := r.put(object{"blob", []byte("temporarily unreachable")})
	if err != nil {
		t.Fatal(err)
	}
	original := time.Now().AddDate(0, 0, -5)
	if err = os.Chtimes(r.objectPath(id), original, original); err != nil {
		t.Fatal(err)
	}
	runAt(t, d, "gc")
	file, err := filepath.Glob(r.file("objects/pack/*.mtimes"))
	if err != nil || len(file) != 1 {
		t.Fatal(file, err)
	}
	raw, err := os.ReadFile(file[0])
	if err != nil || len(raw) != 56 || int64(be.Uint32(raw[12:])) != original.Unix() {
		t.Fatal("lost original modification time", err)
	}
	raw[12] ^= 1
	if err = os.WriteFile(file[0], raw, 0600); err != nil {
		t.Fatal(err)
	}
	reject(t, d, "verify-pack")
	reject(t, d, "gc", "--prune=now")
	equal(t, git(t, d, "cat-file", "-p", id), "temporarily unreachable")
	raw[12] ^= 1
	if err = os.WriteFile(file[0], raw, 0600); err != nil {
		t.Fatal(err)
	}
	git(t, d, "fsck", "--strict", "--no-dangling")
	git(t, d, "repack", "-d", "--cruft", "--cruft-expiration=10.days.ago")
	runAt(t, d, "gc", "--prune=7.days.ago")
	equal(t, runAt(t, d, "cat-file", "-t", id), "blob")
	runAt(t, d, "gc", "--prune=3.days.ago")
	reject(t, d, "cat-file", "-t", id)
	equal(t, git(t, d, "rev-parse", "HEAD"), head)
	git(t, d, "fsck", "--strict")
}
