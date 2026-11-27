package objstore

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/md5"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/netguard"
)

// S3 is an S3-compatible bucket (AWS S3, MinIO, Aliyun OSS, Tencent
// COS ...) addressed path-style or virtual-hosted.
type S3 struct {
	Endpoint  string // https://s3.example.com
	Region    string
	Bucket    string
	Prefix    string
	AccessKey string
	SecretKey string
	PathStyle bool
	Client    *http.Client
	// LockDays > 0 writes each object under S3 Object Lock retention for
	// that many days in LockMode (GOVERNANCE or COMPLIANCE): until then
	// nobody, the panel included, can delete or overwrite that version.
	LockDays int
	LockMode string
}

// Object Lock modes.
const (
	LockGovernance = "GOVERNANCE"
	LockCompliance = "COMPLIANCE"
)

const PartSize = 16 << 20

var defaultS3Client = &http.Client{
	Timeout: 10 * time.Minute,
	Transport: &http.Transport{
		Proxy:               http.ProxyFromEnvironment,
		DialContext:         netguard.Dialer(30*time.Second, true).DialContext, // admin-chosen target, often LAN MinIO; metadata stays blocked
		TLSHandshakeTimeout: 15 * time.Second,
		MaxIdleConns:        16,
		IdleConnTimeout:     90 * time.Second,
	},
	CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	},
}

func (t S3) ObjectURL(key string, query url.Values) (*url.URL, error) {
	base, err := url.Parse(strings.TrimSuffix(t.Endpoint, "/"))
	if err != nil || (base.Scheme != "https" && base.Scheme != "http") || base.Host == "" {
		return nil, fmt.Errorf("%w: invalid S3 endpoint", ErrInvalid)
	}
	path := "/" + strings.TrimPrefix(key, "/")
	if t.PathStyle {
		path = "/" + t.Bucket + path
		if key == "" {
			path = "/" + t.Bucket // the bucket itself
		}
	} else {
		base.Host = t.Bucket + "." + base.Host
	}
	base.Path = path
	base.RawPath = (&url.URL{Path: path}).EscapedPath()
	base.RawQuery = query.Encode()
	return base, nil
}

func hmacSHA256(key []byte, data string) []byte {
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(data))
	return mac.Sum(nil)
}

// sign adds AWS Signature V4 headers (the payload is not signed, which S3
// and MinIO accept).
func (t S3) sign(request *http.Request, now time.Time) {
	region := regionOr(t.Region)
	amzDate := now.UTC().Format("20060102T150405Z")
	day := amzDate[:8]
	request.Header.Set("x-amz-date", amzDate)
	request.Header.Set("x-amz-content-sha256", "UNSIGNED-PAYLOAD")
	request.Header.Set("Host", request.URL.Host)
	// Every x-amz-* header (and Content-MD5) must be signed.
	names := []string{"host"}
	for name := range request.Header {
		lower := strings.ToLower(name)
		if strings.HasPrefix(lower, "x-amz-") || lower == "content-md5" {
			names = append(names, lower)
		}
	}
	sort.Strings(names)
	var headers strings.Builder
	for _, name := range names {
		headers.WriteString(name + ":" + strings.TrimSpace(request.Header.Get(name)) + "\n")
	}
	// Canonical query: keys sorted, values escaped the AWS way.
	query := request.URL.Query()
	keys := make([]string, 0, len(query))
	for key := range query {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	var parts []string
	for _, key := range keys {
		for _, value := range query[key] {
			parts = append(parts, awsEscape(key)+"="+awsEscape(value))
		}
	}
	path := request.URL.EscapedPath()
	if path == "" {
		path = "/"
	}
	canonical := strings.Join([]string{request.Method, path, strings.Join(parts, "&"), headers.String(), strings.Join(names, ";"), "UNSIGNED-PAYLOAD"}, "\n")
	scope := day + "/" + region + "/s3/aws4_request"
	sum := sha256.Sum256([]byte(canonical))
	toSign := "AWS4-HMAC-SHA256\n" + amzDate + "\n" + scope + "\n" + hex.EncodeToString(sum[:])
	key := hmacSHA256([]byte("AWS4"+t.SecretKey), day)
	key = hmacSHA256(key, region)
	key = hmacSHA256(key, "s3")
	key = hmacSHA256(key, "aws4_request")
	signature := hex.EncodeToString(hmacSHA256(key, toSign))
	request.Header.Set("Authorization", fmt.Sprintf("AWS4-HMAC-SHA256 Credential=%s/%s, SignedHeaders=%s, Signature=%s", t.AccessKey, scope, strings.Join(names, ";"), signature))
}

func awsEscape(value string) string {
	return strings.ReplaceAll(url.QueryEscape(value), "+", "%20")
}

func (t S3) do(ctx context.Context, method, key string, query url.Values, body []byte) (*http.Response, error) {
	return t.doWith(ctx, method, key, query, body, nil)
}

func (t S3) doWith(ctx context.Context, method, key string, query url.Values, body []byte, header http.Header) (*http.Response, error) {
	address, err := t.ObjectURL(key, query)
	if err != nil {
		return nil, err
	}
	var reader io.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	}
	request, err := http.NewRequestWithContext(ctx, method, address.String(), reader)
	if err != nil {
		return nil, err
	}
	if body != nil {
		request.ContentLength = int64(len(body))
	}
	for name, values := range header {
		for _, value := range values {
			request.Header.Add(name, value)
		}
	}
	t.sign(request, time.Now())
	client := t.Client
	if client == nil {
		client = defaultS3Client
	}
	response, err := client.Do(request)
	if err != nil {
		return nil, err
	}
	if response.StatusCode >= 300 {
		data, _ := io.ReadAll(io.LimitReader(response.Body, 4<<10))
		response.Body.Close()
		var failure struct {
			Code    string `xml:"Code"`
			Message string `xml:"Message"`
		}
		_ = xml.Unmarshal(data, &failure)
		return nil, fmt.Errorf("S3 %s %s: HTTP %d %s %s", method, key, response.StatusCode, failure.Code, failure.Message)
	}
	return response, nil
}

