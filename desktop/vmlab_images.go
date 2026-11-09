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
	File     string   `json:"-"`
	Sources  []string `json:"-"`
	Sums     []string `json:"-"`
	SizeMB   int      `json:"sizeMb"`
	MinDisk  int      `json:"minDiskGb"`
	Login    string   `json:"login"` // the image's own default user, for reference
	Homepage string   `json:"homepage"`
}

func labCatalog() []labImage {
	ubuntuMinimal := "ubuntu-cloud-images/minimal/releases/noble/release/ubuntu-24.04-minimal-cloudimg-amd64.img"
	ubuntuJammy := "ubuntu-cloud-images/releases/jammy/release/ubuntu-22.04-server-cloudimg-amd64.img"
	debian := "debian-cdimage/cloud/bookworm/latest/debian-12-genericcloud-amd64.qcow2"
	rocky := "rocky/9/images/x86_64/Rocky-9-GenericCloud-Base.latest.x86_64.qcow2"
	alma := "almalinux/9/cloud/x86_64/images/AlmaLinux-9-GenericCloud-latest.x86_64.qcow2"
	return []labImage{
		{
			ID: "ubuntu-24.04-minimal", Name: "Ubuntu Minimal", Version: "24.04 LTS", Family: "debian", SizeMB: 260, MinDisk: 4, Login: "ubuntu",
			File:     "ubuntu-24.04-minimal-cloudimg-amd64.img",
			Sources:  []string{"https://mirrors.ustc.edu.cn/" + ubuntuMinimal, "https://mirrors.tuna.tsinghua.edu.cn/" + ubuntuMinimal, "https://cloud-images.ubuntu.com/minimal/releases/noble/release/ubuntu-24.04-minimal-cloudimg-amd64.img"},
			Sums:     []string{"https://cloud-images.ubuntu.com/minimal/releases/noble/release/SHA256SUMS"},
			Homepage: "https://cloud-images.ubuntu.com/minimal/",
		},
		{
			ID: "ubuntu-22.04", Name: "Ubuntu Server", Version: "22.04 LTS", Family: "debian", SizeMB: 660, MinDisk: 5, Login: "ubuntu",
			File:     "ubuntu-22.04-server-cloudimg-amd64.img",
			Sources:  []string{"https://mirrors.ustc.edu.cn/" + ubuntuJammy, "https://mirrors.tuna.tsinghua.edu.cn/" + ubuntuJammy, "https://cloud-images.ubuntu.com/releases/jammy/release/ubuntu-22.04-server-cloudimg-amd64.img"},
			Sums:     []string{"https://cloud-images.ubuntu.com/releases/jammy/release/SHA256SUMS"},
			Homepage: "https://cloud-images.ubuntu.com/releases/jammy/",
		},
		{
			ID: "debian-12", Name: "Debian", Version: "12 (bookworm)", Family: "debian", SizeMB: 420, MinDisk: 4, Login: "debian",
			File:     "debian-12-genericcloud-amd64.qcow2",
			Sources:  []string{"https://mirrors.ustc.edu.cn/" + debian, "https://mirrors.tuna.tsinghua.edu.cn/" + debian, "https://cloud.debian.org/images/cloud/bookworm/latest/debian-12-genericcloud-amd64.qcow2"},
			Sums:     []string{"https://cloud.debian.org/images/cloud/bookworm/latest/SHA512SUMS"},
			Homepage: "https://cloud.debian.org/images/cloud/",
		},
		{
			ID: "rocky-9", Name: "Rocky Linux", Version: "9", Family: "rhel", SizeMB: 620, MinDisk: 10, Login: "rocky",
			File:     "Rocky-9-GenericCloud-Base.latest.x86_64.qcow2",
			Sources:  []string{"https://mirrors.aliyun.com/rockylinux/9/images/x86_64/Rocky-9-GenericCloud-Base.latest.x86_64.qcow2", "https://mirrors.ustc.edu.cn/" + rocky, "https://dl.rockylinux.org/pub/" + rocky},
			Sums:     []string{"https://dl.rockylinux.org/pub/" + rocky + ".CHECKSUM"},
			Homepage: "https://rockylinux.org/download",
		},
		{
			ID: "almalinux-9", Name: "AlmaLinux", Version: "9", Family: "rhel", SizeMB: 560, MinDisk: 10, Login: "almalinux",
			File:     "AlmaLinux-9-GenericCloud-latest.x86_64.qcow2",
			Sources:  []string{"https://mirrors.aliyun.com/" + alma, "https://mirrors.ustc.edu.cn/" + alma, "https://repo.almalinux.org/" + alma},
			Sums:     []string{"https://repo.almalinux.org/almalinux/9/cloud/x86_64/images/CHECKSUM"},
			Homepage: "https://almalinux.org/get-almalinux/",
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
	return &http.Client{Timeout: timeout, Transport: &http.Transport{Proxy: http.ProxyFromEnvironment, ResponseHeaderTimeout: 20 * time.Second, TLSHandshakeTimeout: 15 * time.Second}}
}

func fetchText(ctx context.Context, url string) (string, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return "", err
	}
	response, err := labHTTP(40 * time.Second).Do(request)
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

// fetchVerified downloads one of sources into target, checked against sum.
// The sources are tried fastest first (a short probe of each); a download
// that breaks resumes from where it stopped, from the same or another source
// (they serve the same file: the checksum proves it); a source far slower
// than a mirror should be is left for the next one while others remain.
func fetchVerified(ctx context.Context, sources []string, sum, target string, progress func(done, total int64, source string)) error {
	ordered := sources
	if len(sources) > 1 {
		ordered = rankSources(ctx, sources)
	}
	var failures []string
	for attempt := 0; attempt < 3; attempt++ {
		for index, source := range ordered {
			lastChance := attempt == 2 && index == len(ordered)-1
			err := fetchOne(ctx, source, sum, target, progress, !lastChance && len(ordered) > 1)
			if err == nil {
				return nil
			}
			if ctx.Err() != nil {
				return ctx.Err()
			}
			failures = append(failures, hostOf(source)+": "+err.Error())
		}
	}
	if len(failures) > 6 {
		failures = failures[len(failures)-6:]
	}
	return errors.New(strings.Join(failures, "; "))
}

// rankSources fetches the first 512 KB of every source at once and orders
// them by how fast that came; sources that failed go last, in their order.
func rankSources(ctx context.Context, sources []string) []string {
	type probe struct {
		index int
		rate  float64
	}
	results := make(chan probe, len(sources))
	for index, source := range sources {
		go func(index int, source string) {
			probeCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
			defer cancel()
			request, err := http.NewRequestWithContext(probeCtx, http.MethodGet, source, nil)
			if err != nil {
				results <- probe{index, 0}
				return
			}
			request.Header.Set("Range", "bytes=0-524287")
			began := time.Now()
			response, err := labHTTP(0).Do(request)
			if err != nil {
				results <- probe{index, 0}
				return
			}
			defer response.Body.Close()
			if response.StatusCode != http.StatusOK && response.StatusCode != http.StatusPartialContent {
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

func hostOf(source string) string {
	rest := strings.TrimPrefix(strings.TrimPrefix(source, "https://"), "http://")
	if index := strings.IndexByte(rest, '/'); index > 0 {
		return rest[:index]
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
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, source, nil)
	if err != nil {
		return err
	}
	if offset > 0 {
		request.Header.Set("Range", fmt.Sprintf("bytes=%d-", offset))
	}
	// No overall timeout: a large image over a slow line is fine as long as
	// bytes keep arriving (the watchdog below).
	response, err := labHTTP(0).Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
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
func (l *Lab) imagePath(image labImage) string {
	return filepath.Join(l.storage(), "images", image.File)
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
