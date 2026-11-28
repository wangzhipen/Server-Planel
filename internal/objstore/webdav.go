package objstore

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/dapenginfo/server-panel-v4/internal/netguard"
)

// WebDAV is a folder on a WebDAV server (Nextcloud, ownCloud, Synology,
// 坚果云, Box, a plain Apache or nginx dav module). URL is the folder the
// copies go into, such as https://dav.example.com/remote.php/dav/files/me/backup.
// Uploads go to a temporary name and are renamed with MOVE when complete, so
// a cut upload never looks like a finished copy.
type WebDAV struct {
	URL      string
	Username string
	Password string
	Client   *http.Client
}

var _ Store = WebDAV{}

func (t WebDAV) base() (*url.URL, error) {
	raw := strings.TrimSpace(t.URL)
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Host == "" || (parsed.Scheme != "https" && parsed.Scheme != "http") || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" {
		return nil, fmt.Errorf("%w: the WebDAV address must look like https://dav.example.com/backup", ErrInvalid)
	}
	parsed.Path = strings.TrimSuffix(parsed.Path, "/")
	parsed.RawPath = ""
	return parsed, nil
}

// Validate checks the folder address without connecting.
func (t WebDAV) Validate() (*url.URL, error) { return t.base() }

// object returns the address of name under the folder; name may hold
// sub-folders ("panel/2026/x.tar.gz").
func (t WebDAV) object(name string) (*url.URL, error) {
	base, err := t.base()
	if err != nil {
		return nil, err
	}
	clean := path.Clean("/" + strings.TrimPrefix(name, "/"))
	if clean == "/" || strings.Contains(name, "..") {
		return nil, fmt.Errorf("%w: object name %q", ErrInvalid, name)
	}
	out := *base
	out.Path = base.Path + clean
	return &out, nil
}

var defaultWebDAVClient = &http.Client{
	// No overall timeout: an upload streams a whole backup. Each request
	// carries the caller's context instead.
	Transport: &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		DialContext:           netguard.Dialer(30*time.Second, true).DialContext, // admin-chosen target, often a LAN NAS; metadata stays blocked
		TLSHandshakeTimeout:   15 * time.Second,
		ResponseHeaderTimeout: 5 * time.Minute,
		MaxIdleConns:          16,
		IdleConnTimeout:       90 * time.Second,
	},
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

func (t WebDAV) client() *http.Client {
	if t.Client != nil {
		return t.Client
	}
	return defaultWebDAVClient
}

func (t WebDAV) request(ctx context.Context, method string, target *url.URL, body io.Reader, header http.Header) (*http.Response, error) {
	request, err := http.NewRequestWithContext(ctx, method, target.String(), body)
	if err != nil {
		return nil, err
	}
	for name, values := range header {
		request.Header[name] = values
	}
	if t.Username != "" || t.Password != "" {
		request.SetBasicAuth(t.Username, t.Password)
	}
	return t.client().Do(request)
}

func webdavError(method string, target *url.URL, response *http.Response) error {
	data, _ := io.ReadAll(io.LimitReader(response.Body, 2<<10))
	response.Body.Close()
	detail := strings.TrimSpace(string(data))
	if len(detail) > 200 || strings.HasPrefix(detail, "<") {
		detail = ""
	}
	switch response.StatusCode {
	case http.StatusUnauthorized, http.StatusForbidden:
		return fmt.Errorf("WebDAV %s %s: HTTP %d, the user name or password is wrong or has no write access", method, target.Path, response.StatusCode)
	case http.StatusInsufficientStorage:
		return fmt.Errorf("WebDAV %s %s: the server is out of space (HTTP 507)", method, target.Path)
	}
	return fmt.Errorf("WebDAV %s %s: HTTP %d %s", method, target.Path, response.StatusCode, detail)
}

