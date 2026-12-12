package analyzer

import (
	"math"
	"path/filepath"
	"sort"
	"strings"
)

const (
	// FullDiskRootPath identifies the virtual root node produced by ScanFullDisk.
	FullDiskRootPath = "disk://root"
	// SystemDataPath identifies the read-only synthetic APFS/OS system data node.
	SystemDataPath = "disk://system"
	// FreeSpacePath identifies the read-only synthetic available disk space tile.
	FreeSpacePath = "disk://free"
)

// Category classifies a disk node for consistent Treemap color coding.
type Category int

const (
	CatLibrary Category = iota
	CatDev
	CatApp
	CatMedia
	CatSystem
	CatFree
)

// ClassifyNode determines the color category of a disk tree node from its path and name.
func ClassifyNode(path, name string, readOnly bool) Category {
	if path == FreeSpacePath {
		return CatFree
	}
	if readOnly || path == SystemDataPath {
		return CatSystem
	}
	lowPath := strings.ToLower(filepath.ToSlash(path))
	lowName := strings.ToLower(name)

	if strings.HasSuffix(lowName, ".app") ||
		lowPath == "/applications" || strings.HasPrefix(lowPath, "/applications/") ||
		strings.Contains(lowPath, "/applications/") ||
		strings.Contains(lowPath, "program files") {
		return CatApp
	}

	if strings.Contains(lowPath, "/library/developer") ||
		strings.Contains(lowPath, "/workspace") ||
		strings.Contains(lowPath, "/projects") ||
		strings.Contains(lowPath, "/code") ||
		strings.Contains(lowPath, "/dev") ||
		strings.Contains(lowPath, "/homebrew") ||
		strings.HasPrefix(lowPath, "/opt/") ||
		strings.HasPrefix(lowPath, "/usr/local") ||
		strings.Contains(lowPath, "/.ollama") ||
		strings.Contains(lowPath, "/.cargo") ||
		strings.Contains(lowPath, "/.rustup") ||
		strings.Contains(lowPath, "/.npm") ||
		strings.Contains(lowPath, "/.nvm") ||
		strings.Contains(lowPath, "/.docker") ||
		strings.Contains(lowPath, "/go/") ||
		lowName == "go" || lowName == "workspace" || lowName == "node_modules" || lowName == "target" || lowName == ".git" || lowName == ".venv" || lowName == "developer" {
		return CatDev
	}

	if strings.Contains(lowPath, "/downloads") ||
		strings.Contains(lowPath, "/movies") ||
		strings.Contains(lowPath, "/music") ||
		strings.Contains(lowPath, "/pictures") ||
		strings.Contains(lowPath, "/desktop") ||
		strings.Contains(lowPath, "/documents") ||
		lowName == "downloads" || lowName == "movies" || lowName == "music" || lowName == "pictures" || lowName == "desktop" || lowName == "documents" {
		return CatMedia
	}

	if strings.HasPrefix(lowPath, "/system") || strings.HasPrefix(lowPath, "/private") {
		return CatSystem
	}

	return CatLibrary
}

// TreemapInput is a weighted item passed into the Squarified Treemap layout algorithm.
type TreemapInput struct {
	Index int
	Value float64
}

// TreemapRect is a normalized [0..100] percentage rectangle produced by LayoutTreemap.
type TreemapRect struct {
	Index int
	X     float32
	Y     float32
	W     float32
	H     float32
}

