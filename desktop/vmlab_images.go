//go:build windows

package main

import (
	"bufio"
	"context"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

// Lab images are the distributions' own minimal cloud images. Each is fetched
// once, from a mirror in China when one answers and from the project itself
// otherwise, and checked against the checksum list the project publishes:
// a mirror can make a download faster, never different.

type labImage struct {
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	Version  string   `json:"version"`
	Family   string   `json:"family"` // debian or rhel: how packages are installed
	File     string   `json:"file"`
	Sources  []string `json:"-"`
	Sums     []string `json:"-"`
	SizeMB   int      `json:"sizeMb"`
	MinDisk  int      `json:"minDiskGb"`
	Login    string   `json:"login"` // the image's own default user, for reference
	Homepage string   `json:"homepage"`
}

func labCatalog() []labImage {
	// Mirrors checked from a server in China on 2026-11-28: TUNA no longer
	// carries ubuntu-cloud-images (404) and USTC refuses image downloads (403),
	// so neither is listed.
	ubuntuMinimal := "ubuntu-cloud-images/minimal/releases/noble/release/ubuntu-24.04-minimal-cloudimg-amd64.img"
	ubuntuJammy := "ubuntu-cloud-images/releases/jammy/release/ubuntu-22.04-server-cloudimg-amd64.img"
	rocky := "rocky/9/images/x86_64/Rocky-9-GenericCloud-Base.latest.x86_64.qcow2"
	return []labImage{
		{
			ID: "ubuntu-24.04-minimal", Name: "Ubuntu Minimal", Version: "24.04 LTS", Family: "debian", SizeMB: 260, MinDisk: 4, Login: "ubuntu",
			File:     "ubuntu-24.04-minimal-cloudimg-amd64.img",
			Sources:  []string{"https://mirror.nju.edu.cn/" + ubuntuMinimal, "https://mirrors.zju.edu.cn/" + ubuntuMinimal, "https://mirror.lzu.edu.cn/" + ubuntuMinimal, "https://cloud-images.ubuntu.com/minimal/releases/noble/release/ubuntu-24.04-minimal-cloudimg-amd64.img"},
			Sums:     []string{"https://cloud-images.ubuntu.com/minimal/releases/noble/release/SHA256SUMS"},
			Homepage: "https://cloud-images.ubuntu.com/minimal/",
		},
		{
			ID: "ubuntu-22.04", Name: "Ubuntu Server", Version: "22.04 LTS", Family: "debian", SizeMB: 660, MinDisk: 5, Login: "ubuntu",
			File:     "ubuntu-22.04-server-cloudimg-amd64.img",
			Sources:  []string{"https://mirror.nju.edu.cn/" + ubuntuJammy, "https://mirrors.zju.edu.cn/" + ubuntuJammy, "https://cloud-images.ubuntu.com/releases/jammy/release/ubuntu-22.04-server-cloudimg-amd64.img"},
			Sums:     []string{"https://cloud-images.ubuntu.com/releases/jammy/release/SHA256SUMS"},
			Homepage: "https://cloud-images.ubuntu.com/releases/jammy/",
		},
		{
			ID: "rocky-9", Name: "Rocky Linux", Version: "9", Family: "rhel", SizeMB: 620, MinDisk: 10, Login: "rocky",
			File:     "Rocky-9-GenericCloud-Base.latest.x86_64.qcow2",
			Sources:  []string{"https://mirrors.aliyun.com/rockylinux/9/images/x86_64/Rocky-9-GenericCloud-Base.latest.x86_64.qcow2", "https://mirror.nju.edu.cn/" + rocky, "https://mirror.lzu.edu.cn/" + rocky, "https://mirrors.hust.edu.cn/" + rocky, "https://dl.rockylinux.org/pub/" + rocky},
			Sums:     []string{"https://dl.rockylinux.org/pub/" + rocky + ".CHECKSUM"},
			Homepage: "https://rockylinux.org/download",
		},
	}
}

func labImageByID(id string) (labImage, bool) {
	for _, image := range labCatalog() {
		if image.ID == id {
			return image, true
		}
	}
	return labImage{}, false
}

var (
	gnuSumLine = regexp.MustCompile(`^([0-9a-fA-F]{64}|[0-9a-fA-F]{128})\s+\*?(\S+)$`)
	bsdSumLine = regexp.MustCompile(`^(SHA256|SHA512)\s*\((.+)\)\s*=\s*([0-9a-fA-F]{64}|[0-9a-fA-F]{128})$`)
)

// checksumFor finds file's checksum in a published list, in either the
// "hash  name" or the "SHA256 (name) = hash" form.
func checksumFor(list, file string) (string, bool) {
	scanner := bufio.NewScanner(strings.NewReader(list))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if found := gnuSumLine.FindStringSubmatch(line); found != nil && found[2] == file {
			return strings.ToLower(found[1]), true
		}
		if found := bsdSumLine.FindStringSubmatch(line); found != nil && strings.TrimSpace(found[2]) == file {
			return strings.ToLower(found[3]), true
		}
	}
	return "", false
}

