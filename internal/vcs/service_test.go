package vcs

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestFileMonitorLifecycle(t *testing.T) {
	_, d := projectFixture(t)
	cmd := monitorName
	reject(t, d, cmd, "status")
	runAt(t, d, cmd, "start")
	defer runAt(t, d, cmd, "stop")
	runAt(t, d, cmd, "status")
	runAt(t, d, cmd, "start")
	query := func(old string) (string, string) {
		out := runAt(t, d, cmd, "query", "2", old)
		key, delta, ok := strings.Cut(out, "\x00")
		if !ok || key == "disabled" {
			t.Fatal("monitor request failed", out)
		}
		return key, delta
	}
	first, all := query("invalid")
	equal(t, all, "/\x00")
	equal(t, runAt(t, d, "status", "-s"), "")
	r := testRepo(t, d)
	idx, e := r.readIndex()
	if e != nil {
		t.Fatal(e)
	}
	r.attr = r.attributesFor(idx.attrSource(), fromWork)
	m := r.statusMonitor()
	if m == nil {
		t.Fatal("no monitor")
	}
	prior := idx.normal("root").entry
	got, e := m.disk(r, "root", prior)
	if e != nil || got != prior || m.hits != 1 {
		t.Fatal("clean cache not used", e, m.hits, m.changes, m.previous, m.next)
	}
	p := filepath.Join(d, "root")
	info, e := os.Stat(p)
	if e != nil {
		t.Fatal(e)
	}
	save(t, d, "root", "edit\n")
	if e = os.Chtimes(p, info.ModTime(), info.ModTime()); e != nil {
		t.Fatal(e)
	}
	save(t, d, "new", "new")
	until := time.Now().Add(3 * time.Second)
	for {
		_, names := query(first)
		if strings.Contains(names, "root\x00") && strings.Contains(names, "new\x00") {
			break
		}
		if time.Now().After(until) {
			t.Fatalf("missing events %q", names)
		}
		time.Sleep(10 * time.Millisecond)
	}
	equal(t, runAt(t, d, "status", "-s"), " M root\n?? new")
	equal(t, runAt(t, d, "status", "-s"), " M root\n?? new")
	save(t, d, ".git/revfloe-fsmonitor--daemon.clean", "corrupt")
	equal(t, runAt(t, d, "status", "-s"), " M root\n?? new")
	runAt(t, d, cmd, "stop")
	reject(t, d, cmd, "status")
	equal(t, runAt(t, d, cmd, "query", first), "disabled\x00/\x00")
	runAt(t, d, cmd, "start")
	_, all = query(first)
	equal(t, all, "/\x00")
}
func TestMaintenanceLifecycle(t *testing.T) {
	d := acceleratorRepo(t, "sha1")
	reject(t, d, "maintenance", "run", "--task=gc", "--task=unknown")
	reject(t, d, "maintenance", "run", "--auto", "--schedule=daily")
	reject(t, d, "maintenance", "start", "--interval=-1s")
	runAt(t, d, "maintenance", "run", "--task=incremental-repack", "--task=commit-graph")
	git(t, d, "commit-graph", "verify")
	git(t, d, "multi-pack-index", "verify")
	r := testRepo(t, d)
	if e := r.loadPacks(); e != nil || len(r.packs) != 1 {
		t.Fatal("packs were not consolidated", len(r.packs), e)
	}
	runAt(t, d, "maintenance", "run", "--schedule=weekly")
	runAt(t, d, "refs", "verify")
	git(t, d, "fsck", "--strict")
	runAt(t, d, "config", "maintenance.loose-objects.auto", "1")
	runAt(t, d, "config", "maintenance.commit-graph.auto", "1")
	id := recordFile(t, d, "later", "test")
	runAt(t, d, "maintenance", "start", "--interval=1s")
	defer runAt(t, d, "maintenance", "stop")
	runAt(t, d, "maintenance", "status")
	until := time.Now().Add(15 * time.Second)
	for !exists(r.servicePath("maintenance", "last")) && time.Now().Before(until) {
		time.Sleep(100 * time.Millisecond)
	}
	if !strings.HasSuffix(contents(t, d, ".git/revfloe-maintenance.last"), " ok\n") {
		t.Fatal(contents(t, d, ".git/revfloe-maintenance.last"))
	}
	runAt(t, d, "maintenance", "stop")
	reject(t, d, "maintenance", "status")
	if exists(r.objectPath(id)) {
		t.Fatal("loose commit was not packed")
	}
	runAt(t, d, "config", "maintenance.auto", "true")
	id = recordFile(t, d, "after", "new")
	if exists(r.objectPath(id)) {
		t.Fatal("automatic commit maintenance did not run")
	}
	runAt(t, d, "fsck", "--full")
	git(t, d, "fsck", "--strict")
}
func TestTableMaintenance(t *testing.T) {
	d := lab(t)
	runAt(t, d, "init", "--git", "--ref-format=reftable", "-b", "main")
	recordFile(t, d, "one", "1")
	id := recordFile(t, d, "two", "2")
	logs := runAt(t, d, "reflog", "show")
	runAt(t, d, "refs", "optimize")
	runAt(t, d, "refs", "verify")
	equal(t, runAt(t, d, "reflog", "show"), logs)
	if len(strings.Fields(contents(t, d, ".git/reftable/tables.list"))) != 1 {
		t.Fatal("uncompacted stack")
	}
	equal(t, runAt(t, d, "rev-parse", "HEAD"), id)
	if hasTables(t) {
		git(t, d, "fsck", "--strict")
		equal(t, git(t, d, "rev-parse", "HEAD"), id)
	}
}
