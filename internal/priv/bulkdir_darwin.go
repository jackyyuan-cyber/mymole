//go:build darwin

package priv

import (
	"context"
	"encoding/binary"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"

	"github.com/ebitengine/purego"
)

// BulkEntry contains directory entry metadata retrieved in a single macOS getattrlistbulk(2) batch syscall,
// avoiding per-file lstat(2) overhead on large APFS directory trees.
type BulkEntry struct {
	Name    string
	IsDir   bool
	IsReg   bool
	IsLink  bool
	Size    int64 // length of the file's data
	Alloc   int64 // bytes the file occupies on disk: far less than Size for a sparse file, more for a tiny one
	ModTime time.Time
	Dev     int32
	Ino     uint64
	Nlink   uint32
}

const (
	attrBitMapCount      = 5
	attrCmnName          = 0x00000001
	attrCmnDevID         = 0x00000002
	attrCmnObjType       = 0x00000008
	attrCmnModTime       = 0x00000400
	attrCmnFileID        = 0x02000000
	attrCmnReturnedAttrs = 0x80000000

	// File attributes come back in the order of their bits.
	attrFileLinkCount  = 0x00000001
	attrFileAllocSize  = 0x00000004 // allocated size of all forks, what du counts
	attrFileDataLength = 0x00000200

	fsoptNoFollow = 0x00000001

	vReg = 1
	vDir = 2
	vLnk = 5
)

type darwinAttrList struct {
	bitmapCount uint16
	reserved    uint16
	commonAttr  uint32
	volAttr     uint32
	dirAttr     uint32
	fileAttr    uint32
	forkAttr    uint32
}

var (
	getattrlistbulkFn func(dirfd int32, attrList unsafe.Pointer, attrBuf unsafe.Pointer, attrBufSize uintptr, options uint64) int32
	bulkBufPool       = sync.Pool{
		New: func() any {
			b := make([]byte, 64*1024)
			return &b
		},
	}
)

func init() {
	purego.RegisterLibFunc(&getattrlistbulkFn, purego.RTLD_DEFAULT, "getattrlistbulk")
}

