//go:build windows

package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

// fetchResumable downloads url into part, carrying on from what an earlier,
// interrupted attempt left there. It returns the SHA-256 of the whole file.
// A failure keeps the part file, so the next attempt resumes; the caller
// removes it only when the finished file does not verify.
func fetchResumable(client *http.Client, url, part string, size int64) (string, error) {
	offset := int64(0)
	if stat, err := os.Stat(part); err == nil {
		offset = stat.Size()
	}
	if offset >= size {
		// Complete or longer than it should be: no use resuming it.
		_ = os.Remove(part)
		offset = 0
	}
	request, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		return "", err
	}
	if offset > 0 {
		request.Header.Set("Range", "bytes="+strconv.FormatInt(offset, 10)+"-")
	}
	response, err := client.Do(request)
	if err != nil {
		return "", err
	}
	defer response.Body.Close()
	flags := os.O_CREATE | os.O_WRONLY
	switch {
	case offset > 0 && response.StatusCode == http.StatusPartialContent && rangeStartsAt(response.Header.Get("Content-Range"), offset):
		flags |= os.O_APPEND
	case response.StatusCode == http.StatusOK:
		// The server sent the whole file: start over.
		offset = 0
		flags |= os.O_TRUNC
	default:
		return "", errStatus(response.StatusCode)
	}
	hash := sha256.New()
	if offset > 0 {
		if err := hashPrefix(hash, part, offset); err != nil {
			return "", err
		}
	}
	file, err := os.OpenFile(part, flags, 0o700)
	if err != nil {
		return "", err
	}
	written, err := io.Copy(io.MultiWriter(file, hash), io.LimitReader(response.Body, size-offset))
	if syncErr := file.Sync(); err == nil {
		err = syncErr
	}
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return "", err
	}
	if offset+written != size {
		return "", fmt.Errorf("download stopped at %d of %d bytes", offset+written, size)
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

func rangeStartsAt(contentRange string, offset int64) bool {
	// "bytes 1024-2047/2048"
	rest, ok := strings.CutPrefix(strings.TrimSpace(contentRange), "bytes ")
	if !ok {
		return false
	}
	start, _, ok := strings.Cut(rest, "-")
	return ok && start == strconv.FormatInt(offset, 10)
}

func hashPrefix(hash io.Writer, path string, length int64) error {
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()
	copied, err := io.Copy(hash, io.LimitReader(file, length))
	if err == nil && copied != length {
		err = fmt.Errorf("partial download is shorter than expected")
	}
	return err
}

// PanelCompat is /desktop/compat.json: the oldest client the panel still
// works with. A client older than that updates without being asked first.
type PanelCompat struct {
	MinClient string `json:"minClient"`
}

func fetchPanelCompat(origin, pin string) (PanelCompat, error) {
	client := http.Client{Timeout: 15 * time.Second, Transport: newPanelTransport(pin)}
	response, err := client.Get(origin + "/desktop/compat.json")
	if err != nil {
		return PanelCompat{}, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		// A panel from before this file declares no minimum.
		return PanelCompat{}, errStatus(response.StatusCode)
	}
	var compat PanelCompat
	err = json.NewDecoder(io.LimitReader(response.Body, 4096)).Decode(&compat)
	return compat, err
}

// belowMinimum says whether version is older than what the panel requires.
func belowMinimum(version, minimum string) bool {
	return minimum != "" && newerVersion(minimum, version)
}

// stageExecutable puts the new program beside the running one as name.new
// and flushes it to disk, so the switch itself is only two renames: a power
// cut while copying leaves the running version untouched.
func stageExecutable(from, current string) (string, error) {
	staged := current + ".new"
	_ = os.Remove(staged)
	if err := copyFile(from, staged); err != nil {
		_ = os.Remove(staged)
		return "", err
	}
	file, err := os.OpenFile(staged, os.O_RDWR, 0)
	if err != nil {
		return "", err
	}
	err = file.Sync()
	file.Close()
	if err != nil {
		_ = os.Remove(staged)
		return "", err
	}
	return staged, nil
}

// switchExecutable moves the running program aside to name.old and the
// staged one into its place, putting the old one back if that fails.
func switchExecutable(current, staged string) error {
	old := current + ".old"
	_ = os.Remove(old)
	if err := os.Rename(current, old); err != nil {
		return err
	}
	if err := os.Rename(staged, current); err != nil {
		_ = os.Rename(old, current)
		return err
	}
	return nil
}

// DefaultUpdateSource is set by a build for distribution (an HTTPS address
// serving /desktop/update.json, the changelog and the files); empty means
// updates come from the panel the client is connected to (plan C2). The
// files are verified with the update key either way.
var DefaultUpdateSource = ""

// updateOrigin is where to read updates: the configured source, then the
// build's default, then the panel. A source must be an HTTPS address; the
// panel's certificate pin does not apply to it.
func updateOrigin(panelOrigin, panelPin, configured string) (string, string) {
	for _, source := range []string{configured, DefaultUpdateSource} {
		source = strings.TrimRight(strings.TrimSpace(source), "/")
		if parsed, err := url.Parse(source); err == nil && parsed.Scheme == "https" && parsed.Host != "" && parsed.RawQuery == "" {
			return source, ""
		}
	}
	return panelOrigin, panelPin
}