func (t S3) key(name string) string {
	return strings.Trim(strings.Trim(t.Prefix, "/")+"/"+strings.TrimPrefix(name, "/"), "/")
}

// s3Writer uploads a stream as a multipart object, part by part, so the
// data never lands on the panel's disk.
type s3Writer struct {
	ctx      context.Context
	target   S3
	key      string
	uploadID string
	buffer   bytes.Buffer
	parts    []string // ETags
	size     int64
	err      error
}

func (t S3) Create(ctx context.Context, name string) (io.WriteCloser, error) {
	key := t.key(name)
	response, err := t.doWith(ctx, http.MethodPost, key, url.Values{"uploads": {""}}, []byte{}, t.lockHeader(time.Now()))
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	var created struct {
		UploadID string `xml:"UploadId"`
	}
	if err := xml.NewDecoder(io.LimitReader(response.Body, 64<<10)).Decode(&created); err != nil || created.UploadID == "" {
		return nil, fmt.Errorf("S3 did not start the upload of %s", key)
	}
	return &s3Writer{ctx: ctx, target: t, key: key, uploadID: created.UploadID}, nil
}

func (w *s3Writer) flush() error {
	if w.buffer.Len() == 0 {
		return nil
	}
	part := strconv.Itoa(len(w.parts) + 1)
	// Object Lock needs Content-MD5 on uploads; it also guards each part.
	sum := md5.Sum(w.buffer.Bytes())
	header := http.Header{"Content-Md5": {base64.StdEncoding.EncodeToString(sum[:])}}
	response, err := w.target.doWith(w.ctx, http.MethodPut, w.key, url.Values{"partNumber": {part}, "uploadId": {w.uploadID}}, w.buffer.Bytes(), header)
	if err != nil {
		return err
	}
	response.Body.Close()
	w.parts = append(w.parts, response.Header.Get("ETag"))
	w.buffer.Reset()
	return nil
}

func (w *s3Writer) Write(data []byte) (int, error) {
	if w.err != nil {
		return 0, w.err
	}
	written := 0
	for len(data) > 0 {
		chunk := min(len(data), PartSize-w.buffer.Len())
		w.buffer.Write(data[:chunk])
		data, written = data[chunk:], written+chunk
		w.size += int64(chunk)
		if w.buffer.Len() >= PartSize {
			if w.err = w.flush(); w.err != nil {
				return written, w.err
			}
		}
	}
	return written, nil
}

// Abort drops the upload: nothing is left at the key.
func (w *s3Writer) Abort(cause error) error {
	if w.err == nil {
		w.err = cause
	}
	return w.Close()
}

