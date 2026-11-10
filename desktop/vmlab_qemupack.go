//go:build windows

package main

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

// The QEMU pack is the part of QEMU for Windows the lab runs (made by
// tools/qemupack), published by the panel next to the client as
// /desktop/qemu-win64.zip. It unpacks into the client's own folder, so it
// needs no administrator prompt, and its checksum is fixed here, so a panel
// can only hand out this exact pack. A copy beside ServerPanel.exe (the offline
// package) is used without downloading. When neither is there the lab falls
// back to the official QEMU installer.
const (
	qemuPackName    = "qemu-win64.zip"
	qemuPackVersion = "11.1.0"
	qemuPackSHA256  = "d52b808873f3b02f0c7a0de2ea0cbe2dee108247758ed6a8a5bd0d29b7cc47d3"
	qemuPackSizeMB  = 52
	qemuPackLimit   = 400 << 20 // unpacked; the pack is about 140 MB
)

// labFetchCookie, in a download's context, is a cookie its requests carry:
// the client's own gateway takes its session cookie before passing a request
// on to the panel.
type labFetchCookie struct{}

// labQEMUDir is where the pack is unpacked.
func labQEMUDir() string { return filepath.Join(dataDir(), "qemu") }

// localQEMUPack is a pack beside the program with the right checksum.
func localQEMUPack() string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	path := filepath.Join(filepath.Dir(exe), qemuPackName)
	if sum, err := fileSHA256(path); err == nil && sum == qemuPackSHA256 {
		return path
	}
	return ""
}

func fileSHA256(path string) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer file.Close()
	hash := sha256.New()
	if _, err := io.Copy(hash, file); err != nil {
		return "", err
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

// installQEMUPack puts the pack in place from the copy beside the program or
// from the panel, through the client's gateway.
func (l *Lab) installQEMUPack(ctx context.Context, job *labJob, gateway *Gateway) error {
	pack := localQEMUPack()
	if pack == "" {
		if gateway == nil || gateway.origin == "" {
			return errors.New("not connected to a panel")
		}
		ctx = context.WithValue(ctx, labFetchCookie{}, &http.Cookie{Name: gateway.cookieName, Value: gateway.secret})
		cache := filepath.Join(l.root, "cache")
		if err := os.MkdirAll(cache, 0o700); err != nil {
			return err
		}
		pack = filepath.Join(cache, qemuPackName)
		source := strings.TrimRight(gateway.origin, "/") + "/desktop/" + qemuPackName
		if err := fetchVerified(ctx, []string{source}, sameSum(qemuPackSHA256), pack, func(done, total int64, _ string) {
			if total > 0 {
				l.report(job, 0.85*float64(done)/float64(total), fmt.Sprintf("Downloading QEMU (%d / %d MB)", done>>20, total>>20))
			}
		}); err != nil {
			return err
		}
		defer os.Remove(pack)
	}
	l.report(job, 0.88, "Unpacking QEMU")
	return unpackQEMU(pack, labQEMUDir())
}

// unpackQEMU unpacks into a fresh folder beside target and then swaps it in,
// so a half-unpacked QEMU is never used.
func unpackQEMU(pack, target string) error {
	archive, err := zip.OpenReader(pack)
	if err != nil {
		return err
	}
	defer archive.Close()
	fresh := target + ".new"
	_ = os.RemoveAll(fresh)
	if err := os.MkdirAll(fresh, 0o755); err != nil {
		return err
	}
	var total int64
	for _, entry := range archive.File {
		name := filepath.FromSlash(entry.Name)
		if entry.FileInfo().IsDir() {
			continue
		}
		if !filepath.IsLocal(name) {
			_ = os.RemoveAll(fresh)
			return fmt.Errorf("the QEMU pack has an unsafe path: %s", entry.Name)
		}
		total += int64(entry.UncompressedSize64)
		if total > qemuPackLimit {
			_ = os.RemoveAll(fresh)
			return errors.New("the QEMU pack is larger than expected")
		}
		if err := unpackFile(entry, filepath.Join(fresh, name)); err != nil {
			_ = os.RemoveAll(fresh)
			return err
		}
	}
	if _, err := os.Stat(filepath.Join(fresh, "qemu-system-x86_64.exe")); err != nil {
		_ = os.RemoveAll(fresh)
		return errors.New("the QEMU pack has no qemu-system-x86_64.exe")
	}
	old := target + ".old"
	_ = os.RemoveAll(old)
	if _, err := os.Stat(target); err == nil {
		if err := os.Rename(target, old); err != nil {
			_ = os.RemoveAll(fresh)
			return fmt.Errorf("QEMU in %s is in use; stop the machines and try again", target)
		}
	}
	if err := os.Rename(fresh, target); err != nil {
		_ = os.Rename(old, target)
		return err
	}
	_ = os.RemoveAll(old)
	return nil
}

func unpackFile(entry *zip.File, path string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	source, err := entry.Open()
	if err != nil {
		return err
	}
	defer source.Close()
	target, err := os.Create(path)
	if err != nil {
		return err
	}
	if _, err := io.Copy(target, io.LimitReader(source, qemuPackLimit)); err != nil {
		target.Close()
		return err
	}
	return target.Close()
}

// localQEMUPackPresent is a cheap localQEMUPack for the state: the file is
// there (its checksum is checked when it is used).
func localQEMUPackPresent() bool {
	exe, err := os.Executable()
	if err != nil {
		return false
	}
	_, err = os.Stat(filepath.Join(filepath.Dir(exe), qemuPackName))
	return err == nil
}
