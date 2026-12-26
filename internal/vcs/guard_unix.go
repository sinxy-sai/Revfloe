//go:build linux || darwin || freebsd || netbsd || openbsd || dragonfly

package vcs

import (
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
)

func detachService(c *exec.Cmd)  { c.SysProcAttr = &syscall.SysProcAttr{Setsid: true} }
func lockGuard(f *os.File) error { return syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) }

func syncDir(path string) error {
	d, err := os.Open(path)
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}

func durableRename(src, dst string) error {
	if err := os.Rename(src, dst); err != nil {
		return err
	}
	if err := syncDir(filepath.Dir(dst)); err != nil {
		return err
	}
	if filepath.Dir(src) != filepath.Dir(dst) {
		return syncDir(filepath.Dir(src))
	}
	return nil
}
