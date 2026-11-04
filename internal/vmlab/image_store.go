package vmlab

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

const maxApprovedImageBytes int64 = 5 << 30

var (
	ErrImageChecksum = errors.New("official cloud image checksum verification failed")
	ErrImageFormat   = errors.New("cloud image is not a supported qcow2 image")
)

type DownloadProgress struct {
	DownloadedBytes int64   `json:"downloadedBytes"`
	TotalBytes      int64   `json:"totalBytes"`
	BytesPerSecond  float64 `json:"bytesPerSecond"`
	Complete        bool    `json:"complete"`
}

type ImageStore struct {
	Layout      DataLayout
	Client      *http.Client
	approved    map[string]Image
	mu          sync.Mutex
	verifyMu    sync.Mutex
	verified    map[string]imageVerification
	checking    map[string]bool
	verifySlots chan struct{}
}

func NewImageStore(layout DataLayout, client *http.Client) *ImageStore {
	if client == nil {
		client = &http.Client{Timeout: 30 * time.Minute}
	}
	clientCopy := *client
	previousRedirect := clientCopy.CheckRedirect
	clientCopy.CheckRedirect = func(request *http.Request, via []*http.Request) error {
		if !strings.EqualFold(request.URL.Scheme, "https") || !strings.EqualFold(request.URL.Hostname(), "cloud-images.ubuntu.com") {
			return fmt.Errorf("image redirect left the approved Ubuntu source")
		}
		if previousRedirect != nil {
			return previousRedirect(request, via)
		}
		if len(via) >= 5 {
			return http.ErrUseLastResponse
		}
		return nil
	}
	approved := make(map[string]Image)
	for _, image := range OfficialImages() {
		approved[image.ID] = image
	}
	return &ImageStore{Layout: layout, Client: &clientCopy, approved: approved}
}

func (s *ImageStore) List() []Image {
	if s == nil {
		return nil
	}
	images := OfficialImages()
	for index := range images {
		if approved, exists := s.approved[images[index].ID]; exists {
			images[index] = approved
		}
		if path, err := s.imagePath(images[index].ID); err == nil {
			if s.cachedOrSchedule(path, images[index].SHA256) && isImportedReadOnlyBase(path) {
				images[index].Cached, images[index].Verified, images[index].Imported = true, true, true
			}
		}
		if !images[index].Verified {
			partial := filepath.Join(s.Layout.Root, "downloads", images[index].ID+".qcow2.part")
			if s.cachedOrSchedule(partial, images[index].SHA256) {
				images[index].Cached, images[index].Verified = true, true
			}
		}
	}
	return images
}

