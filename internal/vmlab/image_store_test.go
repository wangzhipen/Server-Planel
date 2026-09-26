package vmlab

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(request *http.Request) (*http.Response, error) { return f(request) }

func testImageStore(t *testing.T, data []byte, transport roundTripFunc) (*ImageStore, string) {
	t.Helper()
	root := filepath.Join(t.TempDir(), "vm-data")
	prepareVMLabDataLayoutForTest(t, root)
	layout, err := NewDataLayout(root, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := layout.Ensure(""); err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256(data)
	image := OfficialImages()[0]
	image.SHA256 = hex.EncodeToString(digest[:])
	store := NewImageStore(layout, &http.Client{Transport: transport})
	store.approved[image.ID] = image
	return store, image.SHA256
}

func prepareVMLabDataLayoutForTest(t *testing.T, root string) {
	t.Helper()
	if runtime.GOOS != "linux" {
		return
	}
	if os.Geteuid() != 0 {
		t.Skip("Linux VM data-layout fixture must run as root to exercise production ownership rules")
	}
	panelGID := os.Getgid()
	for _, item := range []struct {
		name string
		gid  int
		mode os.FileMode
	}{
		{name: ".", gid: panelGID, mode: 0751},
		{name: "images", gid: 0, mode: 0755},
		{name: "downloads", gid: panelGID, mode: 0770},
		{name: "instances", gid: 0, mode: 0711},
		{name: "backups", gid: 0, mode: 0700},
		{name: "tmp", gid: 0, mode: 0700},
	} {
		path := root
		if item.name != "." {
			path = filepath.Join(root, item.name)
		}
		if err := os.MkdirAll(path, item.mode); err != nil {
			t.Fatal(err)
		}
		if err := os.Chown(path, 0, item.gid); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(path, item.mode); err != nil {
			t.Fatal(err)
		}
	}
}

func imageResponse(request *http.Request, status int, body []byte, contentRange string) *http.Response {
	response := &http.Response{
		StatusCode: status,
		Header:     make(http.Header),
		Body:       io.NopCloser(strings.NewReader(string(body))),
		Request:    request,
	}
	response.Header.Set("Content-Length", fmt.Sprint(len(body)))
	if contentRange != "" {
		response.Header.Set("Content-Range", contentRange)
	}
	return response
}

func TestImageStoreDownloadsOnlyToVerifiedStaging(t *testing.T) {
	payload := append([]byte("QFI\xfb"), []byte("fake-qcow2-fixture")...)
	store, _ := testImageStore(t, payload, func(request *http.Request) (*http.Response, error) {
		if request.URL.Scheme != "https" || request.URL.Hostname() != "cloud-images.ubuntu.com" {
			t.Fatalf("request escaped approved source: %s", request.URL)
		}
		return imageResponse(request, http.StatusOK, payload, ""), nil
	})
	path, err := store.Download(context.Background(), UbuntuMinimalImageID, nil)
	if err != nil {
		t.Fatal(err)
	}
	verified, err := verifyImageFile(path, store.approved[UbuntuMinimalImageID].SHA256)
	if err != nil || !verified {
		t.Fatalf("published image verification=%v err=%v", verified, err)
	}
	images := store.List()
	if len(images) != 1 || !images[0].Cached || !images[0].Verified || images[0].Imported {
		t.Fatalf("cache state was not reported from on-disk verification: %+v", images)
	}
}

func TestImageStoreReusesVerifiedStagingWithoutDownloadingAgain(t *testing.T) {
	payload := append([]byte("QFI\xfb"), []byte("verified-staging")...)
	var requests atomic.Int32
	store, _ := testImageStore(t, payload, func(request *http.Request) (*http.Response, error) {
		requests.Add(1)
		return imageResponse(request, http.StatusOK, payload, ""), nil
	})
	first, err := store.Download(context.Background(), UbuntuMinimalImageID, nil)
	if err != nil {
		t.Fatal(err)
	}
	second, err := store.Download(context.Background(), UbuntuMinimalImageID, nil)
	if err != nil || second != first || requests.Load() != 1 {
		t.Fatalf("verified staging was not reused: first=%q second=%q requests=%d err=%v", first, second, requests.Load(), err)
	}
}

type cancelAfterFirstRead struct {
	data   []byte
	cancel context.CancelFunc
	done   bool
}

func (r *cancelAfterFirstRead) Read(buffer []byte) (int, error) {
	if r.done {
		return 0, io.EOF
	}
	r.done = true
	n := copy(buffer, r.data)
	r.cancel()
	return n, nil
}
func (*cancelAfterFirstRead) Close() error { return nil }

func TestImageStoreResumesCancelledDownloadWithValidatedRange(t *testing.T) {
	payload := append([]byte("QFI\xfb"), []byte("resumable-cloud-image")...)
	firstBytes := append([]byte(nil), payload[:8]...)
	var requests atomic.Int32
	ctx, cancel := context.WithCancel(context.Background())
	store, _ := testImageStore(t, payload, func(request *http.Request) (*http.Response, error) {
		if requests.Add(1) == 1 {
			response := imageResponse(request, http.StatusOK, nil, "")
			response.Body = &cancelAfterFirstRead{data: firstBytes, cancel: cancel}
			response.ContentLength = int64(len(payload))
			response.Header.Set("Content-Length", fmt.Sprint(len(payload)))
			return response, nil
		}
		rangeHeader := request.Header.Get("Range")
		if rangeHeader != "bytes=8-" {
			t.Fatalf("resume range=%q", rangeHeader)
		}
		return imageResponse(request, http.StatusPartialContent, payload[8:], fmt.Sprintf("bytes 8-%d/%d", len(payload)-1, len(payload))), nil
	})
	if _, err := store.Download(ctx, UbuntuMinimalImageID, nil); err != context.Canceled {
		t.Fatalf("first download error=%v, want cancellation after partial data", err)
	}
	if _, err := store.Download(context.Background(), UbuntuMinimalImageID, nil); err != nil {
		t.Fatal(err)
	}
	if got := requests.Load(); got != 2 {
		t.Fatalf("HTTP request count=%d want 2", got)
	}
}

func TestImageStoreChecksumFailureNeverPublishesImage(t *testing.T) {
	approved := append([]byte("QFI\xfb"), []byte("approved")...)
	bad := append([]byte("QFI\xfb"), []byte("tampered")...)
	store, _ := testImageStore(t, approved, func(request *http.Request) (*http.Response, error) {
		return imageResponse(request, http.StatusOK, bad, ""), nil
	})
	if _, err := store.Download(context.Background(), UbuntuMinimalImageID, nil); err != ErrImageChecksum {
		t.Fatalf("checksum failure=%v", err)
	}
	if images := store.List(); images[0].Cached || images[0].Verified {
		t.Fatalf("unverified staging file appeared cached: %+v", images[0])
	}
}