// Close completes the upload (or aborts it after an error).
func (w *s3Writer) Close() error {
	if w.err == nil {
		w.err = w.flush()
	}
	if w.err == nil && len(w.parts) == 0 {
		w.err = fmt.Errorf("nothing was written to %s", w.key)
	}
	if w.err != nil {
		if response, err := w.target.do(context.Background(), http.MethodDelete, w.key, url.Values{"uploadId": {w.uploadID}}, nil); err == nil {
			response.Body.Close()
		}
		return w.err
	}
	var body strings.Builder
	body.WriteString("<CompleteMultipartUpload>")
	for index, tag := range w.parts {
		fmt.Fprintf(&body, "<Part><PartNumber>%d</PartNumber><ETag>%s</ETag></Part>", index+1, xmlEscape(tag))
	}
	body.WriteString("</CompleteMultipartUpload>")
	response, err := w.target.do(w.ctx, http.MethodPost, w.key, url.Values{"uploadId": {w.uploadID}}, []byte(body.String()))
	if err != nil {
		_ = w.Abort(err)
		return err
	}
	defer response.Body.Close()
	// S3 can answer 200 with an error document.
	data, _ := io.ReadAll(io.LimitReader(response.Body, 64<<10))
	if bytes.Contains(data, []byte("<Error>")) {
		compErr := fmt.Errorf("S3 could not complete %s: %s", w.key, data)
		_ = w.Abort(compErr)
		return compErr
	}
	return nil
}

func xmlEscape(text string) string {
	var buffer bytes.Buffer
	_ = xml.EscapeText(&buffer, []byte(text))
	return buffer.String()
}

// open reads an object.
func (t S3) Open(ctx context.Context, name string) (io.ReadCloser, error) {
	response, err := t.do(ctx, http.MethodGet, t.key(name), nil, nil)
	if err != nil {
		return nil, err
	}
	return response.Body, nil
}

func (t S3) ObjectSize(ctx context.Context, name string) (int64, error) {
	response, err := t.do(ctx, http.MethodHead, t.key(name), nil, nil)
	if err != nil {
		return 0, err
	}
	defer response.Body.Close()
	if response.ContentLength < 0 {
		return 0, fmt.Errorf("S3 object size is unavailable")
	}
	return response.ContentLength, nil
}

// remove deletes an object (missing objects are fine).
func (t S3) Remove(ctx context.Context, name string) error {
	response, err := t.do(ctx, http.MethodDelete, t.key(name), nil, nil)
	if err != nil {
		if strings.Contains(err.Error(), "HTTP 404") {
			return nil
		}
		return err
	}
	response.Body.Close()
	return nil
}

// lockHeader is the retention a new object gets, if any.
func (t S3) lockHeader(now time.Time) http.Header {
	if t.LockDays <= 0 {
		return nil
	}
	mode := t.LockMode
	if mode != LockCompliance {
		mode = LockGovernance
	}
	until := now.UTC().Add(time.Duration(t.LockDays) * 24 * time.Hour).Format(time.RFC3339)
	return http.Header{"X-Amz-Object-Lock-Mode": {mode}, "X-Amz-Object-Lock-Retain-Until-Date": {until}}
}

// ErrNoObjectLock is a bucket without Object Lock turned on.
var ErrNoObjectLock = fmt.Errorf("%w: Object Lock is not enabled on this bucket; it can only be turned on when the bucket is created (with versioning)", ErrInvalid)

// ObjectLockEnabled asks the bucket whether Object Lock is on.
func (t S3) ObjectLockEnabled(ctx context.Context) (bool, error) {
	bucket := t
	bucket.Prefix = ""
	response, err := bucket.do(ctx, http.MethodGet, "", url.Values{"object-lock": {""}}, nil)
	if err != nil {
		if strings.Contains(err.Error(), "ObjectLockConfigurationNotFound") || strings.Contains(err.Error(), "HTTP 404") {
			return false, nil
		}
		return false, fmt.Errorf("%w: the storage did not answer the Object Lock query, it may not support S3 Object Lock (%v)", ErrInvalid, err)
	}
	defer response.Body.Close()
	var config struct {
		Enabled string `xml:"ObjectLockEnabled"`
	}
	if err := xml.NewDecoder(io.LimitReader(response.Body, 64<<10)).Decode(&config); err != nil {
		return false, fmt.Errorf("S3 answered the Object Lock query with something unreadable")
	}
	return config.Enabled == "Enabled", nil
}

// check writes and deletes a small object to prove the settings work, and
// with LockDays that the bucket really locks objects.
func (t S3) Check(ctx context.Context) error {
	if t.LockDays > 0 {
		enabled, err := t.ObjectLockEnabled(ctx)
		if err != nil {
			return err
		}
		if !enabled {
			return ErrNoObjectLock
		}
		// The test object itself must stay deletable.
		t.LockDays = 0
	}
	writer, err := t.Create(ctx, ".server-panel-check")
	if err != nil {
		return err
	}
	if _, err := writer.Write([]byte("ok")); err != nil {
		return err
	}
	if err := writer.Close(); err != nil {
		return err
	}
	return t.Remove(ctx, ".server-panel-check")
}