// mkdirs creates every missing folder on the way to dir. Folders that exist
// answer 405. Folders above the configured one may belong to someone else
// (a share's root), so only folders inside it must be creatable.
func (t WebDAV) mkdirs(ctx context.Context, dir *url.URL) error {
	base, err := t.base()
	if err != nil {
		return err
	}
	current := *dir
	current.Path = ""
	for _, part := range strings.Split(strings.Trim(dir.Path, "/"), "/") {
		if part == "" {
			continue
		}
		current.Path += "/" + part
		inside := len(current.Path) > len(base.Path)
		folder := current
		folder.Path += "/"
		response, err := t.request(ctx, "MKCOL", &folder, nil, nil)
		if err != nil {
			return err
		}
		switch {
		case response.StatusCode == http.StatusCreated || response.StatusCode == http.StatusOK || response.StatusCode == http.StatusNoContent || response.StatusCode == http.StatusMethodNotAllowed:
			response.Body.Close()
		case response.StatusCode == http.StatusUnauthorized || inside:
			return webdavError("MKCOL", &folder, response)
		default:
			response.Body.Close()
		}
	}
	return nil
}

type webdavWriter struct {
	target WebDAV
	ctx    context.Context
	cancel context.CancelFunc
	pipe   *io.PipeWriter
	done   chan error
	temp   *url.URL
	final  *url.URL
	err    error
	closed bool
}

func (w *webdavWriter) Write(data []byte) (int, error) {
	if w.err != nil {
		return 0, w.err
	}
	n, err := w.pipe.Write(data)
	if err != nil {
		w.err = err
		// The upload ended early: report its own error, which says why.
		if uploadErr := <-w.done; uploadErr != nil {
			w.err = uploadErr
		}
		w.done <- w.err
	}
	return n, w.err
}

// Abort drops the upload and removes the temporary object.
func (w *webdavWriter) Abort(cause error) error {
	if w.err == nil {
		w.err = cause
	}
	return w.Close()
}

func (w *webdavWriter) Close() error {
	if w.closed {
		return w.err
	}
	w.closed = true
	defer w.cancel()
	if w.err != nil {
		w.pipe.CloseWithError(w.err)
	} else {
		w.pipe.Close()
	}
	uploadErr := <-w.done
	if w.err == nil {
		w.err = uploadErr
	}
	if w.err == nil {
		header := http.Header{"Destination": {w.final.String()}, "Overwrite": {"T"}}
		response, err := w.target.request(w.ctx, "MOVE", w.temp, nil, header)
		if err != nil {
			w.err = err
		} else if response.StatusCode == http.StatusCreated || response.StatusCode == http.StatusNoContent || response.StatusCode == http.StatusOK {
			response.Body.Close()
			return nil
		} else {
			w.err = webdavError("MOVE", w.temp, response)
		}
	}
	// Clean only our own temporary object, over a fresh bounded request:
	// the upload's context may already be cancelled.
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	// The server may still be in the cut-off PUT: the object is then locked, or
	// not there yet, so a refusal and the first "not found" are tried again.
	for attempt, missing := 0, 0; attempt < 5 && missing < 2; attempt++ {
		if attempt > 0 {
			time.Sleep(200 * time.Millisecond)
		}
		response, err := w.target.request(ctx, http.MethodDelete, w.temp, nil, nil)
		if err != nil {
			break
		}
		response.Body.Close()
		if response.StatusCode < 300 {
			break
		}
		if response.StatusCode == http.StatusNotFound {
			missing++
		}
	}
	return w.err
}

func (t WebDAV) Create(ctx context.Context, name string) (io.WriteCloser, error) {
	final, err := t.object(name)
	if err != nil {
		return nil, err
	}
	dir := *final
	dir.Path = path.Dir(final.Path)
	if err := t.mkdirs(ctx, &dir); err != nil {
		return nil, fmt.Errorf("cannot create %s on the WebDAV server: %w", dir.Path, err)
	}
	temp := *final
	temp.Path = final.Path + ".part-" + uuid.NewString()
	uploadCtx, cancel := context.WithCancel(ctx)
	reader, writer := io.Pipe()
	done := make(chan error, 1)
	go func() {
		response, err := t.request(uploadCtx, http.MethodPut, &temp, reader, http.Header{"Content-Type": {"application/octet-stream"}})
		if err != nil {
			reader.CloseWithError(err)
			done <- err
			return
		}
		if response.StatusCode != http.StatusCreated && response.StatusCode != http.StatusNoContent && response.StatusCode != http.StatusOK {
			err = webdavError("PUT", &temp, response)
			reader.CloseWithError(err)
			done <- err
			return
		}
		response.Body.Close()
		done <- nil
	}()
	return &webdavWriter{target: t, ctx: ctx, cancel: cancel, pipe: writer, done: done, temp: &temp, final: final}, nil
}

