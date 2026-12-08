// Package fsx: file system helpers that differ per operating system.
package fsx

import (
	"os"
	"path/filepath"
	"strings"
)

// DiskInfo: size and free space of the file system in GB.
type DiskInfo struct {
	TotalGB float64 `json:"total_gb"`
	FreeGB  float64 `json:"free_gb"`
	UsedGB  float64 `json:"used_gb"`
}

const gb = 1024 * 1024 * 1024

func round2(f float64) float64 { return float64(int64(f*100+0.5)) / 100 }

// Disk: figures for the nearest existing folder on the way to path.
func Disk(path string) DiskInfo {
	p := path
	for p != "" {
		if _, err := os.Stat(p); err == nil {
			break
		}
		parent := filepath.Dir(p)
		if parent == p {
			break
		}
		p = parent
	}
	if p == "" {
		p = string(filepath.Separator)
	}
	total, free, err := diskUsage(p)
	if err != nil {
		return DiskInfo{}
	}
	return DiskInfo{round2(float64(total) / gb), round2(float64(free) / gb),
		round2(float64(total-free) / gb)}
}

// Real: path with symlinks resolved (as far as they exist), cleaned.
func Real(p string) string {
	p = filepath.Clean(p)
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return r
	}
	// non-existing rest: resolve the beginning, append the rest
	dir, base := filepath.Split(p)
	dir = filepath.Clean(dir)
	if dir == p || dir == "." {
		return p
	}
	return filepath.Join(Real(dir), base)
}

// Inside: is path inside root (or root itself)?
func Inside(path, root string) bool {
	p, r := Real(path), Real(root)
	if p == r {
		return true
	}
	return strings.HasPrefix(p, strings.TrimRight(r, string(filepath.Separator))+
		string(filepath.Separator))
}

// Nonempty: does the folder contain anything?
func Nonempty(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	names, _ := f.Readdirnames(1)
	return len(names) > 0
}

// DirBytes: size of all files below a folder.
func DirBytes(path string) int64 {
	var total int64
	_ = filepath.WalkDir(path, func(_ string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if fi, err := d.Info(); err == nil && fi.Mode().IsRegular() {
			total += fi.Size()
		}
		return nil
	})
	return total
}

// Root: an entry at the top of the folder selection on a desktop.
type Root struct {
	Name string `json:"name"`
	Path string `json:"path"`
}
