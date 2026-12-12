package main

import (
	"path/filepath"
	"runtime"

	"github.com/egoist/mygo"
)

func isWindows() bool {
	return runtime.GOOS == "windows"
}

func isDarwin() bool {
	return runtime.GOOS == "darwin"
}

func modKeyLabel() string {
	if isWindows() {
		return "Ctrl+"
	}
	return "⌘"
}

func fileManagerName() string {
	if isWindows() {
		return "资源管理器"
	}
	return "Finder"
}

func trashName() string {
	if isWindows() {
		return "回收站"
	}
	return "废纸篓"
}

func monoFontName() string {
	if isWindows() {
		return "Consolas"
	}
	return "Menlo"
}

func openSystemTrash(home string) error {
	if isWindows() {
		return mygo.Shell.OpenPath("shell:RecycleBinFolder")
	}
	if err := mygo.Shell.OpenExternal("trash://"); err != nil {
		return mygo.Shell.OpenPath(filepath.Join(home, ".Trash"))
	}
	return nil
}