func (t WebDAV) Open(ctx context.Context, name string) (io.ReadCloser, error) {
	target, err := t.object(name)
	if err != nil {
		return nil, err
	}
	response, err := t.request(ctx, http.MethodGet, target, nil, nil)
	if err != nil {
		return nil, err
	}
	if response.StatusCode != http.StatusOK {
		return nil, webdavError("GET", target, response)
	}
	return response.Body, nil
}

type davMultistatus struct {
	Responses []struct {
		Props []struct {
			Length string    `xml:"prop>getcontentlength"`
			Type   *struct{} `xml:"prop>resourcetype>collection"`
		} `xml:"propstat"`
	} `xml:"response"`
}

func (t WebDAV) ObjectSize(ctx context.Context, name string) (int64, error) {
	target, err := t.object(name)
	if err != nil {
		return 0, err
	}
	body := strings.NewReader(`<?xml version="1.0"?><d:propfind xmlns:d="DAV:"><d:prop><d:getcontentlength/><d:resourcetype/></d:prop></d:propfind>`)
	response, err := t.request(ctx, "PROPFIND", target, body, http.Header{"Depth": {"0"}, "Content-Type": {"application/xml"}})
	if err != nil {
		return 0, err
	}
	if response.StatusCode == http.StatusNotFound {
		response.Body.Close()
		return 0, fmt.Errorf("remote object %s does not exist", target.Path)
	}
	if response.StatusCode != http.StatusMultiStatus {
		return 0, webdavError("PROPFIND", target, response)
	}
	defer response.Body.Close()
	var parsed davMultistatus
	if err := xml.NewDecoder(io.LimitReader(response.Body, 1<<20)).Decode(&parsed); err != nil {
		return 0, fmt.Errorf("WebDAV PROPFIND %s: unreadable answer: %w", target.Path, err)
	}
	for _, item := range parsed.Responses {
		for _, prop := range item.Props {
			if prop.Type != nil {
				return 0, errors.New("remote object is not a regular file")
			}
			if prop.Length != "" {
				return strconv.ParseInt(strings.TrimSpace(prop.Length), 10, 64)
			}
		}
	}
	return 0, fmt.Errorf("WebDAV PROPFIND %s: no size in the answer", target.Path)
}

func (t WebDAV) Remove(ctx context.Context, name string) error {
	target, err := t.object(name)
	if err != nil {
		return err
	}
	response, err := t.request(ctx, http.MethodDelete, target, nil, nil)
	if err != nil {
		return err
	}
	if response.StatusCode == http.StatusNotFound || response.StatusCode < 300 {
		response.Body.Close()
		return nil
	}
	return webdavError("DELETE", target, response)
}

func (t WebDAV) Check(ctx context.Context) error {
	if _, err := t.base(); err != nil {
		return err
	}
	return checkStore(ctx, t)
}

// checkStore writes, reads back and removes a small object.
func checkStore(ctx context.Context, store Store) error {
	const name = ".server-panel-check"
	writer, err := store.Create(ctx, name)
	if err != nil {
		return err
	}
	if _, err := writer.Write([]byte("ok")); err != nil {
		_ = Abort(writer, err)
		return err
	}
	if err := writer.Close(); err != nil {
		return err
	}
	reader, err := store.Open(ctx, name)
	if err != nil {
		return fmt.Errorf("the test object was written but cannot be read back: %w", err)
	}
	data, err := io.ReadAll(io.LimitReader(reader, 16))
	reader.Close()
	if err != nil || string(data) != "ok" {
		return fmt.Errorf("the test object reads back wrong (%q)", data)
	}
	return store.Remove(ctx, name)
}
