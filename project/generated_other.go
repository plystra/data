//go:build !windows && !linux

package project

import (
	"io/fs"
	"os"
)

const atomicInstallSupported = false

func unsafeGeneratedInfo(info fs.FileInfo) bool              { return info.Mode()&fs.ModeSymlink != 0 }
func generatedModeMatches(actual, expected fs.FileMode) bool { return actual == expected }
func renameGenerated(*os.Root, *os.Root, string, string, fs.FileInfo) (bool, error) {
	return false, ErrAtomicInstall
}
