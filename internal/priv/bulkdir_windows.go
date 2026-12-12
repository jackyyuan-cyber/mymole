//go:build windows

package priv

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

// BulkEntry contains directory entry metadata matching the cross-platform priv.BulkReadDir contract.
type BulkEntry struct {
	Name    string
	IsDir   bool
	IsReg   bool
	IsLink  bool
	Size    int64
	ModTime time.Time
	Dev     int32
	Ino     uint64
	Nlink   uint32
}

// BulkReadDir reads all entries and metadata of dir on Windows.
// On Windows, os.File.ReadDir uses FindFirstFile/FindNextFile which already returns size,
// timestamps, and reparse-point attributes without extra Stat syscalls per entry.
func BulkReadDir(dir string) ([]BulkEntry, error) {
	f, err := os.Open(dir)
	if err != nil {
		return nil, err
	}
	entries, err := f.ReadDir(-1)
	_ = f.Close()
	if err != nil && len(entries) == 0 {
		return nil, err
	}
	out := make([]BulkEntry, 0, len(entries))
	for _, d := range entries {
		mode := d.Type()
		isLink := mode&os.ModeSymlink != 0
		isDir := d.IsDir()
		isReg := mode.IsRegular()
		e := BulkEntry{
			Name:   d.Name(),
			IsDir:  isDir,
			IsReg:  isReg,
			IsLink: isLink,
			Nlink:  1,
		}
		if info, iErr := d.Info(); iErr == nil {
			e.ModTime = info.ModTime()
			if raw, ok := info.Sys().(*syscall.Win32FileAttributeData); ok {
				if raw.FileAttributes&syscall.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
					e.IsLink = true
					e.IsDir = false
					e.IsReg = false
				}
			}
			if e.IsReg {
				e.Size = info.Size()
			}
		}
		out = append(out, e)
	}
	return out, nil
}

// FastDirSizeParallel measures a large directory tree fanning out top-level subdirectories across CPU cores.
func FastDirSizeParallel(ctx context.Context, root string) (totalBytes int64, fileCount int64) {
	entries, err := BulkReadDir(root)
	if err != nil {
		return 0, 0
	}
	var subDirs []string
	for _, e := range entries {
		if ctx.Err() != nil {
			return totalBytes, fileCount
		}
		if e.IsLink {
			continue
		}
		if e.IsDir {
			subDirs = append(subDirs, filepath.Join(root, e.Name))
		} else if e.IsReg {
			totalBytes += e.Size
			fileCount++
		}
	}
	if len(subDirs) <= 1 {
		for _, sd := range subDirs {
			b, c := FastDirSize(ctx, sd)
			totalBytes += b
			fileCount += c
		}
		return totalBytes, fileCount
	}

	var sumBytes, sumFiles atomic.Int64
	var wg sync.WaitGroup
	sem := make(chan struct{}, max(4, min(runtime.NumCPU(), len(subDirs))))
	for _, sd := range subDirs {
		if ctx.Err() != nil {
			break
		}
		wg.Add(1)
		sem <- struct{}{}
		go func(d string) {
			defer wg.Done()
			defer func() { <-sem }()
			b, c := FastDirSize(ctx, d)
			sumBytes.Add(b)
			sumFiles.Add(c)
		}(sd)
	}
	wg.Wait()
	return totalBytes + sumBytes.Load(), fileCount + sumFiles.Load()
}
