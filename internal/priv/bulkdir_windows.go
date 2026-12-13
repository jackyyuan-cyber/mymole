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
	"unsafe"

	"golang.org/x/sys/windows"
)

// BulkEntry contains directory entry metadata matching the cross-platform priv.BulkReadDir contract.
type BulkEntry struct {
	Name    string
	IsDir   bool
	IsReg   bool
	IsLink  bool
	Size    int64 // length of the file's data
	Alloc   int64 // bytes the file holds on disk (see OnDiskAt)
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
				e.Alloc = OnDiskAt(filepath.Join(dir, e.Name), info)
			}
		}
		out = append(out, e)
	}
	return out, nil
}

// thinAttrs mark the files that can hold far less on disk than their length
// says: sparse files, NTFS-compressed files, and cloud files kept online only.
const thinAttrs = windows.FILE_ATTRIBUTE_SPARSE_FILE | windows.FILE_ATTRIBUTE_COMPRESSED |
	windows.FILE_ATTRIBUTE_OFFLINE | windows.FILE_ATTRIBUTE_RECALL_ON_OPEN | windows.FILE_ATTRIBUTE_RECALL_ON_DATA_ACCESS

var procGetCompressedFileSizeW = windows.NewLazySystemDLL("kernel32.dll").NewProc("GetCompressedFileSizeW")

// OnDiskAt is what the file at path holds on disk, which is what deleting it
// gives back. A directory listing carries a file's length and attributes but
// not its allocation, so an ordinary file counts by its length (the two differ
// by less than a cluster) and only a file marked sparse, compressed or
// online-only is asked what it really holds. That query reads metadata alone:
// it does not download a cloud file.
func OnDiskAt(path string, info os.FileInfo) int64 {
	size := info.Size()
	raw, ok := info.Sys().(*syscall.Win32FileAttributeData)
	if !ok || raw.FileAttributes&thinAttrs == 0 {
		return size
	}
	if held, ok := compressedFileSize(path); ok {
		return held
	}
	return size
}

// compressedFileSize wraps GetCompressedFileSizeW: the bytes of disk storage a
// file uses, with compression and sparse ranges taken into account.
func compressedFileSize(path string) (int64, bool) {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return 0, false
	}
	var high uint32
	low, _, callErr := procGetCompressedFileSizeW.Call(uintptr(unsafe.Pointer(p)), uintptr(unsafe.Pointer(&high)))
	// INVALID_FILE_SIZE is also a valid low half; only a set last error makes it a failure.
	if uint32(low) == 0xFFFFFFFF {
		if errno, ok := callErr.(syscall.Errno); !ok || errno != 0 {
			return 0, false
		}
	}
	return int64(high)<<32 | int64(uint32(low)), true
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
