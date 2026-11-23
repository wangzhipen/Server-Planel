package objstore

import (
	"context"
	"crypto/md5"
	"encoding/base64"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

type fakeS3 struct {
	mu       sync.Mutex
	lockOn   bool
	requests []*http.Request
	bodies   [][]byte
}

func (f *fakeS3) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	f.mu.Lock()
	f.requests = append(f.requests, r)
	f.bodies = append(f.bodies, body)
	lockOn := f.lockOn
	f.mu.Unlock()
	query := r.URL.Query()
	switch {
	case query.Has("object-lock"):
		if !lockOn {
			w.WriteHeader(http.StatusNotFound)
			_, _ = io.WriteString(w, "<Error><Code>ObjectLockConfigurationNotFoundError</Code></Error>")
			return
		}
		_, _ = io.WriteString(w, "<ObjectLockConfiguration><ObjectLockEnabled>Enabled</ObjectLockEnabled></ObjectLockConfiguration>")
	case r.Method == http.MethodPost && query.Has("uploads"):
		_, _ = io.WriteString(w, "<InitiateMultipartUploadResult><UploadId>u1</UploadId></InitiateMultipartUploadResult>")
	case r.Method == http.MethodPut:
		sum := md5.Sum(body)
		if r.Header.Get("Content-MD5") != base64.StdEncoding.EncodeToString(sum[:]) {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.Header().Set("ETag", `"e1"`)
	default:
		w.WriteHeader(http.StatusOK)
	}
}

func signedHeaders(r *http.Request) string {
	_, after, _ := strings.Cut(r.Header.Get("Authorization"), "SignedHeaders=")
	headers, _, _ := strings.Cut(after, ",")
	return headers
}

func TestS3LockedUploadSendsRetentionAndChecksums(t *testing.T) {
	fake := &fakeS3{lockOn: true}
	server := httptest.NewServer(fake)
	defer server.Close()
	store := S3{Endpoint: server.URL, Bucket: "b", PathStyle: true, AccessKey: "a", SecretKey: "s", LockDays: 30, LockMode: LockCompliance, Client: server.Client()}
	writer, err := store.Create(context.Background(), "x/obj")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := writer.Write([]byte("hello")); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	create := fake.requests[0]
	if create.Header.Get("X-Amz-Object-Lock-Mode") != LockCompliance {
		t.Fatalf("mode = %q", create.Header.Get("X-Amz-Object-Lock-Mode"))
	}
	until, err := time.Parse(time.RFC3339, create.Header.Get("X-Amz-Object-Lock-Retain-Until-Date"))
	if err != nil || until.Sub(time.Now()) < 29*24*time.Hour || until.Sub(time.Now()) > 31*24*time.Hour {
		t.Fatalf("retain until = %v %v", until, err)
	}
	if signed := signedHeaders(create); !strings.Contains(signed, "x-amz-object-lock-mode") || !strings.Contains(signed, "x-amz-object-lock-retain-until-date") {
		t.Fatalf("lock headers are not signed: %s", signed)
	}
	if signed := signedHeaders(fake.requests[1]); !strings.Contains(signed, "content-md5") {
		t.Fatalf("Content-MD5 is not signed: %s", signed)
	}
}

func TestS3UnlockedUploadHasNoRetention(t *testing.T) {
	fake := &fakeS3{}
	server := httptest.NewServer(fake)
	defer server.Close()
	store := S3{Endpoint: server.URL, Bucket: "b", PathStyle: true, AccessKey: "a", SecretKey: "s", Client: server.Client()}
	if err := store.Check(context.Background()); err != nil {
		t.Fatal(err)
	}
	for _, request := range fake.requests {
		if request.Header.Get("X-Amz-Object-Lock-Mode") != "" || request.URL.Query().Has("object-lock") {
			t.Fatalf("unexpected lock request %s %s", request.Method, request.URL)
		}
	}
}

func TestS3CheckNeedsObjectLockOnTheBucket(t *testing.T) {
	fake := &fakeS3{}
	server := httptest.NewServer(fake)
	defer server.Close()
	store := S3{Endpoint: server.URL, Bucket: "b", PathStyle: true, AccessKey: "a", SecretKey: "s", LockDays: 7, Client: server.Client()}
	if err := store.Check(context.Background()); !errors.Is(err, ErrNoObjectLock) {
		t.Fatalf("err = %v", err)
	}
	if path := fake.requests[0].URL.Path; path != "/b" {
		t.Fatalf("bucket query path = %q", path)
	}
	fake.lockOn = true
	fake.requests = nil
	if err := store.Check(context.Background()); err != nil {
		t.Fatal(err)
	}
	// The test object is written without retention so it can be deleted.
	for _, request := range fake.requests {
		if request.Header.Get("X-Amz-Object-Lock-Mode") != "" {
			t.Fatal("the check object was locked")
		}
	}
	if last := fake.requests[len(fake.requests)-1]; last.Method != http.MethodDelete {
		t.Fatalf("last request = %s", last.Method)
	}
}

func TestS3LockModeDefaultsToGovernance(t *testing.T) {
	header := S3{LockDays: 1, LockMode: "weird"}.lockHeader(time.Now())
	if header.Get("X-Amz-Object-Lock-Mode") != LockGovernance {
		t.Fatalf("mode = %q", header.Get("X-Amz-Object-Lock-Mode"))
	}
	if (S3{}).lockHeader(time.Now()) != nil {
		t.Fatal("no lock days must mean no header")
	}
}
