package vcs

import (
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"unsafe"
)

// Git for Windows records its installation path at setup. Reading the
// config does not require starting Git or searching the current directory.
var systemConfigDir = sync.OnceValue(func() string {
	sub, _ := syscall.UTF16PtrFromString("SOFTWARE\\GitForWindows")
	field, _ := syscall.UTF16PtrFromString("InstallPath")
	for _, root := range []syscall.Handle{syscall.HKEY_CURRENT_USER, syscall.HKEY_LOCAL_MACHINE} {
		var key syscall.Handle
		if syscall.RegOpenKeyEx(root, sub, 0, syscall.KEY_READ, &key) != nil {
			continue
		}
		var buf [4096]uint16
		n := uint32(len(buf) * 2)
		var kind uint32
		err := syscall.RegQueryValueEx(key, field, nil, &kind, (*byte)(unsafe.Pointer(&buf[0])), &n)
		syscall.RegCloseKey(key)
		if err == nil && kind == syscall.REG_SZ {
			path := syscall.UTF16ToString(buf[:])
			if filepath.IsAbs(path) {
				return filepath.Join(path, "etc")
			}
		}
	}
	return filepath.Join(os.Getenv("ProgramFiles"), "Git", "etc")
})
