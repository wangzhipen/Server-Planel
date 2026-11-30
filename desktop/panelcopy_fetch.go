//go:build windows

package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Fetching a bundle for panelcopy.go: what came through a line that broke
// stays on the disk, and the next attempt goes on from there.

const (
	copyTries = 4 // without getting any further
	// copyStall is how long a download may bring nothing: a connection a
	// sleep or another network killed never says so.
	copyStall = 90 * time.Second
	// The encrypted format's header, and one whole chunk with length and tag.
	copyHeaderSize = 6 + 16 + 8
	copySealed     = 4 + copyChunk + 16
)

// newestBundle is the newest one with a name of this kind (it has the time).
func newestBundle(list []copyBundle, names *regexp.Regexp) copyBundle {
	newest := copyBundle{}
	for _, bundle := range list {
		if bundle.Name > newest.Name && names.MatchString(bundle.Name+".enc") {
			newest = bundle
		}
	}
	return newest
}

// downloadFiles keeps the panel's recordings and stored backups too. They
// are one weekly bundle with everything, so the newest replaces the others.
func (c *panelCopies) downloadFiles(ctx context.Context, gateway *Gateway, dir string, newest copyBundle, code string) error {
	if newest.Name == "" {
		return nil // an older panel, or nothing to keep
	}
	state := c.read(gateway.panel.ID)
	if _, err := os.Stat(filepath.Join(dir, newest.Name+".enc")); err == nil && state.FilesName == newest.Name {
		return nil
	}
	if err := c.fetch(ctx, gateway, dir, newest, state.ID, code); err != nil {
		return fmt.Errorf("recordings and stored backups: %w", err)
	}
	for _, file := range filesNamed(dir, copyDataName) {
		if file.Name() != newest.Name+".enc" {
			_ = os.Remove(filepath.Join(dir, file.Name()))
		}
	}
	logf("copies: stored %s of %s", newest.Name, gateway.panel.ID)
	return c.change(gateway.panel.ID, func(s *copyState) {
		s.FilesName, s.FilesSHA256, s.FilesAt = newest.Name, newest.SHA256, c.now()
		damaged := []string{}
		for _, name := range s.Damaged {
			if !copyDataName.MatchString(name) {
				damaged = append(damaged, name)
			}
		}
		s.Damaged = damaged
	})
}

// copyBroken is a download that stopped part of the way.
type copyBroken struct{ err error }

func (e *copyBroken) Error() string { return "download-stopped" }

// fetch downloads one bundle and stores it once it is proven whole.
func (c *panelCopies) fetch(ctx context.Context, gateway *Gateway, dir string, bundle copyBundle, id, code string) error {
	target := filepath.Join(dir, bundle.Name+".enc")
	partial := target + ".partial"
	kind := copyFileName
	if !kind.MatchString(bundle.Name + ".enc") {
		kind = copyDataName
	}
	// What is left of an older bundle is of no use any more.
	if entries, err := os.ReadDir(dir); err == nil {
		for _, entry := range entries {
			if name, ok := strings.CutSuffix(entry.Name(), ".partial"); ok && name != bundle.Name+".enc" && kind.MatchString(name) {
				_ = os.Remove(filepath.Join(dir, entry.Name()))
			}
		}
	}
	if free := diskFreeMB(dir); free < (bundle.Size-partialSize(partial))>>20+1024 {
		return errors.New("disk-full")
	}
	c.progress(gateway.panel.ID, 0, bundle.Size)
	defer c.progress(gateway.panel.ID, 0, 0)
	for try := 1; ; try++ {
		_, before := partialChunks(partial, bundle.Size)
		err := c.fetchRest(ctx, gateway, partial, bundle, id, code)
		if err == nil {
			break
		}
		var broken *copyBroken
		if !errors.As(err, &broken) {
			return err
		}
		logf("copies: %s stopped at %d of %d bytes: %v", bundle.Name, partialSize(partial), bundle.Size, broken.err)
		// A line that gets further is worth going on with.
		if _, after := partialChunks(partial, bundle.Size); after > before {
			try = 0
		}
		if try >= copyTries {
			return err
		}
		select {
		case <-ctx.Done():
			return err
		case <-time.After(c.pause):
		}
	}
	// What is on the disk now, not what came over the network.
	sum, err := verifyCopy(partial, code)
	if err == nil && sum != bundle.SHA256 {
		err = errors.New("the copy is not the backup the panel lists")
	}
	if err != nil {
		_ = os.Remove(partial)
		return err
	}
	return os.Rename(partial, target)
}