func digestFor(sum string) hash.Hash {
	if len(sum) == 128 {
		return sha512.New()
	}
	return sha256.New()
}

// labHTTP reaches the internet the way the computer does (its proxy settings
// included), not through a panel.
func labHTTP(timeout time.Duration) *http.Client {
	return &http.Client{Timeout: timeout, Transport: &http.Transport{Proxy: labProxy, ResponseHeaderTimeout: 20 * time.Second, TLSHandshakeTimeout: 15 * time.Second}}
}

// fetchText reads a small file, by the computer's route and around its proxy
// at once when a proxy TUN is up; the first answer wins.
func fetchText(ctx context.Context, url string) (string, error) {
	candidates := labCandidates([]string{url})
	if len(candidates) == 1 {
		return fetchTextBy(ctx, url)
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	type answer struct {
		text string
		err  error
	}
	answers := make(chan answer, len(candidates))
	for _, candidate := range candidates {
		go func(candidate string) {
			text, err := fetchTextBy(ctx, candidate)
			answers <- answer{text, err}
		}(candidate)
	}
	var firstErr error
	for range candidates {
		got := <-answers
		if got.err == nil {
			return got.text, nil
		}
		if firstErr == nil {
			firstErr = got.err
		}
	}
	return "", firstErr
}

func fetchTextBy(ctx context.Context, candidate string) (string, error) {
	url := plainSource(candidate)
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return "", err
	}
	response, err := labClientFor(candidate, 40*time.Second).Do(request)
	if err != nil {
		return "", err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return "", fmt.Errorf("%s: HTTP %d", url, response.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, 1<<20))
	return string(data), err
}

// fetchVerified downloads one of sources into target, each checked against
// sumOf(source); a source without a checksum is skipped. The sources are
// tried fastest first (a short probe of each); a download that breaks
// resumes from where it stopped, from the same or another source serving
// the same build (the same checksum); a source far slower than a mirror
// should be is left for the next one in the first round.
func fetchVerified(ctx context.Context, sources []string, sumOf func(source string) string, target string, progress func(done, total int64, source string)) error {
	ordered := labCandidates(sources)
	if len(ordered) > 1 {
		ordered = rankSources(ctx, ordered)
	}
	var failures []string
	lastSum := ""
	for attempt := 0; attempt < 3; attempt++ {
		for _, source := range ordered {
			sum := sumOf(plainSource(source))
			if sum == "" {
				continue
			}
			if lastSum != "" && sum != lastSum {
				// Another build: what was downloaded so far belongs to the old one.
				_ = os.Remove(target + ".part")
			}
			lastSum = sum
			// Only the first round leaves a slow source for a faster one: after
			// that, a slow download that finishes beats none.
			err := fetchOne(ctx, source, sum, target, progress, attempt == 0 && len(ordered) > 1)
			if err == nil {
				return nil
			}
			if ctx.Err() != nil {
				return ctx.Err()
			}
			failures = append(failures, hostOf(source)+": "+err.Error())
		}
	}
	if len(failures) == 0 {
		return errors.New("no source has a published checksum")
	}
	return errors.New(joinFailures(failures))
}

