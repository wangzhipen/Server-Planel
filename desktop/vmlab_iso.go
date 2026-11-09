//go:build windows

package main

import (
	"encoding/binary"
	"errors"
	"sort"
	"strings"
	"time"
)

// A lab machine reads its first-boot settings (cloud-init's NoCloud source)
// from a small ISO 9660 disk labelled "cidata", attached as a virtio disk
// (the minimal images have no CD-ROM driver) and left attached, so they are
// there on every boot without the client running. The image is plain
// ISO 9660: Linux shows "USER-DATA.;1" as "user-data", which is all cloud-init
// needs, and no outside tool is involved.

const isoSector = 2048

// seedISO builds a single-directory ISO 9660 image holding files.
func seedISO(volume string, files map[string][]byte, now time.Time) ([]byte, error) {
	names := make([]string, 0, len(files))
	for name := range files {
		if name == "" || len(name) > 28 || strings.ContainsAny(name, "/\\;") {
			return nil, errors.New("seed file names must be short plain names")
		}
		names = append(names, name)
	}
	sort.Strings(names)
	if len(volume) == 0 || len(volume) > 32 {
		return nil, errors.New("seed volume name must be 1 to 32 characters")
	}

	const (
		pvdSector   = 16
		termSector  = 17
		lPathSector = 18
		mPathSector = 19
		rootSector  = 20
	)
	// Lay the files out after the root directory.
	next := uint32(rootSector + 1)
	extents := map[string]uint32{}
	for _, name := range names {
		extents[name] = next
		next += uint32((len(files[name]) + isoSector - 1) / isoSector)
		if len(files[name]) == 0 {
			next++
		}
	}
	total := next
	image := make([]byte, int(total)*isoSector)

	stamp := isoDirDate(now)
	record := func(extent, size uint32, flags byte, name []byte) []byte {
		length := 33 + len(name)
		if length%2 == 1 {
			length++
		}
		out := make([]byte, length)
		out[0] = byte(length)
		bothEndian32(out[2:], extent)
		bothEndian32(out[10:], size)
		copy(out[18:25], stamp)
		out[25] = flags
		bothEndian16(out[28:], 1)
		out[32] = byte(len(name))
		copy(out[33:], name)
		return out
	}

	// Root directory: ".", "..", then the files.
	root := image[rootSector*isoSector : (rootSector+1)*isoSector]
	offset := 0
	for _, entry := range [][]byte{
		record(rootSector, isoSector, 2, []byte{0}),
		record(rootSector, isoSector, 2, []byte{1}),
	} {
		offset += copy(root[offset:], entry)
	}
	for _, name := range names {
		entry := record(extents[name], uint32(len(files[name])), 0, []byte(strings.ToUpper(name)+".;1"))
		if offset+len(entry) > isoSector {
			return nil, errors.New("too many seed files")
		}
		offset += copy(root[offset:], entry)
		copy(image[int(extents[name])*isoSector:], files[name])
	}

	// Path tables: the root alone.
	pathEntry := func(bigEndian bool) []byte {
		out := make([]byte, 10)
		out[0] = 1
		if bigEndian {
			binary.BigEndian.PutUint32(out[2:], rootSector)
			binary.BigEndian.PutUint16(out[6:], 1)
		} else {
			binary.LittleEndian.PutUint32(out[2:], rootSector)
			binary.LittleEndian.PutUint16(out[6:], 1)
		}
		return out
	}
	copy(image[lPathSector*isoSector:], pathEntry(false))
	copy(image[mPathSector*isoSector:], pathEntry(true))

	// Primary volume descriptor.
	pvd := image[pvdSector*isoSector : (pvdSector+1)*isoSector]
	pvd[0] = 1
	copy(pvd[1:6], "CD001")
	pvd[6] = 1
	padded(pvd[8:40], "")
	padded(pvd[40:72], volume)
	bothEndian32(pvd[80:], total)
	bothEndian16(pvd[120:], 1)
	bothEndian16(pvd[124:], 1)
	bothEndian16(pvd[128:], isoSector)
	bothEndian32(pvd[132:], 10)
	binary.LittleEndian.PutUint32(pvd[140:], lPathSector)
	binary.BigEndian.PutUint32(pvd[148:], mPathSector)
	copy(pvd[156:190], record(rootSector, isoSector, 2, []byte{0}))
	for _, field := range [][2]int{{190, 318}, {318, 446}, {446, 574}, {574, 702}, {702, 739}, {739, 776}, {776, 813}} {
		padded(pvd[field[0]:field[1]], "")
	}
	padded(pvd[574:702], "SERVER PANEL")
	long := isoVolumeDate(now)
	copy(pvd[813:830], long)
	copy(pvd[830:847], long)
	copy(pvd[847:864], isoVolumeDate(time.Time{}))
	copy(pvd[864:881], long)
	pvd[881] = 1

	// Set terminator.
	term := image[termSector*isoSector:]
	term[0] = 255
	copy(term[1:6], "CD001")
	term[6] = 1
	return image, nil
}

func bothEndian16(out []byte, value uint16) {
	binary.LittleEndian.PutUint16(out[0:], value)
	binary.BigEndian.PutUint16(out[2:], value)
}

func bothEndian32(out []byte, value uint32) {
	binary.LittleEndian.PutUint32(out[0:], value)
	binary.BigEndian.PutUint32(out[4:], value)
}

func padded(out []byte, value string) {
	for index := range out {
		out[index] = ' '
	}
	copy(out, value)
}

func isoDirDate(now time.Time) []byte {
	now = now.UTC()
	return []byte{byte(now.Year() - 1900), byte(now.Month()), byte(now.Day()), byte(now.Hour()), byte(now.Minute()), byte(now.Second()), 0}
}

func isoVolumeDate(now time.Time) []byte {
	out := make([]byte, 17)
	if now.IsZero() {
		copy(out, "0000000000000000")
		return out
	}
	copy(out, now.UTC().Format("20060102150405")+"00")
	return out
}
