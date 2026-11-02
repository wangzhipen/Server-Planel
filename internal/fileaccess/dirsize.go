package fileaccess

import (
	"io/fs"
	"strings"
	"time"
)

// A folder's size is counted on request, never with every listing: a big
// tree takes long, so the count stops after DirSizeTime or DirSizeEntries
// and says it is partial.
const (
	DirSizeTime    = 15 * time.Second
	DirSizeEntries = 500_000
)

// DirSize is what a size count found.
type DirSize struct {
	Size    int64 `json:"size"`
	Files   int64 `json:"files"`
	Partial bool  `json:"partial"`
	// Virtual marks a kernel file system that was not counted.
	Virtual bool `json:"virtual,omitempty"`
}

// DirSizeCounter adds up regular files as a walk reports them. Links are
// not followed and count as nothing; unreadable folders are skipped and
// make the result partial.
type DirSizeCounter struct {
	result   DirSize
	entries  int
	deadline time.Time
}

func NewDirSizeCounter(now time.Time) *DirSizeCounter {
	return &DirSizeCounter{deadline: now.Add(DirSizeTime)}
}

// Add takes one walked entry; it returns false once the count must stop.
func (c *DirSizeCounter) Add(info fs.FileInfo, err error, now time.Time) bool {
	c.entries++
	if err != nil {
		c.result.Partial = true
	} else if info != nil && info.Mode().IsRegular() {
		c.result.Size += info.Size()
		c.result.Files++
	}
	if c.entries >= DirSizeEntries || now.After(c.deadline) {
		c.result.Partial = true
		return false
	}
	return true
}

func (c *DirSizeCounter) Result() DirSize { return c.result }

// VirtualTree reports a Linux path under /proc, /sys or /dev: files there are
// made up by the kernel (/proc/kcore "is" the whole address space) and take no
// disk, so a size count skips them and a count of one of them says so.
func VirtualTree(name string) bool {
	for _, root := range []string{"/proc", "/sys", "/dev"} {
		if name == root || strings.HasPrefix(name, root+"/") {
			return true
		}
	}
	return false
}
