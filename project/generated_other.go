//go:build !windows && !linux

package project

import (
	"io/fs"
	"os"
)

const atomicInstallSupported = false

func unsafeGeneratedInfo(info fs.FileInfo) bool              { return info.Mode()&fs.ModeSymlink != 0 }
func generatedModeMatches(actual, expected fs.FileMode) bool { return actual == expected }
func renameGeneratedFirst(*os.Root, string) error            { return ErrAtomicInstall }