func (s *ImageStore) Download(ctx context.Context, imageID string, report func(DownloadProgress)) (result string, resultErr error) {
	defer func() {
		if resultErr == nil && result != "" {
			if image, ok := s.approved[imageID]; ok {
				s.recordVerified(result, image.SHA256)
			}
		}
	}()
	if s == nil || s.Client == nil || s.Layout.Root == "" {
		return "", ErrUnavailable
	}
	image, ok := s.approved[imageID]
	if !ok {
		return "", fmt.Errorf("%w: image is not in the approved official catalogue", ErrInvalidInput)
	}
	// A single staging path per approved image is shared by retries. Serialize
	// writers so duplicate UI submissions cannot corrupt a resumable download.
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if err := image.Validate(); err != nil {
		return "", err
	}
	if err := s.Layout.Ensure(""); err != nil {
		return "", err
	}
	finalPath, err := s.imagePath(image.ID)
	if err != nil {
		return "", err
	}
	if _, err := os.Lstat(finalPath); err == nil {
		if _, verifyErr := verifyImageFile(finalPath, image.SHA256); verifyErr != nil {
			return "", verifyErr
		}
		if report != nil {
			report(DownloadProgress{DownloadedBytes: fileSize(finalPath), TotalBytes: fileSize(finalPath), Complete: true})
		}
		return finalPath, nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	partial := filepath.Join(s.Layout.Root, "downloads", image.ID+".qcow2.part")
	if info, err := os.Lstat(partial); err == nil {
		if !info.Mode().IsRegular() || info.Size() < 0 || info.Size() > maxApprovedImageBytes {
			return "", fmt.Errorf("partial image path is not a bounded regular file")
		}
		if verified, verifyErr := verifyImageFile(partial, image.SHA256); verifyErr == nil && verified {
			if report != nil {
				report(DownloadProgress{DownloadedBytes: info.Size(), TotalBytes: info.Size(), Complete: true})
			}
			return partial, nil
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	file, err := os.OpenFile(partial, os.O_CREATE|os.O_RDWR, 0640)
	if err != nil {
		return "", fmt.Errorf("open image staging file: %w", err)
	}
	defer file.Close()
	offset, err := file.Seek(0, io.SeekEnd)
	if err != nil || offset > maxApprovedImageBytes {
		return "", fmt.Errorf("partial image size is invalid")
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, image.SourceURL, nil)
	if err != nil {
		return "", err
	}
	if offset > 0 {
		request.Header.Set("Range", "bytes="+strconv.FormatInt(offset, 10)+"-")
	}
	startedAt := time.Now()
	response, err := s.Client.Do(request)
	if err != nil {
		return "", fmt.Errorf("download official image: %w", err)
	}
	if response.StatusCode == http.StatusRequestedRangeNotSatisfiable && offset > 0 {
		// A complete-but-unverified partial (for example after a checksum
		// mismatch) cannot be resumed. Restart the idempotent GET in place.
		_ = response.Body.Close()
		if err := file.Truncate(0); err != nil {
			return "", err
		}
		offset = 0
		request, err = http.NewRequestWithContext(ctx, http.MethodGet, image.SourceURL, nil)
		if err != nil {
			return "", err
		}
		response, err = s.Client.Do(request)
		if err != nil {
			return "", fmt.Errorf("restart official image download: %w", err)
		}
	}
	defer response.Body.Close()
	if response.Request == nil || !strings.EqualFold(response.Request.URL.Scheme, "https") || !strings.EqualFold(response.Request.URL.Hostname(), "cloud-images.ubuntu.com") {
		return "", fmt.Errorf("image response did not come from the approved HTTPS source")
	}
	if offset > 0 && response.StatusCode == http.StatusPartialContent {
		if !validContentRange(response.Header.Get("Content-Range"), offset) {
			return "", fmt.Errorf("upstream returned an invalid range response")
		}
	} else if response.StatusCode == http.StatusOK {
		if _, err := file.Seek(0, io.SeekStart); err != nil {
			return "", err
		}
		if err := file.Truncate(0); err != nil {
			return "", err
		}
		offset = 0
	} else {
		return "", fmt.Errorf("image server returned HTTP %d", response.StatusCode)
	}
	if response.ContentLength > maxApprovedImageBytes-offset {
		return "", fmt.Errorf("official image exceeds the approved size ceiling")
	}
	if _, err := file.Seek(offset, io.SeekStart); err != nil {
		return "", err
	}
	total := int64(-1)
	if response.ContentLength >= 0 {
		total = offset + response.ContentLength
	} else if contentRange := response.Header.Get("Content-Range"); contentRange != "" {
		if parsed, parseErr := parseContentRangeTotal(contentRange); parseErr == nil {
			total = parsed
		}
	}
	if total > maxApprovedImageBytes {
		return "", fmt.Errorf("official image exceeds the approved size ceiling")
	}
	remainingBytes := total - offset
	if remainingBytes < 0 {
		remainingBytes = maxApprovedImageBytes - offset
	}
	if err := checkImageDownloadSpace(s.Layout.Root, uint64(remainingBytes), 2*GiB); err != nil {
		return "", err
	}
	if report != nil {
		report(DownloadProgress{DownloadedBytes: offset, TotalBytes: total, BytesPerSecond: 0})
	}
	hasher := sha256.New()
	if offset > 0 {
		if _, err := file.Seek(0, io.SeekStart); err != nil {
			return "", err
		}
		if _, err := io.CopyN(hasher, file, offset); err != nil {
			return "", fmt.Errorf("hash saved image range: %w", err)
		}
	}
	if _, err := file.Seek(offset, io.SeekStart); err != nil {
		return "", err
	}
	if err := copyImage(ctx, file, response.Body, hasher, offset, total, startedAt, report); err != nil {
		return "", err
	}
	if err := file.Sync(); err != nil {
		return "", err
	}
	info, err := file.Stat()
	if err != nil {
		return "", err
	}
	digest := hex.EncodeToString(hasher.Sum(nil))
	if info.Size() == 0 || digest != image.SHA256 {
		return "", ErrImageChecksum
	}
	if err := verifyQcow2Magic(partial); err != nil {
		return "", err
	}
	if err := file.Close(); err != nil {
		return "", err
	}
	if err := os.Chmod(partial, 0640); err != nil {
		return "", fmt.Errorf("set verified image staging permissions: %w", err)
	}
	if report != nil {
		report(DownloadProgress{DownloadedBytes: info.Size(), TotalBytes: info.Size(), BytesPerSecond: 0, Complete: true})
	}
	return partial, nil
}

func (s *ImageStore) imagePath(imageID string) (string, error) {
	if _, ok := s.approved[imageID]; !ok {
		return "", ErrInvalidInput
	}
	return filepath.Join(s.Layout.Root, "images", imageID+".qcow2"), nil
}

func copyImage(ctx context.Context, destination io.Writer, source io.Reader, hasher hash.Hash, offset, total int64, started time.Time, report func(DownloadProgress)) error {
	buffer := make([]byte, 128*1024)
	count := offset
	lastReport := started
	lastCount := offset
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		n, readErr := source.Read(buffer)
		if n > 0 {
			if int64(n) > maxApprovedImageBytes-count {
				return fmt.Errorf("official image exceeds the approved size ceiling")
			}
			if _, err := destination.Write(buffer[:n]); err != nil {
				return err
			}
			if _, err := hasher.Write(buffer[:n]); err != nil {
				return err
			}
			count += int64(n)
			now := time.Now()
			if report != nil && (now.Sub(lastReport) >= 250*time.Millisecond || readErr == io.EOF) {
				elapsed := now.Sub(lastReport).Seconds()
				speed := 0.0
				if elapsed > 0 {
					speed = float64(count-lastCount) / elapsed
				}
				report(DownloadProgress{DownloadedBytes: count, TotalBytes: total, BytesPerSecond: speed})
				lastReport, lastCount = now, count
			}
		}
		if readErr != nil {
			if errors.Is(readErr, io.EOF) {
				return nil
			}
			return readErr
		}
	}
}

func verifyImageFile(path, expectedHash string) (bool, error) {
	return verifyImageFileContext(context.Background(), path, expectedHash)
}
func verifyImageFileContext(ctx context.Context, path, expectedHash string) (bool, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return false, err
	}
	if !info.Mode().IsRegular() || info.Size() == 0 || info.Size() > maxApprovedImageBytes {
		return false, ErrImageFormat
	}
	file, err := os.Open(path)
	if err != nil {
		return false, err
	}
	defer file.Close()
	hasher := sha256.New()
	if _, err := io.Copy(hasher, &imageContextReader{ctx: ctx, reader: file}); err != nil {
		return false, err
	}
	if hex.EncodeToString(hasher.Sum(nil)) != expectedHash {
		return false, ErrImageChecksum
	}
	if err := verifyQcow2Magic(path); err != nil {
		return false, err
	}
	return true, nil
}

func verifyQcow2Magic(path string) error {
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()
	var magic [4]byte
	if _, err := io.ReadFull(file, magic[:]); err != nil || string(magic[:]) != "QFI\xfb" {
		return ErrImageFormat
	}
	return nil
}

func validContentRange(value string, offset int64) bool {
	value = strings.TrimSpace(strings.ToLower(value))
	if !strings.HasPrefix(value, "bytes ") {
		return false
	}
	rangePart := strings.TrimPrefix(value, "bytes ")
	parts := strings.SplitN(rangePart, "/", 2)
	if len(parts) != 2 {
		return false
	}
	ends := strings.SplitN(parts[0], "-", 2)
	if len(ends) != 2 {
		return false
	}
	start, err := strconv.ParseInt(ends[0], 10, 64)
	return err == nil && start == offset
}

func parseContentRangeTotal(value string) (int64, error) {
	parts := strings.SplitN(strings.TrimSpace(value), "/", 2)
	if len(parts) != 2 || parts[1] == "*" {
		return -1, fmt.Errorf("content range total is unknown")
	}
	return strconv.ParseInt(parts[1], 10, 64)
}

func fileSize(path string) int64 {
	info, err := os.Stat(path)
	if err != nil {
		return 0
	}
	return info.Size()
}

// Cached is populated by ImageStore.List; Verified is true only after the
// full pinned digest and qcow2 magic have been checked on disk.
func (i *Image) SetCacheState(cached, verified bool) { i.Cached, i.Verified = cached, verified }
