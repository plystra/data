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

func renameGenerated(root, stagedRoot *os.Root, stage, destination string, identity fs.FileInfo) (attempted bool, err error) {
	parent, err := root.Open(".")
	if err != nil {
		return false, err
	}
	defer parent.Close()
	sourceDirectory, err := stagedRoot.Open(".")
	if err != nil {
		return false, err
	}
	defer sourceDirectory.Close()
	opened, err := sourceDirectory.Stat()
	current, statErr := root.Lstat(stage)
	if err != nil || statErr != nil || unsafeGeneratedInfo(opened) || unsafeGeneratedInfo(current) ||
		!os.SameFile(identity, opened) || !os.SameFile(identity, current) {
		return false, ErrGeneratedPath
	}
	// An empty NT relative name opens the pinned directory object itself, adding
	// DELETE for rename without resolving its mutable Project-relative name.
	var empty uint16
	name := generationUnicodeString{MaximumLength: 2, Buffer: &empty}
	attributes := generationObjectAttributes{RootDirectory: syscall.Handle(sourceDirectory.Fd()), ObjectName: &name, Attributes: 0x40 | 0x1000}
	attributes.Length = uint32(unsafe.Sizeof(attributes))
	var source syscall.Handle
	var ioStatus generationIOStatus
	status, _, _ := generationNtOpenFile.Call(uintptr(unsafe.Pointer(&source)), 0x10000|0x100000|0x80,
		uintptr(unsafe.Pointer(&attributes)), uintptr(unsafe.Pointer(&ioStatus)), 1|2|4, 1|0x200000|0x4000|0x20)
	if err := generationNTError(status); err != nil {
		return false, err
	}
	file := os.NewFile(uintptr(source), sourceDirectory.Name())
	defer file.Close()
	opened, err = file.Stat()
	if err != nil || unsafeGeneratedInfo(opened) || !os.SameFile(identity, opened) {
		return false, ErrGeneratedPath
	}
	info := generationRenameInfo{RootDirectory: syscall.Handle(parent.Fd())}
	target, err := syscall.UTF16FromString(destination)
	if err != nil || len(target) > len(info.FileName) {
		return false, ErrGeneratedPath
	}
	copy(info.FileName[:], target)
	info.FileNameLength = uint32((len(target) - 1) * 2)
	status, _, _ = generationNtSetInformationFile.Call(uintptr(source), uintptr(unsafe.Pointer(&ioStatus)),
		uintptr(unsafe.Pointer(&info)), unsafe.Sizeof(info), 10) // FileRenameInformation
	runtime.KeepAlive(parent)
	runtime.KeepAlive(sourceDirectory)
	return true, generationNTError(status)
}
