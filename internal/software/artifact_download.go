package software

import (
	"context"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

// Transport time, idle time and the complete download budget are independent.
// A slow stream may progress beyond the former ten-minute client timeout, but
// no download or network retry can outlive the product task's context.
type artifactDownloadPolicy struct {
	total, idle, backoff time.Duration
	attempts             int
}

func (m *ArtifactManager) policy() artifactDownloadPolicy {
	if m.downloadPolicy != nil {
		return *m.downloadPolicy
	}
	return artifactDownloadPolicy{20 * time.Minute, 45 * time.Second, time.Second, 3}
}

type artifactPartial struct {
	Source string `json:"source"`
	Digest string `json:"digest"`
	ETag   string `json:"etag"`
	Total  int64  `json:"total"`
}
type artifactProgress struct {
	Stage           string `json:"stage"`
	DownloadedBytes int64  `json:"downloadedBytes"`
	TotalBytes      int64  `json:"totalBytes,omitempty"`
	BytesPerSecond  int64  `json:"bytesPerSecond,omitempty"`
	Attempt         int    `json:"attempt,omitempty"`
	Message         string `json:"message,omitempty"`
}
type artifactProgressKey struct{}

func withArtifactProgress(ctx context.Context, report func(artifactProgress) error) context.Context {
	return context.WithValue(ctx, artifactProgressKey{}, report)
}
func reportArtifactProgress(ctx context.Context, p artifactProgress) error {
	if report, ok := ctx.Value(artifactProgressKey{}).(func(artifactProgress) error); ok {
		return report(p)
	}
	return nil
}

// Coalesce identical content and bound all artifact downloads to two writers.
func (m *ArtifactManager) lockDownload(ctx context.Context, key string) (func(), error) {
	for {
		m.mu.Lock()
		if m.flights == nil {
			m.flights = map[string]chan struct{}{}
		}
		if m.slots == nil {
			m.slots = make(chan struct{}, 2)
		}
		if wait, ok := m.flights[key]; ok {
			m.mu.Unlock()
			select {
			case <-wait:
				continue
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		done := make(chan struct{})
		m.flights[key] = done
		m.mu.Unlock()
		select {
		case m.slots <- struct{}{}:
			return func() { <-m.slots; m.mu.Lock(); delete(m.flights, key); close(done); m.mu.Unlock() }, nil
		case <-ctx.Done():
			m.mu.Lock()
			delete(m.flights, key)
			close(done)
			m.mu.Unlock()
			return nil, ctx.Err()
		}
	}
}

var artifactRange = regexp.MustCompile(`^bytes ([0-9]+)-([0-9]+)/([0-9]+)$`)

func parseArtifactRange(value string) (start, end, total int64, ok bool) {
	parts := artifactRange.FindStringSubmatch(value)
	if len(parts) != 4 {
		return
	}
	start, e1 := strconv.ParseInt(parts[1], 10, 64)
	end, e2 := strconv.ParseInt(parts[2], 10, 64)
	total, e3 := strconv.ParseInt(parts[3], 10, 64)
	return start, end, total, e1 == nil && e2 == nil && e3 == nil && start <= end && end < total
}
func strongArtifactETag(tag string) bool {
	return len(tag) >= 2 && len(tag) <= 512 && tag[0] == '"' && tag[len(tag)-1] == '"' && !strings.ContainsAny(tag, "\r\n")
}
func regularArtifactPath(path string) bool {
	info, err := os.Lstat(path)
	return os.IsNotExist(err) || err == nil && info.Mode().IsRegular()
}

func (m *ArtifactManager) downloadOne(parent context.Context, source, part string, record ArtifactRecord) error {
	if !pathWithin(m.Root, part) || !regularArtifactPath(part) || !regularArtifactPath(part+".json") {
		return ErrArtifactPathInvalid
	}
	policy := m.policy()
	ctx, cancel := context.WithTimeout(parent, policy.total)
	defer cancel()
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.ForceAttemptHTTP2 = true
	transport.DialContext = (&net.Dialer{Timeout: 15 * time.Second, KeepAlive: 30 * time.Second}).DialContext
	transport.TLSHandshakeTimeout = 15 * time.Second
	transport.ResponseHeaderTimeout = 30 * time.Second
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) >= 5 {
			return ErrArtifactSourceForbidden
		}
		return ValidateArtifactURL(artifactRedirectValidationURL(source, record, req.URL), false)
	}}
	var last error
	for attempt := 1; attempt <= policy.attempts; attempt++ {
		if ctx.Err() != nil {
			return fmt.Errorf("%w: total deadline or cancellation: %w", ErrArtifactDownloadFailed, ctx.Err())
		}
		if attempt > 1 {
			timer := time.NewTimer(policy.backoff * time.Duration(attempt-1))
			select {
			case <-timer.C:
			case <-ctx.Done():
				timer.Stop()
				return ctx.Err()
			}
		}
		var retry bool
		last, retry = m.downloadAttempt(ctx, client, source, part, record, attempt, policy.idle)
		if last == nil {
			return nil
		}
		if !retry {
			return last
		}
		if err := reportArtifactProgress(ctx, artifactProgress{Stage: "downloading", Attempt: attempt, Message: "内部网络重试；重新核对资源身份后恢复下载"}); err != nil {
			return err
		}
	}
	return last
}

