//go:build windows

package main

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Images can come from elsewhere on this computer: a copy downloaded with a
// browser or another tool is found in the usual places (or named by the
// person) and imported instead of downloaded again. Mirrors can lag the
// project by a build, so a file is checked against the checksum list of the
// place it came from as well as the project's own.

// labImageMinBytes is less than any real image; anything smaller is an error
// page or a broken download saved under the image's name.
const labImageMinBytes = 32 << 20

func sameSum(sum string) func(string) string {
	return func(string) string { return sum }
}

// imageFileValid says whether path looks like a disk image: big enough and a
// qcow2 file (every image in the catalog is one).
func imageFileValid(path string) bool {
	file, err := os.Open(path)
	if err != nil {
		return false
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() < labImageMinBytes {
		return false
	}
	magic := make([]byte, 4)
	if _, err := io.ReadFull(file, magic); err != nil {
		return false
	}
	return bytes.Equal(magic, []byte("QFI\xfb"))
}

// sumsURL is the checksum list published next to source, under the name the
// project uses for its own.
func sumsURL(source string, image labImage) string {
	if len(image.Sums) == 0 {
		return ""
	}
	return source[:strings.LastIndex(source, "/")+1] + path.Base(image.Sums[0])
}

// sourceSums is the checksum each source should match: the list that source
// publishes when it has one, else the project's. A mirror's list is trusted
// as far as its files are: both come from the same server over HTTPS. The
// project's list and the mirrors' are read at once, so a slow project site
// abroad no longer holds up a download from a mirror (B3, 2026-11-28).
func sourceSums(ctx context.Context, image labImage) (map[string]string, error) {
	var official string
	var officialErr error
	own := map[string]string{}
	var mu sync.Mutex
	var wait sync.WaitGroup
	wait.Add(1)
	go func() {
		defer wait.Done()
		probe, cancel := context.WithTimeout(ctx, 25*time.Second)
		defer cancel()
		official, officialErr = publishedSum(probe, image)
	}()
	for _, source := range image.Sources {
		url := sumsURL(source, image)
		if url == "" || strings.EqualFold(url, image.Sums[0]) {
			continue
		}
		wait.Add(1)
		go func(source, url string) {
			defer wait.Done()
			probe, cancel := context.WithTimeout(ctx, 15*time.Second)
			defer cancel()
			if list, err := fetchText(probe, url); err == nil {
				if sum, ok := checksumFor(list, image.File); ok {
					mu.Lock()
					own[source] = sum
					mu.Unlock()
				}
			}
		}(source, url)
	}
	wait.Wait()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	sums := map[string]string{}
	for _, source := range image.Sources {
		if sum := own[source]; sum != "" {
			sums[source] = sum
		} else if official != "" {
			sums[source] = official
		}
	}
	if len(sums) == 0 {
		if officialErr != nil {
			return nil, officialErr
		}
		return nil, errors.New("no source publishes a checksum for " + image.File)
	}
	return sums, nil
}

// localImageDirs are where a downloaded image is likely to be.
func (l *Lab) localImageDirs() []string {
	var dirs []string
	if home, err := os.UserHomeDir(); err == nil {
		dirs = append(dirs, filepath.Join(home, "Downloads"), filepath.Join(home, "Desktop"))
	}
	dirs = append(dirs, l.root, l.storage())
	for _, drive := range fixedDrives() {
		dirs = append(dirs, drive.Root)
	}
	return dirs
}

// findImageFile is a copy of image under its published file name in one of
// dirs, or "".
func findImageFile(image labImage, dirs []string) string {
	for _, dir := range dirs {
		candidate := filepath.Join(dir, image.File)
		if imageFileValid(candidate) {
			return candidate
		}
	}
	return ""
}

// importImage brings in a copy of image from source: a file, or a folder
// holding one under its published name. It is checked against the published
// checksums; a file that matches none (an older build, typically) is taken
// only if qemu-img finds it whole. On the same drive the lab links to the
// file instead of copying it, which costs no space; the original stays.
func (l *Lab) importImage(id, source string) (*labJob, error) {
	image, ok := labImageByID(id)
	if !ok {
		return nil, errors.New("unknown image")
	}
	source = filepath.Clean(strings.Trim(strings.TrimSpace(source), `"`))
	if !filepath.IsAbs(source) {
		return nil, errors.New("enter the full path of the file or its folder, like D:\\Downloads")
	}
	if info, err := os.Stat(source); err == nil && info.IsDir() {
		source = filepath.Join(source, image.File)
	}
	if _, err := os.Stat(source); err != nil {
		return nil, fmt.Errorf("no %s there", image.File)
	}
	if !imageFileValid(source) {
		return nil, errors.New("that file is not a disk image, or its download did not finish")
	}
	target := l.imagePath(image)
	if imageFileValid(target) {
		return nil, errors.New("this image is already in the lab")
	}
	return l.startJob("image", "image:"+id, "Importing "+image.Name, func(ctx context.Context, job *labJob) error {
		return l.importFrom(ctx, job, image, source, target, 0, 1, false)
	})
}

// importFrom checks source against the published checksums (or, failing
// that, with qemu-img when requireChecksum is false) and puts it in the lab as
// image's file, reporting progress between from and to. Auto-discovery from
// Downloads/drives passes requireChecksum=true so untrusted files are rejected.
func (l *Lab) importFrom(ctx context.Context, job *labJob, image labImage, source, target string, from, to float64, requireChecksum bool) error {
	at := func(part float64) float64 { return from + (to-from)*part }
	l.report(job, at(0.02), "Reading the published checksum of "+image.Name)
	accepted := map[string]bool{}
	if sums, err := sourceSums(ctx, image); err == nil {
		for _, sum := range sums {
			accepted[sum] = true
		}
	}
	kind := "" // a sha256 unless the lists say otherwise
	for sum := range accepted {
		kind = sum
	}
	got, err := hashImage(ctx, source, kind, func(done, total int64) {
		l.report(job, at(0.05+0.55*float64(done)/float64(total)), fmt.Sprintf("Checking %s (%d / %d MB)", filepath.Base(source), done>>20, total>>20))
	})
	if err != nil {
		return err
	}
	if !accepted[got] {
		if requireChecksum {
			return fmt.Errorf("local image %s does not match any published checksum", filepath.Base(source))
		}
		l.report(job, at(0.6), "The checksum is not in the published lists; checking the file with qemu-img")
		if err := l.checkImageWhole(ctx, source); err != nil {
			return fmt.Errorf("the file matches no published checksum and is not whole: %w", err)
		}
		logf("vmlab: imported %s from %s without a published checksum (sha %s)", image.ID, source, got)
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
		return err
	}
	partial := target + ".part"
	_ = os.Remove(partial)
	if err := os.Link(source, partial); err != nil {
		info, _ := os.Stat(source)
		var copied int64
		if err := copyLabFile(ctx, source, partial, func(count int64) {
			copied += count
			l.report(job, at(0.65+0.35*float64(copied)/float64(info.Size())), fmt.Sprintf("Copying %s (%d / %d MB)", image.Name, copied>>20, info.Size()>>20))
		}); err != nil {
			_ = os.Remove(partial)
			return err
		}
	}
	return os.Rename(partial, target)
}

// hashImage is the hex digest of path, of the kind sum is (sha256 if empty).
func hashImage(ctx context.Context, path, sum string, progress func(done, total int64)) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return "", err
	}
	if sum == "" {
		sum = strings.Repeat("0", 64)
	}
	digest := digestFor(sum)
	buffer := make([]byte, 4<<20)
	var done int64
	for {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		count, readErr := file.Read(buffer)
		digest.Write(buffer[:count])
		done += int64(count)
		progress(done, info.Size())
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			return "", readErr
		}
	}
	return hex.EncodeToString(digest.Sum(nil)), nil
}

// checkImageWhole asks qemu-img whether a qcow2 file is consistent; a
// download cut short leaves tables pointing past its end.
func (l *Lab) checkImageWhole(ctx context.Context, path string) error {
	engine := l.refreshEngine(false)
	if !engine.Found {
		return errors.New("QEMU is needed to check it")
	}
	command := exec.CommandContext(ctx, qemuImgFor(engine.Path), "check", "-f", "qcow2", path)
	command.SysProcAttr = hiddenProcess()
	if output, err := command.CombinedOutput(); err != nil {
		return errors.New(clip(strings.TrimSpace(string(output)), 300))
	}
	return nil
}