// joinFailures lists each distinct failure once, in the order first seen,
// with how many times it happened when more than once (every source is
// tried three times, and the same answer three times says nothing new).
func joinFailures(failures []string) string {
	counts := map[string]int{}
	var order []string
	for _, failure := range failures {
		if counts[failure] == 0 {
			order = append(order, failure)
		}
		counts[failure]++
	}
	if len(order) > 6 {
		order = order[len(order)-6:]
	}
	out := make([]string, len(order))
	for index, failure := range order {
		out[index] = failure
		if counts[failure] > 1 {
			out[index] = fmt.Sprintf("%s (×%d)", failure, counts[failure])
		}
	}
	return strings.Join(out, "; ")
}

// rankSources fetches the first 512 KB of every source at once and orders
// them by how fast that came once the first byte arrived (a slow handshake to
// a fast server abroad says little about its speed); sources that failed, or
// answered with a web page instead of the file, go last, in their order.
func rankSources(ctx context.Context, sources []string) []string {
	type probe struct {
		index int
		rate  float64
	}
	results := make(chan probe, len(sources))
	for index, source := range sources {
		go func(index int, source string) {
			probeCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
			defer cancel()
			request, err := http.NewRequestWithContext(probeCtx, http.MethodGet, plainSource(source), nil)
			if err != nil {
				results <- probe{index, 0}
				return
			}
			request.Header.Set("Range", "bytes=0-524287")
			// Timed from the request: a source slow to answer is a slow source.
			began := time.Now()
			response, err := labClientFor(source, 0).Do(request)
			if err != nil {
				results <- probe{index, 0}
				return
			}
			defer response.Body.Close()
			if (response.StatusCode != http.StatusOK && response.StatusCode != http.StatusPartialContent) || isWebPage(response) {
				results <- probe{index, 0}
				return
			}
			read, _ := io.Copy(io.Discard, io.LimitReader(response.Body, 512*1024))
			results <- probe{index, float64(read) / time.Since(began).Seconds()}
		}(index, source)
	}
	rates := make([]float64, len(sources))
	for range sources {
		result := <-results
		rates[result.index] = result.rate
	}
	ordered := append([]string(nil), sources...)
	sort.SliceStable(ordered, func(a, b int) bool {
		return rates[indexOf(sources, ordered[a])] > rates[indexOf(sources, ordered[b])]
	})
	return ordered
}

func indexOf(values []string, value string) int {
	for index, candidate := range values {
		if candidate == value {
			return index
		}
	}
	return -1
}

// isWebPage: a mirror that no longer has the file often answers with an HTML
// page (an error or a search page) and status 200 or 403.
func isWebPage(response *http.Response) bool {
	return strings.HasPrefix(strings.ToLower(response.Header.Get("Content-Type")), "text/html")
}

// hostOf names a source's server, marked when it is fetched around the proxy.
func hostOf(source string) string {
	direct := strings.HasPrefix(source, labDirectPrefix)
	rest := strings.TrimPrefix(strings.TrimPrefix(plainSource(source), "https://"), "http://")
	if index := strings.IndexByte(rest, '/'); index > 0 {
		rest = rest[:index]
	}
	if direct {
		return rest + " (direct)"
	}
	return rest
}

var (
	errLabChecksum = errors.New("the file does not match the published checksum")
	errLabSlow     = errors.New("too slow; trying another source")
)

// labSlowBytes is the least a source must deliver in labSlowWindow before
// another one is tried (about 128 KB/s).
const (
	labSlowWindow = 30 * time.Second
	labSlowBytes  = 30 * 128 * 1024
)