func (m *ArtifactManager) downloadAttempt(ctx context.Context, client *http.Client, source, part string, record ArtifactRecord, attempt int, idle time.Duration) (error, bool) {
	var meta artifactPartial
	var offset int64
	if data, err := os.ReadFile(part + ".json"); err == nil && json.Unmarshal(data, &meta) == nil && meta.Source == source && meta.Digest == record.SHA256 && strongArtifactETag(meta.ETag) {
		if info, err := os.Stat(part); err == nil && info.Mode().IsRegular() && info.Size() < meta.Total {
			offset = info.Size()
		}
	}
	requestCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	req, err := http.NewRequestWithContext(requestCtx, http.MethodGet, source, nil)
	if err != nil {
		return ErrArtifactSourceForbidden, false
	}
	req.Header.Set("Accept-Encoding", "identity")
	if offset > 0 {
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-", offset))
		req.Header.Set("If-Range", meta.ETag)
	}
	response, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("%w: %s", ErrArtifactDownloadFailed, artifactConnectionFailure(err)), ctx.Err() == nil && !errors.Is(err, ErrArtifactSourceForbidden)
	}
	defer response.Body.Close()
	if response.StatusCode == 429 || response.StatusCode >= 500 {
		// Respect upstream backoff without extending the task's total budget.
		if delay := artifactRetryAfter(response.Header.Get("Retry-After"), time.Now()); delay > 0 {
			timer := time.NewTimer(delay)
			defer timer.Stop()
			select {
			case <-timer.C:
			case <-ctx.Done():
				return ctx.Err(), false
			}
		}
		return fmt.Errorf("%w: upstream HTTP %d", ErrArtifactDownloadFailed, response.StatusCode), true
	}
	if response.StatusCode != 200 && response.StatusCode != 206 {
		return fmt.Errorf("%w: upstream HTTP %d", ErrArtifactDownloadFailed, response.StatusCode), false
	}
	if encoding := response.Header.Get("Content-Encoding"); encoding != "" && encoding != "identity" {
		return fmt.Errorf("%w: encoded artifact cannot resume safely", ErrArtifactDownloadFailed), false
	}
	var total int64 = response.ContentLength
	if response.StatusCode == 206 {
		start, end, size, valid := parseArtifactRange(response.Header.Get("Content-Range"))
		if offset == 0 || !valid || start != offset || size != meta.Total || response.Header.Get("ETag") != meta.ETag || response.ContentLength >= 0 && response.ContentLength != end-start+1 {
			// Never append an identity-mismatched or malformed partial response.
			if err = os.WriteFile(part+".json", []byte("{}"), 0600); err != nil {
				return err, false
			}
			return fmt.Errorf("%w: range identity mismatch; restart required", ErrArtifactDownloadFailed), true
		}
		total = size
	} else {
		offset = 0
	} // Server ignored Range: truncate, never append its whole body.
	if total > m.MaxBytes || record.Size > 0 && total > 0 && record.Size != total {
		return fmt.Errorf("%w: unexpected artifact size", ErrArtifactDownloadFailed), false
	}
	if err = m.checkArtifactSpace(part, total, offset); err != nil {
		return err, false
	}
	meta = artifactPartial{source, record.SHA256, response.Header.Get("ETag"), total}
	metadata, _ := json.Marshal(meta)
	if err = os.WriteFile(part+".json", metadata, 0600); err != nil {
		return err, false
	}
	flags := os.O_CREATE | os.O_WRONLY
	if offset > 0 {
		flags |= os.O_APPEND
	} else {
		flags |= os.O_TRUNC
	}
	file, err := os.OpenFile(part, flags, 0600)
	if err != nil {
		return fmt.Errorf("%w: staging file unavailable", ErrArtifactDownloadFailed), false
	}
	closed := false
	defer func() {
		if !closed {
			_ = file.Close()
		}
	}()
	var stalled atomic.Bool
	watchdog := time.AfterFunc(idle, func() { stalled.Store(true); cancel() })
	defer watchdog.Stop()
	written := offset
	started := time.Now()
	lastReport := time.Time{}
	buf := make([]byte, 32<<10)
	for {
		n, readErr := response.Body.Read(buf)
		if n > 0 {
			watchdog.Reset(idle)
			if written+int64(n) > m.MaxBytes || total > 0 && written+int64(n) > total {
				return fmt.Errorf("%w: size limit exceeded", ErrArtifactDownloadFailed), false
			}
			m.mu.Lock()
			err = m.checkArtifactSpaceLocked(part, int64(n), 0)
			if err == nil {
				_, err = file.Write(buf[:n])
			}
			m.mu.Unlock()
			if err != nil {
				return fmt.Errorf("%w: staging write or disk capacity failure: %v", ErrArtifactDownloadFailed, err), false
			}
			written += int64(n)
			if time.Since(lastReport) >= time.Second {
				rate := int64(float64(written-offset) / time.Since(started).Seconds())
				if err = reportArtifactProgress(ctx, artifactProgress{Stage: "downloading", DownloadedBytes: written, TotalBytes: total, BytesPerSecond: rate, Attempt: attempt}); err != nil {
					return err, false
				}
				lastReport = time.Now()
			}
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			if ctx.Err() != nil {
				return ctx.Err(), false
			}
			if stalled.Load() {
				return fmt.Errorf("%w: no download progress", ErrArtifactDownloadFailed), true
			}
			return fmt.Errorf("%w: interrupted response body", ErrArtifactDownloadFailed), true
		}
	}
	watchdog.Stop()
	if err = file.Sync(); err != nil {
		return err, false
	}
	if err = file.Close(); err != nil {
		return err, false
	}
	closed = true
	if total > 0 && written != total {
		return fmt.Errorf("%w: incomplete response body", ErrArtifactDownloadFailed), true
	}
	if err = reportArtifactProgress(ctx, artifactProgress{Stage: "verifying_artifact", DownloadedBytes: written, TotalBytes: total, Attempt: attempt}); err != nil {
		return err, false
	}
	if err = VerifyArtifactFile(part, record); err != nil {
		return err, false
	}
	if err = ctx.Err(); err != nil {
		return err, false
	}
	destination := strings.TrimSuffix(part, ".part")
	if !regularArtifactPath(destination) {
		return ErrArtifactPathInvalid, false
	}
	if err = os.Rename(part, destination); err != nil {
		return err, false
	}
	_ = os.Remove(part + ".json") // Only downloader-owned metadata, after verified promotion.
	return nil, false
}

