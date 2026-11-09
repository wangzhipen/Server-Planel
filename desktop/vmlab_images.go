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

// fetchVerified downloads one of sources into target, checked against sum,
// reporting progress as a fraction. A source that fails or gives different
// bytes is skipped for the next one.
func fetchVerified(ctx context.Context, sources []string, sum, target string, progress func(done, total int64, source string)) error {
	var failures []string
	for _, source := range sources {
		err := fetchOne(ctx, source, sum, target, progress)
		if err == nil {
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		failures = append(failures, hostOf(source)+": "+err.Error())
	}
	return errors.New(strings.Join(failures, "; "))
}

func hostOf(source string) string {
	rest := strings.TrimPrefix(strings.TrimPrefix(source, "https://"), "http://")
	if index := strings.IndexByte(rest, '/'); index > 0 {
		return rest[:index]
	}
	return rest
}

func fetchOne(ctx context.Context, source, sum, target string, progress func(done, total int64, source string)) error {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, source, nil)
	if err != nil {
		return err
	}
	// No overall timeout: a large image over a slow line is fine as long as
	// bytes keep arriving (the watchdog below).
	response, err := labHTTP(0).Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("HTTP %d", response.StatusCode)
	}
	partial := target + ".part"
	file, err := os.Create(partial)
	if err != nil {
		return err
	}
	digest := digestFor(sum)
	total := response.ContentLength
	var done int64
	buffer := make([]byte, 256*1024)
	stall := time.AfterFunc(60*time.Second, func() { response.Body.Close() })
	defer stall.Stop()
	last := time.Time{}
	for {
		count, readErr := response.Body.Read(buffer)
		if count > 0 {
			stall.Reset(60 * time.Second)
			if _, err := file.Write(buffer[:count]); err != nil {
				file.Close()
				os.Remove(partial)
				return err
			}
			digest.Write(buffer[:count])
			done += int64(count)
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
			os.Remove(partial)
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return errors.New("the download stopped: " + readErr.Error())
		}
	}
	if err := file.Close(); err != nil {
		os.Remove(partial)
		return err
	}
	if got := hex.EncodeToString(digest.Sum(nil)); got != sum {
		os.Remove(partial)
		return errors.New("the file does not match the published checksum")
	}
	if progress != nil {
		progress(done, done, hostOf(source))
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
