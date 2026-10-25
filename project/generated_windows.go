package project

import (
	"io/fs"
	"os"
	"runtime"
	"syscall"
	"unsafe"
)

const atomicInstallSupported = true

func unsafeGeneratedInfo(info fs.FileInfo) bool {
	attributes, ok := info.Sys().(*syscall.Win32FileAttributeData)
	return !ok || info.Mode()&fs.ModeSymlink != 0 || attributes.FileAttributes&syscall.FILE_ATTRIBUTE_REPARSE_POINT != 0
}

func generatedModeMatches(actual, expected fs.FileMode) bool {
	// Windows represents POSIX write permissions through the read-only attribute.
	want := fs.FileMode(0o444)
	if expected&0o200 != 0 {
		want = 0o666
	}
	return actual == want
}

// These layouts follow the native relative-handle rename used by os.Root,
// with ReplaceIfExists false so even a concurrently created empty tree wins.
type generationUnicodeString struct {
	Length, MaximumLength uint16
	Buffer                *uint16
}
type generationObjectAttributes struct {
	Length                                       uint32
	RootDirectory                                syscall.Handle
	ObjectName                                   *generationUnicodeString
	Attributes                                   uint32
	SecurityDescriptor, SecurityQualityOfService uintptr
}
type generationIOStatus struct{ Status, Information uintptr }
type generationRenameInfo struct {
	ReplaceIfExists bool
	RootDirectory   syscall.Handle
	FileNameLength  uint32
	FileName        [260]uint16
}

var generationNT = syscall.NewLazyDLL("ntdll.dll")
var generationNtOpenFile = generationNT.NewProc("NtOpenFile")
var generationNtSetInformationFile = generationNT.NewProc("NtSetInformationFile")
var generationNtStatusToDosError = generationNT.NewProc("RtlNtStatusToDosError")

func generationNTError(status uintptr) error {
	if int32(status) >= 0 {
		return nil
	}
	errno, _, _ := generationNtStatusToDosError.Call(status)
	return syscall.Errno(errno)
}

func renameGeneratedFirst(root *os.Root, stage string) error {
	parent, err := root.Open(".")
	if err != nil {
		return err
	}
	defer parent.Close()
	name, err := syscall.UTF16FromString(stage)
	if err != nil {
		return err
	}
	unicode := generationUnicodeString{Length: uint16((len(name) - 1) * 2), MaximumLength: uint16(len(name) * 2), Buffer: &name[0]}
	attributes := generationObjectAttributes{RootDirectory: syscall.Handle(parent.Fd()), ObjectName: &unicode, Attributes: 0x40 | 0x1000}
	attributes.Length = uint32(unsafe.Sizeof(attributes))
	var source syscall.Handle
	var ioStatus generationIOStatus
	// DELETE | SYNCHRONIZE; share read/write/delete; directory, no-reparse,
	// backup intent and synchronous I/O. No absolute path is resolved here.
	status, _, _ := generationNtOpenFile.Call(uintptr(unsafe.Pointer(&source)), 0x10000|0x100000,
		uintptr(unsafe.Pointer(&attributes)), uintptr(unsafe.Pointer(&ioStatus)), 1|2|4, 1|0x200000|0x4000|0x20)
	if err := generationNTError(status); err != nil {
		return err
	}
	defer syscall.CloseHandle(source)
	info := generationRenameInfo{RootDirectory: syscall.Handle(parent.Fd())}
	target, _ := syscall.UTF16FromString("dataaccess")
	copy(info.FileName[:], target)
	info.FileNameLength = uint32((len(target) - 1) * 2)
	status, _, _ = generationNtSetInformationFile.Call(uintptr(source), uintptr(unsafe.Pointer(&ioStatus)),
		uintptr(unsafe.Pointer(&info)), unsafe.Sizeof(info), 10) // FileRenameInformation
	runtime.KeepAlive(parent)
	runtime.KeepAlive(name)
	return generationNTError(status)
}