// LayoutTreemap computes a classic Bruls-Huizing-van Wijk Squarified Treemap layout
// inside a canvas with aspect ratio (aspectW : aspectH), returning percentage rects in [0..100].
func LayoutTreemap(items []TreemapInput, aspectW, aspectH float64) []TreemapRect {
	if len(items) == 0 || aspectW <= 0 || aspectH <= 0 {
		return nil
	}
	var valid []TreemapInput
	var total float64
	for _, it := range items {
		if it.Value > 0 {
			valid = append(valid, it)
			total += it.Value
		}
	}
	if len(valid) == 0 || total <= 0 {
		return nil
	}

	totalArea := aspectW * aspectH
	areas := make([]float64, len(valid))
	for i, it := range valid {
		areas[i] = (it.Value / total) * totalArea
	}

	type pxRect struct {
		idx        int
		x, y, w, h float64
	}
	outPx := make([]pxRect, 0, len(valid))

	rx, ry, rw, rh := 0.0, 0.0, aspectW, aspectH

	worstRatio := func(row []float64, side float64) float64 {
		if len(row) == 0 || side <= 0 {
			return math.Inf(1)
		}
		sum := 0.0
		mn, mx := row[0], row[0]
		for _, a := range row {
			sum += a
			if a < mn {
				mn = a
			}
			if a > mx {
				mx = a
			}
		}
		if mn <= 0 || sum <= 0 {
			return math.Inf(1)
		}
		s2 := side * side
		sum2 := sum * sum
		return math.Max((s2*mx)/sum2, sum2/(s2*mn))
	}

	placeRow := func(rowIdx []int, rowAreas []float64) {
		sum := 0.0
		for _, a := range rowAreas {
			sum += a
		}
		if sum <= 0 || rw <= 0 || rh <= 0 {
			return
		}
		if rw >= rh {
			colW := sum / rh
			cy := ry
			for i, a := range rowAreas {
				cellH := a / colW
				outPx = append(outPx, pxRect{idx: rowIdx[i], x: rx, y: cy, w: colW, h: cellH})
				cy += cellH
			}
			rx += colW
			rw -= colW
		} else {
			rowH := sum / rw
			cx := rx
			for i, a := range rowAreas {
				cellW := a / rowH
				outPx = append(outPx, pxRect{idx: rowIdx[i], x: cx, y: ry, w: cellW, h: rowH})
				cx += cellW
			}
			ry += rowH
			rh -= rowH
		}
	}

	var curIdx []int
	var curAreas []float64
	for i := range valid {
		a := areas[i]
		side := math.Min(rw, rh)
		if len(curAreas) == 0 {
			curIdx = append(curIdx, valid[i].Index)
			curAreas = append(curAreas, a)
			continue
		}
		curWorst := worstRatio(curAreas, side)
		nextAreas := append(curAreas, a)
		nextWorst := worstRatio(nextAreas, side)
		if nextWorst <= curWorst {
			curIdx = append(curIdx, valid[i].Index)
			curAreas = nextAreas
		} else {
			placeRow(curIdx, curAreas)
			curIdx = []int{valid[i].Index}
			curAreas = []float64{a}
		}
	}
	if len(curAreas) > 0 {
		placeRow(curIdx, curAreas)
	}

	res := make([]TreemapRect, len(outPx))
	for i, r := range outPx {
		res[i] = TreemapRect{
			Index: r.idx,
			X:     float32(r.x / aspectW * 100),
			Y:     float32(r.y / aspectH * 100),
			W:     float32(r.w / aspectW * 100),
			H:     float32(r.h / aspectH * 100),
		}
	}
	return res
}

// NodeTrail returns the ordered ancestor chain from root down to target (inclusive).
func NodeTrail(root *Node, target string) []*Node {
	if root == nil {
		return nil
	}
	if root.Path == target || filepath.Clean(root.Path) == filepath.Clean(target) {
		return []*Node{root}
	}
	for _, ch := range root.Children {
		if sub := NodeTrail(ch, target); len(sub) > 0 {
			return append([]*Node{root}, sub...)
		}
	}
	return nil
}

// PruneNode drops target from the cached tree after it was deleted on disk, so the
// view can update in place instead of rescanning. The removed size is subtracted from
// every ancestor and their children are re-sorted by size.
//
// When target itself is not cached (a file below the drill-down depth, e.g. one picked
// from the large-file list), fallbackBytes is subtracted from its deepest cached
// ancestor chain instead. It returns the bytes and file count taken off the tree.
func PruneNode(root *Node, target string, fallbackBytes int64) (bytes, files int64) {
	if root == nil || target == "" || target == root.Path {
		return 0, 0
	}
	trail := NodeTrail(root, target)
	if len(trail) >= 2 {
		node := trail[len(trail)-1]
		parent := trail[len(trail)-2]
		for i, ch := range parent.Children {
			if ch == node {
				parent.Children = append(parent.Children[:i:i], parent.Children[i+1:]...)
				break
			}
		}
		bytes, files = node.Bytes, node.Files
		if !node.IsDir && files == 0 {
			files = 1
		}
		shrinkTrail(trail[:len(trail)-1], bytes, files)
		return bytes, files
	}

	if fallbackBytes <= 0 {
		return 0, 0
	}
	for dir := filepath.Dir(target); ; dir = filepath.Dir(dir) {
		if anc := NodeTrail(root, dir); len(anc) >= 1 {
			shrinkTrail(anc, fallbackBytes, 1)
			return fallbackBytes, 1
		}
		if parent := filepath.Dir(dir); parent == dir {
			return 0, 0
		}
	}
}

func shrinkTrail(trail []*Node, bytes, files int64) {
	for _, n := range trail {
		n.Bytes = max(0, n.Bytes-bytes)
		n.Files = max(0, n.Files-files)
	}
	for _, n := range trail {
		sort.SliceStable(n.Children, func(i, j int) bool {
			return n.Children[i].Bytes > n.Children[j].Bytes
		})
	}
}

// PruneLargeFiles removes entries at or below any of the deleted paths.
func PruneLargeFiles(files []LargeFile, deleted []string) []LargeFile {
	out := files[:0:0]
	for _, lf := range files {
		gone := false
		for _, d := range deleted {
			if lf.Path == d || strings.HasPrefix(lf.Path, d+string(filepath.Separator)) {
				gone = true
				break
			}
		}
		if !gone {
			out = append(out, lf)
		}
	}
	return out
}
