//go:build windows

package vcs

import (
	"os"
	"os/exec"
	"syscall"
	"unsafe"
)

func detachService(c *exec.Cmd) {
	c.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000 | syscall.CREATE_NEW_PROCESS_GROUP}
}

var kernel = syscall.NewLazyDLL("kernel32.dll")

// The kernel releases the byte-range lock even if the process is killed.
func lockGuard(f *os.File) error {
	var ov syscall.Overlapped
	ok, _, err := kernel.NewProc("LockFileEx").Call(f.Fd(), 3, 0, 1, 0, uintptr(unsafe.Pointer(&ov)))
	if ok == 0 {
		return err
	}
	return nil
}

func durableRename(src, dst string) error {
	from, err := syscall.UTF16PtrFromString(src)
	if err != nil {
		return err
	}
	to, err := syscall.UTF16PtrFromString(dst)
	if err != nil {
		return err
	}
	// MOVEFILE_REPLACE_EXISTING | MOVEFILE_WRITE_THROUGH
	ok, _, err := kernel.NewProc("MoveFileExW").Call(uintptr(unsafe.Pointer(from)), uintptr(unsafe.Pointer(to)), 9)
	if ok == 0 {
		return err
	}
	return nil
}

func syncDir(string) error { return nil }
