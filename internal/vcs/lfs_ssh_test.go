package vcs

import (
	"io"
	"net"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestLFSSSHProtocol(t *testing.T) {
	root := lab(t)
	makeRepo := func(name string) *repo {
		r, e := initRepo(filepath.Join(root, name), "main", true, true)
		if e != nil {
			t.Fatal(e)
		}
		return r
	}
	a, b, c := makeRepo("src"), makeRepo("remote"), makeRepo("dst")
	data := "ERR binary\x00" + strings.Repeat("\x00\n00010000", 20000)
	p, e := a.lfsIngest(strings.NewReader(data), nil, true)
	if e != nil {
		t.Fatal(e)
	}
	for _, push := range []bool{true, true, false} {
		l, r := net.Pipe()
		l.SetDeadline(time.Now().Add(10 * time.Second))
		r.SetDeadline(time.Now().Add(10 * time.Second))
		defer l.Close()
		defer r.Close()
		done := make(chan error, 1)
		go func() { defer r.Close(); done <- b.serveLFSSSH(&lfsWire{in: r, out: r}, push) }()
		s := &lfsWire{in: l, out: l}
		if e = s.start(); e != nil {
			t.Fatal(e)
		}
		client := c
		if push {
			client = a
		}
		if e = client.sshObject(s, p, push); e != nil {
			t.Fatal(e)
		}
		if _, _, e = s.control("quit", nil, nil); e != nil {
			t.Fatal(e)
		}
		if e = <-done; e != nil {
			t.Fatal(e)
		}
	}
	f, e := c.lfsOpen(p)
	if e != nil {
		t.Fatal(e)
	}
	defer f.Close()
	got, e := io.ReadAll(f)
	if e != nil || string(got) != data {
		t.Fatal("LFS bytes differ")
	}
}