// fetchOne downloads source into target.part, continuing a part already
// there, and renames it to target once the whole file matches sum. A broken
// download keeps its part for the next try; a wrong file is thrown away.
func fetchOne(ctx context.Context, source, sum, target string, progress func(done, total int64, source string), giveUpWhenSlow bool) error {
	partial := target + ".part"
	digest := digestFor(sum)
	var offset int64
	if existing, err := os.Open(partial); err == nil {
		offset, err = io.Copy(digest, existing)
		existing.Close()
		if err != nil {
			offset = 0
			digest = digestFor(sum)
		}
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, plainSource(source), nil)
	if err != nil {
		return err
	}
	if offset > 0 {
		request.Header.Set("Range", fmt.Sprintf("bytes=%d-", offset))
	}
	if cookie, ok := ctx.Value(labFetchCookie{}).(*http.Cookie); ok {
		request.AddCookie(cookie)
	}
	// No overall timeout: a large image over a slow line is fine as long as
	// bytes keep arriving (the watchdog below).
	response, err := labClientFor(source, 0).Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode == http.StatusNotFound || response.StatusCode == http.StatusGone {
		return fmt.Errorf("HTTP %d: the file is not there (moved or removed)", response.StatusCode)
	}
	if isWebPage(response) {
		return fmt.Errorf("HTTP %d: a web page instead of the file", response.StatusCode)
	}
	flags := os.O_CREATE | os.O_WRONLY
	switch {
	case response.StatusCode == http.StatusPartialContent && offset > 0:
		flags |= os.O_APPEND
	case response.StatusCode == http.StatusOK:
		flags |= os.O_TRUNC
		offset = 0
		digest = digestFor(sum)
	case response.StatusCode == http.StatusRequestedRangeNotSatisfiable && offset > 0:
		// The part is already the whole file.
		return finishPart(partial, target, digest, sum, offset, progress, source)
	default:
		return fmt.Errorf("HTTP %d", response.StatusCode)
	}
	file, err := os.OpenFile(partial, flags, 0o600)
	if err != nil {
		return err
	}
	total := response.ContentLength
	if total > 0 {
		total += offset
	}
	done := offset
	buffer := make([]byte, 256*1024)
	stall := time.AfterFunc(60*time.Second, func() { response.Body.Close() })
	defer stall.Stop()
	last := time.Time{}
	windowStart, windowBytes := time.Now(), int64(0)
	for {
		count, readErr := response.Body.Read(buffer)
		if count > 0 {
			stall.Reset(60 * time.Second)
			if _, err := file.Write(buffer[:count]); err != nil {
				file.Close()
				return err
			}
			digest.Write(buffer[:count])
			done += int64(count)
			windowBytes += int64(count)
			if progress != nil && time.Since(last) > 300*time.Millisecond {
				last = time.Now()
				progress(done, total, hostOf(source))
			}
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			file.Close()
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return errors.New("the download stopped: " + readErr.Error())
		}
		if time.Since(windowStart) >= labSlowWindow {
			if giveUpWhenSlow && windowBytes < labSlowBytes {
				file.Close()
				return errLabSlow
			}
			windowStart, windowBytes = time.Now(), 0
		}
	}
	if err := file.Close(); err != nil {
		return err
	}
	return finishPart(partial, target, digest, sum, done, progress, source)
}

func finishPart(partial, target string, digest hash.Hash, sum string, size int64, progress func(done, total int64, source string), source string) error {
	if got := hex.EncodeToString(digest.Sum(nil)); got != sum {
		os.Remove(partial)
		return errLabChecksum
	}
	if progress != nil {
		progress(size, size, hostOf(source))
	}
	os.Remove(target)
	return os.Rename(partial, target)
}

// imagePath is where a downloaded base image lives.
// imagePath is absolute: disks name their base image by this path, and qemu
// reads a relative one from the disk's own folder.
func (l *Lab) imagePath(image labImage) string {
	path := filepath.Join(l.storage(), "images", image.File)
	if absolute, err := filepath.Abs(path); err == nil {
		return absolute
	}
	return path
}

// publishedSum reads the image's checksum from its project.
func publishedSum(ctx context.Context, image labImage) (string, error) {
	var failures []string
	for _, url := range image.Sums {
		list, err := fetchText(ctx, url)
		if err != nil {
			failures = append(failures, err.Error())
			continue
		}
		if sum, ok := checksumFor(list, image.File); ok {
			return sum, nil
		}
		failures = append(failures, hostOf(url)+": "+image.File+" is not listed")
	}
	return "", errors.New("could not read the published checksum (" + strings.Join(failures, "; ") + ")")
}
