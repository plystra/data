package project

import (
	"io/fs"
	"os"
	"runtime"
	"syscall"
	"unsafe"
)

const atomicInstallSupported = true

func unsafeGeneratedInfo(info fs.FileInfo) bool              { return info.Mode()&fs.ModeSymlink != 0 }
func generatedModeMatches(actual, expected fs.FileMode) bool { return actual == expected }

func renameGenerated(root, _ *os.Root, stage, destination string, _ fs.FileInfo) (attempted bool, err error) {
	// Linux renameat2(RENAME_NOREPLACE) fails closed on older kernels/filesystems.
	// It cannot assert the source inode. The caller must verify the installed
	// identity, complete output and Project root, preserving uncertain commits.
	// Trap numbers are the Linux ABI values recorded by Go's x/sys sources.
	traps := map[string]uintptr{"amd64": 316, "386": 353, "arm": 382, "arm64": 276, "loong64": 276, "riscv64": 276, "ppc64": 357, "ppc64le": 357, "s390x": 347, "mips": 4351, "mipsle": 4351, "mips64": 5311, "mips64le": 5311}
	trap, ok := traps[runtime.GOARCH]
	if !ok {
		return false, ErrAtomicInstall
	}
	parent, err := root.Open(".")
	if err != nil {
		return false, err
	}
	defer parent.Close()
	from, err := syscall.BytePtrFromString(stage)
	if err != nil {
		return false, err
	}
	to, err := syscall.BytePtrFromString(destination)
	if err != nil {
		return false, err
	}
	_, _, errno := syscall.Syscall6(trap, parent.Fd(), uintptr(unsafe.Pointer(from)), parent.Fd(), uintptr(unsafe.Pointer(to)), 1, 0)
	runtime.KeepAlive(parent)
	if errno != 0 {
		return true, errno
	}
	return true, nil
}