// fetchRest asks for what is missing of the partial file.
func (c *panelCopies) fetchRest(ctx context.Context, gateway *Gateway, partial string, bundle copyBundle, id, code string) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	ask := map[string]any{"id": id, "name": bundle.Name, "code": code}
	header, chunks := partialChunks(partial, bundle.Size)
	if chunks > 0 && bundle.SHA256 != "" {
		ask["sha256"], ask["header"], ask["chunks"] = bundle.SHA256, header, chunks
	}
	stalled := time.AfterFunc(copyStall, cancel)
	defer stalled.Stop()
	response, err := panelDirect(ctx, gateway, http.MethodPost, copiesAPI+"/copies/download", ask)
	if err != nil {
		var refusal *copyRefusal
		if errors.As(err, &refusal) && refusal.status < 500 {
			return err
		}
		return &copyBroken{err}
	}
	defer response.Body.Close()
	// An older panel sends the whole bundle again, under another key.
	have := int64(0)
	if chunks > 0 && response.Header.Get("X-Panel-Backup-Resume") == strconv.FormatInt(chunks, 10) {
		have = copyHeaderSize + chunks*copySealed
	}
	out, err := os.OpenFile(partial, os.O_WRONLY|os.O_CREATE, 0o600)
	if err != nil {
		return fmt.Errorf("the folder cannot be used: %w", err)
	}
	if err = out.Truncate(have); err == nil {
		_, err = out.Seek(have, io.SeekStart)
	}
	var readErr error
	done, buffer := have, make([]byte, 256<<10)
	for err == nil && readErr == nil && done < copyMaxDownload {
		var n int
		n, readErr = response.Body.Read(buffer)
		if n > 0 {
			stalled.Reset(copyStall)
			_, err = out.Write(buffer[:n])
			done += int64(n)
			c.progress(gateway.panel.ID, done, bundle.Size)
		}
	}
	if syncErr := out.Sync(); err == nil {
		err = syncErr
	}
	if closeErr := out.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return fmt.Errorf("the folder cannot be used: %w", err)
	}
	if readErr != nil && readErr != io.EOF {
		return &copyBroken{readErr}
	}
	return nil
}

func partialSize(file string) int64 {
	info, err := os.Stat(file)
	if err != nil {
		return 0
	}
	return info.Size()
}

// partialChunks reads how much of a partial file can be gone on from: its
// header and the whole chunks, never the last one of the bundle.
func partialChunks(file string, size int64) (header []byte, chunks int64) {
	in, err := os.Open(file)
	if err != nil {
		return nil, 0
	}
	defer in.Close()
	header = make([]byte, copyHeaderSize)
	if _, err := io.ReadFull(in, header); err != nil || !bytes.HasPrefix(header, copyMagic) {
		return nil, 0
	}
	chunks = min((partialSize(file)-copyHeaderSize)/copySealed, (size-1)/copyChunk)
	if chunks <= 0 {
		return nil, 0
	}
	return header, chunks
}

// progress is how far the download under way is; total 0 when there is none.
func (c *panelCopies) progress(panelID string, done, total int64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if total == 0 {
		delete(c.fetched, panelID)
		return
	}
	c.fetched[panelID] = [2]int64{done, total}
}