// BulkReadDir reads all entries and metadata of dir using macOS getattrlistbulk(2),
// falling back transparently to os.File.ReadDir(-1) + Info() if unsupported on the underlying filesystem.
func BulkReadDir(dir string) ([]BulkEntry, error) {
	fd, err := syscall.Open(dir, syscall.O_RDONLY|syscall.O_DIRECTORY|syscall.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	defer syscall.Close(fd)

	al := darwinAttrList{
		bitmapCount: attrBitMapCount,
		commonAttr:  attrCmnReturnedAttrs | attrCmnName | attrCmnDevID | attrCmnObjType | attrCmnModTime | attrCmnFileID,
		fileAttr:    attrFileLinkCount | attrFileAllocSize | attrFileDataLength,
	}

	bufPtr := bulkBufPool.Get().(*[]byte)
	buf := *bufPtr
	defer bulkBufPool.Put(bufPtr)

	var out []BulkEntry
	for {
		n := getattrlistbulkFn(int32(fd), unsafe.Pointer(&al), unsafe.Pointer(&buf[0]), uintptr(len(buf)), fsoptNoFollow)
		if n < 0 {
			// Fallback to standard unsorted ReadDir for filesystems that do not support getattrlistbulk (e.g. SMB/exFAT)
			if len(out) == 0 {
				return bulkReadDirFallback(dir)
			}
			return out, nil
		}
		if n == 0 {
			return out, nil
		}

		off := 0
		for i := int32(0); i < n && off+4 <= len(buf); i++ {
			recLen := int(binary.LittleEndian.Uint32(buf[off : off+4]))
			if recLen < 24 || off+recLen > len(buf) {
				break
			}
			rec := buf[off : off+recLen]
			off += recLen

			// returned attribute_set_t starts at byte 4 (5 x uint32 = 20 bytes)
			retCmn := binary.LittleEndian.Uint32(rec[4:8])
			retFile := binary.LittleEndian.Uint32(rec[16:20])
			pos := 24

			var e BulkEntry
			if retCmn&attrCmnName != 0 {
				if pos+8 > len(rec) {
					continue
				}
				nameOff := int(int32(binary.LittleEndian.Uint32(rec[pos : pos+4])))
				nameLen := int(binary.LittleEndian.Uint32(rec[pos+4 : pos+8]))
				nameStart := pos + nameOff
				if nameStart >= 0 && nameLen > 0 && nameStart+nameLen <= len(rec) {
					rawName := rec[nameStart : nameStart+nameLen]
					// Trim trailing NUL byte(s)
					for len(rawName) > 0 && rawName[len(rawName)-1] == 0 {
						rawName = rawName[:len(rawName)-1]
					}
					e.Name = string(rawName)
				}
				pos += 8
			}
			if retCmn&attrCmnDevID != 0 {
				if pos+4 > len(rec) {
					continue
				}
				e.Dev = int32(binary.LittleEndian.Uint32(rec[pos : pos+4]))
				pos += 4
			}
			if retCmn&attrCmnObjType != 0 {
				if pos+4 > len(rec) {
					continue
				}
				objType := binary.LittleEndian.Uint32(rec[pos : pos+4])
				switch objType {
				case vReg:
					e.IsReg = true
				case vDir:
					e.IsDir = true
				case vLnk:
					e.IsLink = true
				}
				pos += 4
			}
			if retCmn&attrCmnModTime != 0 {
				if pos+16 > len(rec) {
					continue
				}
				sec := int64(binary.LittleEndian.Uint64(rec[pos : pos+8]))
				nsec := int64(binary.LittleEndian.Uint64(rec[pos+8 : pos+16]))
				e.ModTime = time.Unix(sec, nsec)
				pos += 16
			}
			if retCmn&attrCmnFileID != 0 {
				if pos+8 > len(rec) {
					continue
				}
				e.Ino = binary.LittleEndian.Uint64(rec[pos : pos+8])
				pos += 8
			}
			if retFile&attrFileLinkCount != 0 {
				if pos+4 > len(rec) {
					continue
				}
				e.Nlink = binary.LittleEndian.Uint32(rec[pos : pos+4])
				pos += 4
			}
			hasAlloc := retFile&attrFileAllocSize != 0
			if hasAlloc {
				if pos+8 > len(rec) {
					continue
				}
				e.Alloc = int64(binary.LittleEndian.Uint64(rec[pos : pos+8]))
				pos += 8
			}
			if retFile&attrFileDataLength != 0 {
				if pos+8 > len(rec) {
					continue
				}
				e.Size = int64(binary.LittleEndian.Uint64(rec[pos : pos+8]))
				pos += 8
			}
			if !hasAlloc {
				e.Alloc = e.Size
			}

			if e.Name == "" || e.Name == "." || e.Name == ".." {
				continue
			}
			if e.Nlink == 0 {
				e.Nlink = 1
			}
			out = append(out, e)
		}
	}
}

func bulkReadDirFallback(dir string) ([]BulkEntry, error) {
	f, err := os.Open(dir)
	if err != nil {
		return nil, err
	}
	entries, rErr := f.ReadDir(-1)
	f.Close()
	if rErr != nil && len(entries) == 0 {
		return nil, rErr
	}
	out := make([]BulkEntry, 0, len(entries))
	for _, de := range entries {
		t := de.Type()
		e := BulkEntry{
			Name:   de.Name(),
			IsDir:  t.IsDir(),
			IsReg:  t.IsRegular(),
			IsLink: t&os.ModeSymlink != 0,
			Nlink:  1,
		}
		if e.IsReg {
			if info, ie := de.Info(); ie == nil {
				e.Size = info.Size()
				e.Alloc = e.Size
				e.ModTime = info.ModTime()
				if st, ok := info.Sys().(*syscall.Stat_t); ok {
					e.Alloc = st.Blocks * 512
					e.Dev = st.Dev
					e.Ino = st.Ino
					e.Nlink = uint32(st.Nlink)
				}
			}
		}
		out = append(out, e)
	}
	return out, nil
}

// FastDirSizeParallel measures a large directory tree using macOS getattrlistbulk(2)
// and fans out depth-0/depth-1 subdirectories across worker goroutines.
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
