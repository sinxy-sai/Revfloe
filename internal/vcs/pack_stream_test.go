package vcs

import (
	"bytes"
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"io"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"testing/iotest"
)

func testRepo(t *testing.T, d string) *repo {
	t.Helper()
	r, err := openRepo(d, false)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func testPack(t *testing.T, r *repo, ids []string, opt packOptions) []byte {
	t.Helper()
	var b bytes.Buffer
	if _, err := r.writePack(&b, ids, opt, nil); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestPackDeltaRoundTrip(t *testing.T) {
	rnd := rand.New(rand.NewSource(22))
	for _, size := range []int{0, 1, 15, 127, 128, 255, 512, 65536, 130001} {
		base := make([]byte, size)
		rnd.Read(base)
		for _, next := range [][]byte{nil, base, append([]byte("prefix"), base...), append(bytes.Clone(base[:size/2]), base[size/2+size/4:]...), bytes.Repeat([]byte("x"), size)} {
			delta := makeDelta(base, next)
			obj, err := applyDelta(object{"blob", base}, delta)
			if err != nil || !bytes.Equal(obj.data, next) {
				t.Fatalf("size %d: %v", size, err)
			}
		}
	}
	d := lab(t)
	runAt(t, d, "init", "--git", "-b", "main")
	r := testRepo(t, d)
	var ids []string
	base := make([]byte, 65536)
	rnd.Read(base)
	for i := 0; i < 20; i++ {
		rnd.Read(base[i*1024 : i*1024+64])
		id, err := r.put(object{"blob", base})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	for _, ofs := range []bool{true, false} {
		data := testPack(t, r, ids, packOptions{window: 10, depth: 4, ofs: ofs})
		if len(data) > len(base)*3 {
			t.Fatalf("poor delta compression: %d bytes", len(data))
		}
		dir := t.TempDir()
		runAt(t, dir, "init", "--git")
		dst := testRepo(t, dir)
		name, err := dst.readPack(iotest.HalfReader(bytes.NewReader(data)))
		if err != nil {
			t.Fatal(err)
		}
		path := ".git/objects/pack/" + name + ".idx"
		info := git(t, dir, "verify-pack", "-v", path)
		if !strings.Contains(info, "chain length") {
			t.Fatal("no Git deltas")
		}
		for _, line := range strings.Split(info, "\n") {
			fields := strings.Fields(line)
			if len(fields) == 7 && fields[5] > "4" {
				t.Fatalf("depth limit exceeded: %s", line)
			}
		}
		for _, id := range ids {
			o, err := dst.read(id)
			if err != nil || o.id() != id {
				t.Fatal(err)
			}
			equal(t, git(t, dir, "cat-file", "-s", id), "65536")
		}
		runAt(t, dir, "verify-pack", path)
		runAt(t, dir, "fsck", "--full")
		if _, err = dst.readPack(bytes.NewReader(data)); err != nil {
			t.Fatal("duplicate install", err)
		}
		git(t, dir, "fsck", "--strict", "--no-dangling")
	}
}

func TestPackThinAndForwardReferences(t *testing.T) {
	base := object{"blob", bytes.Repeat([]byte("abcdefgh\n"), 500)}
	target := object{"blob", append(bytes.Clone(base.data), []byte("more")...)}
	for _, thin := range []bool{true, false} {
		d := t.TempDir()
		runAt(t, d, "init", "--git")
		r := testRepo(t, d)
		var buf bytes.Buffer
		count := 2
		if thin {
			count = 1
		}
		buf.Write(packHeader(count))
		if err := writeEntry(&buf, target, deltaBase{id: base.id()}, makeDelta(base.data, target.data), 12, false); err != nil {
			t.Fatal(err)
		}
		if !thin {
			if err := writeEntry(&buf, base, deltaBase{}, nil, int64(buf.Len()), false); err != nil {
				t.Fatal(err)
			}
		}
		sum := sha1.Sum(buf.Bytes())
		buf.Write(sum[:])
		if thin {
			if err := r.unpack(buf.Bytes()); err == nil {
				t.Fatal("accepted missing base")
			}
			if _, err := r.put(base); err != nil {
				t.Fatal(err)
			}
		}
		name, err := r.readPack(iotest.OneByteReader(bytes.NewReader(buf.Bytes())))
		if err != nil {
			t.Fatal(err)
		}
		git(t, d, "verify-pack", "-v", ".git/objects/pack/"+name+".idx")
		if thin {
			if err = os.Remove(r.objectPath(base.id())); err != nil {
				t.Fatal(err)
			}
		}
		equal(t, git(t, d, "cat-file", "-p", target.id()), string(target.data))
		runAt(t, d, "fsck", "--full")
	}
}

type failStream struct{ limit int }

func (f *failStream) Write(p []byte) (int, error) {
	if f.limit < len(p) {
		return 0, io.ErrClosedPipe
	}
	f.limit -= len(p)
	return len(p), nil
}
func TestPackStreamValidation(t *testing.T) {
	d := lab(t)
	runAt(t, d, "init", "--git")
	r := testRepo(t, d)
	id, err := r.put(object{"blob", []byte("stream data")})
	if err != nil {
		t.Fatal(err)
	}
	good := testPack(t, r, []string{id}, standardPack())
	damaged := bytes.Clone(good)
	damaged[len(damaged)-1] ^= 1
	partial := func(data []byte) io.Reader { return bytes.NewReader(data) }
	inputs := []io.Reader{partial(damaged), partial(good[:len(good)-1]), partial(good[:15]), partial(append(bytes.Clone(good), 42)), partial(packHeader(maxPackObjects + 1)), io.MultiReader(partial(good), iotest.ErrReader(io.ErrUnexpectedEOF))}
	for _, input := range inputs {
		if _, err = r.readPack(input); err == nil {
			t.Fatal("bad pack accepted")
		}
		files, err := os.ReadDir(r.file("objects/pack"))
		if err != nil || len(files) > 0 {
			t.Fatalf("published invalid pack %v: %v", files, err)
		}
	}
	if _, err = r.writePack(&failStream{10}, []string{id}, standardPack(), nil); !errors.Is(err, io.ErrClosedPipe) {
		t.Fatal("lost writer error", err)
	}
	var idx bytes.Buffer
	if err = writePackIndex(&idx, []packRecord{{id, 1<<34 + 33, 123}}, make([]byte, 20)); err != nil {
		t.Fatal(err)
	}
	p := packIndex{data: idx.Bytes(), n: 1, width: r.hashSize()}
	raw, _ := hex.DecodeString(id)
	if p.find(raw) != 1<<34+33 || p.crc(0) != 123 {
		t.Fatal("large offset did not round trip")
	}
}

func TestIncrementalPackSelection(t *testing.T) {
	d := lab(t)
	runAt(t, d, "init", "--git", "-b", "main")
	save(t, d, "same", "unchanged")
	save(t, d, "sub/file", "nested")
	old := recordFile(t, d, "main", "old")
	runAt(t, d, "add", ".")
	runAt(t, d, "commit", "-m", "unchanged files")
	base := runAt(t, d, "rev-parse", "HEAD")
	tip := recordFile(t, d, "main", "new")
	r := testRepo(t, d)
	ids, err := r.sendObjects([]string{tip}, map[string]bool{base: true})
	if err != nil || len(ids) != 3 {
		t.Fatal(ids, err)
	}
	var out bytes.Buffer
	if err = r.storageCommand("pack-objects", options{"--stdout": "", "--revs": ""}, nil, strings.NewReader("HEAD\n^HEAD~1\n"), &out, errPack); err != nil {
		t.Fatal(err)
	}
	if got := be.Uint32(out.Bytes()[8:]); got != 3 {
		t.Fatal(got)
	}
	var response bytes.Buffer
	req := packet("want "+tip+" ofs-delta\n") + "0000" + packet("have "+base+"\n") + packet("done\n")
	if err = r.uploadTo([]byte(req), &response); err != nil {
		t.Fatal(err)
	}
	_, err = nextPacket(&response)
	if err != nil || response.Len() < 12 || be.Uint32(response.Bytes()[8:]) != 3 {
		t.Fatal("incremental HTTP response", err)
	}
	if ok, err := r.fastForward(old, tip); err != nil || !ok {
		t.Fatal(err)
	}
	git(t, d, "gc", "--prune=now")
	cmd := exec.Command("git", "pack-objects", "--all", "--stdout", "--delta-base-offset")
	cmd.Dir = d
	pack, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	dst, err := initRepo(t.TempDir(), "main", true, false)
	if err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if err = dst.storageCommand("index-pack", options{"--stdin": ""}, nil, bytes.NewReader(pack), &out, errPack); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(out.String(), "pack\t") {
		t.Fatal(out.String())
	}
	if _, err = dst.reachable([]string{tip}, nil); err != nil {
		t.Fatal(err)
	}
	git(t, dst.dir, "fsck", "--strict", "--no-dangling")
}

// Generate more expanded data than the old 512 MiB aggregate limit,
// without constructing the uncompressed payload or a whole pack in RAM.
func TestPackStreamBeyondAggregateLimit(t *testing.T) {
	if testing.Short() {
		t.Skip("large stream")
	}
	r, err := initRepo(t.TempDir(), "main", true, false)
	if err != nil {
		t.Fatal(err)
	}
	pr, pw := io.Pipe()
	defer pr.Close()
	const count = 513
	go func() {
		sum := sha1.New()
		sink := io.MultiWriter(pw, sum)
		sink.Write(packHeader(count))
		data := make([]byte, 1<<20)
		for i := 0; i < count; i++ {
			be.PutUint32(data, uint32(i))
			if e := writeEntry(sink, object{"blob", data}, deltaBase{}, nil, 0, false); e != nil {
				pw.CloseWithError(e)
				return
			}
		}
		_, e := pw.Write(sum.Sum(nil))
		pw.CloseWithError(e)
	}()
	if _, err = r.readPack(pr); err != nil {
		t.Fatal(err)
	}
	if err = r.loadPacks(); err != nil || len(r.packs) != 1 || r.packs[0].n != count {
		t.Fatal("wrong count", err)
	}
	buf := make([]byte, 1<<20)
	for _, i := range []int{0, count / 2, count - 1} {
		be.PutUint32(buf, uint32(i))
		id := (object{"blob", buf}).id()
		got, err := r.read(id)
		if err != nil || !bytes.Equal(got.data, buf) {
			t.Fatalf("object %d: %v", i, err)
		}
	}
	if files, err := filepath.Glob(r.file("objects/pack/tmp*")); err != nil || len(files) != 0 {
		t.Fatal("temporary files", files, err)
	}
}
