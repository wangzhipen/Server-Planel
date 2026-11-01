// Command packui packs the built interface into the zip the program embeds.
//
//	packui <dist-dir> <app.zip>
package main

import (
	"archive/zip"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

func main() {
	if len(os.Args) != 3 {
		fmt.Fprintln(os.Stderr, "usage: packui <dist-dir> <app.zip>")
		os.Exit(2)
	}
	if err := pack(os.Args[1], os.Args[2]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func pack(dist, output string) error {
	if _, err := os.Stat(filepath.Join(dist, "desktop.html")); err != nil {
		return fmt.Errorf("%s holds no built interface: %w", dist, err)
	}
	temporary := output + ".tmp"
	file, err := os.Create(temporary)
	if err != nil {
		return err
	}
	archive := zip.NewWriter(file)
	walkErr := filepath.WalkDir(dist, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		relative, err := filepath.Rel(dist, path)
		if err != nil {
			return err
		}
		// Source maps would only grow the program.
		if strings.HasSuffix(relative, ".map") {
			return nil
		}
		// No timestamps, so one source tree always packs to the same bytes.
		writer, err := archive.CreateHeader(&zip.FileHeader{Name: filepath.ToSlash(relative), Method: zip.Deflate})
		if err != nil {
			return err
		}
		source, err := os.Open(path)
		if err != nil {
			return err
		}
		defer source.Close()
		_, err = io.Copy(writer, source)
		return err
	})
	if closeErr := archive.Close(); walkErr == nil {
		walkErr = closeErr
	}
	if closeErr := file.Close(); walkErr == nil {
		walkErr = closeErr
	}
	if walkErr != nil {
		_ = os.Remove(temporary)
		return walkErr
	}
	return os.Rename(temporary, output)
}
