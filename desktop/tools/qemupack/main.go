// Command qemupack makes the QEMU pack the lab installs without an
// administrator prompt: from an installed QEMU for Windows it takes only what
// the lab runs (qemu-system-x86_64 and qemu-img, the DLLs they load, and the
// x86 firmware), into a zip that is the same byte for byte each time it is
// made from the same QEMU.
//
//	go run ./tools/qemupack "C:\Program Files\qemu" qemu-win64.zip
//
// With "bundle" it makes the client's offline package instead: the files
// given, stored side by side without compressing them again.
//
//	go run ./tools/qemupack bundle ServerPanel-offline.zip ServerPanel.exe qemu-win64.zip
package main

import (
	"archive/zip"
	"compress/flate"
	"crypto/sha256"
	"debug/pe"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

var programs = []string{"qemu-system-x86_64.exe", "qemu-img.exe"}

// shareKeep are the files under share/ an x86_64 machine can need: SeaBIOS
// and its option ROMs, the VGA BIOSes, the x86 UEFI firmware and the keymaps.
func shareKeep(name string) bool {
	name = strings.ToLower(filepath.ToSlash(name))
	if strings.HasPrefix(name, "keymaps/") || strings.HasPrefix(name, "firmware/") {
		return !strings.Contains(name, "aarch64") && !strings.Contains(name, "arm") && !strings.Contains(name, "riscv") && !strings.Contains(name, "loongarch")
	}
	if strings.Contains(name, "/") {
		return false
	}
	for _, prefix := range []string{"bios", "vgabios", "efi-", "pxe-", "edk2-x86_64", "edk2-i386", "edk2-licenses"} {
		if strings.HasPrefix(name, prefix) {
			return true
		}
	}
	switch name {
	case "kvmvapic.bin", "linuxboot.bin", "linuxboot_dma.bin", "multiboot.bin", "multiboot_dma.bin", "pvh.bin", "qboot.rom":
		return true
	}
	return false
}

func main() {
	if len(os.Args) >= 4 && os.Args[1] == "bundle" {
		bundle(os.Args[2], os.Args[3:])
		return
	}
	if len(os.Args) != 3 {
		fmt.Fprintln(os.Stderr, "usage: qemupack <QEMU folder> <out.zip>")
		os.Exit(2)
	}
	root, out := os.Args[1], os.Args[2]
	files := map[string]bool{"COPYING": true, "COPYING.LIB": true, "VERSION": true}
	// The DLLs the programs load, and the ones those load, found in the folder.
	dlls := map[string]string{}
	entries, err := os.ReadDir(root)
	check(err)
	for _, entry := range entries {
		if strings.EqualFold(filepath.Ext(entry.Name()), ".dll") {
			dlls[strings.ToLower(entry.Name())] = entry.Name()
		}
	}
	queue := append([]string{}, programs...)
	for len(queue) > 0 {
		name := queue[0]
		queue = queue[1:]
		if files[name] {
			continue
		}
		files[name] = true
		binary, err := pe.Open(filepath.Join(root, name))
		check(err)
		// ImportedLibraries is empty for PE files; each symbol is "name:dll".
		symbols, err := binary.ImportedSymbols()
		check(err)
		binary.Close()
		for _, symbol := range symbols {
			_, imported, _ := strings.Cut(symbol, ":")
			if real, ok := dlls[strings.ToLower(imported)]; ok && !files[real] {
				queue = append(queue, real)
			}
		}
	}
	share := filepath.Join(root, "share")
	check(filepath.WalkDir(share, func(path string, entry os.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		rel, _ := filepath.Rel(share, path)
		if shareKeep(rel) {
			files[filepath.ToSlash(filepath.Join("share", rel))] = true
		}
		return nil
	}))
	names := make([]string, 0, len(files))
	for name := range files {
		if _, err := os.Stat(filepath.Join(root, name)); err == nil {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	target, err := os.Create(out)
	check(err)
	archive := zip.NewWriter(target)
	archive.RegisterCompressor(zip.Deflate, func(w io.Writer) (io.WriteCloser, error) { return flate.NewWriter(w, flate.BestCompression) })
	stamp := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	var total int64
	for _, name := range names {
		source, err := os.Open(filepath.Join(root, filepath.FromSlash(name)))
		check(err)
		writer, err := archive.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Deflate, Modified: stamp})
		check(err)
		written, err := io.Copy(writer, source)
		check(err)
		source.Close()
		total += written
	}
	check(archive.Close())
	check(target.Close())
	data, err := os.ReadFile(out)
	check(err)
	sum := sha256.Sum256(data)
	fmt.Printf("%d files, %d MB unpacked, %d MB packed\nsha256 %s\n", len(names), total>>20, len(data)>>20, hex.EncodeToString(sum[:]))
}

func check(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

// bundle stores files in a zip under their base names.
func bundle(out string, files []string) {
	target, err := os.Create(out)
	check(err)
	archive := zip.NewWriter(target)
	for _, path := range files {
		source, err := os.Open(path)
		check(err)
		info, err := source.Stat()
		check(err)
		writer, err := archive.CreateHeader(&zip.FileHeader{Name: filepath.Base(path), Method: zip.Store, Modified: info.ModTime()})
		check(err)
		_, err = io.Copy(writer, source)
		check(err)
		source.Close()
	}
	check(archive.Close())
	check(target.Close())
}