// Never reflect a URL or raw transport error: redirects may contain signed
// credentials. Fixed categories preserve the actionable failure boundary.
func artifactConnectionFailure(err error) string {
	var dns *net.DNSError
	var cert x509.UnknownAuthorityError
	var invalidCert x509.CertificateInvalidError
	var hostCert x509.HostnameError
	var op *net.OpError
	switch {
	case errors.Is(err, ErrArtifactSourceForbidden):
		return "redirect source rejected by trusted-source policy"
	case errors.Is(err, context.Canceled):
		return "request cancelled"
	case errors.As(err, &dns):
		return "DNS resolution failed"
	case errors.As(err, &cert), errors.As(err, &invalidCert), errors.As(err, &hostCert):
		return "TLS certificate verification failed"
	case strings.Contains(err.Error(), "timeout awaiting response headers"):
		return "response-header timeout"
	case errors.As(err, &op) && op.Op == "dial":
		return "network connection failed"
	case errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF):
		return "upstream closed connection before response"
	case errors.Is(err, context.DeadlineExceeded):
		return "request deadline exceeded"
	default:
		return "connection or response-header failure"
	}
}

func artifactRetryAfter(value string, now time.Time) time.Duration {
	var delay time.Duration
	if seconds, err := strconv.ParseInt(value, 10, 32); err == nil {
		delay = time.Duration(seconds) * time.Second
	} else if date, err := http.ParseTime(value); err == nil {
		delay = date.Sub(now)
	}
	if delay < 0 {
		return 0
	}
	if delay > 30*time.Second {
		return 30 * time.Second
	}
	return delay
}

func (m *ArtifactManager) checkArtifactSpace(part string, expected, offset int64) error {
	// Cache size and filesystem safety remain hard limits, including partials.
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.checkArtifactSpaceLocked(part, expected, offset)
}
func (m *ArtifactManager) checkArtifactSpaceLocked(part string, expected, offset int64) error {
	entries, err := os.ReadDir(m.Root)
	if err != nil {
		return err
	}
	var used int64
	for _, entry := range entries {
		info, err := entry.Info()
		if err == nil && info.Mode().IsRegular() {
			used += info.Size()
		}
	}
	additional := expected - offset
	if additional < 0 {
		additional = 0
	}
	if expected <= 0 {
		additional = 32 << 10
	}
	if used+additional > m.MaxBytes {
		return fmt.Errorf("%w: artifact cache capacity exceeded", ErrArtifactDownloadFailed)
	}
	available, err := artifactAvailableBytes(filepath.Dir(part))
	if err != nil {
		return err
	}
	if available < additional+(64<<20) {
		return fmt.Errorf("%w: insufficient filesystem space (64 MiB reserve required)", ErrArtifactDownloadFailed)
	}
	return nil
}
