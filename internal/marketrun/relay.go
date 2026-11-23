package marketrun

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/market"
	"github.com/dapenginfo/server-panel-v4/internal/netguard"
)

// Relay sends a file the panel downloaded to a host (software.MarketRelay).
type Relay interface {
	Send(ctx context.Context, user hosts.User, host hosts.Host, name, localPath string) error
	Mark(ctx context.Context, user hosts.User, host hosts.Host, name string, data []byte) error
}

// relayLimit bounds one relayed download.
const relayLimit = 8 << 30

var relayClient = &http.Client{
	Transport: &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		DialContext:           netguard.Dialer(20*time.Second, false).DialContext,
		TLSHandshakeTimeout:   20 * time.Second,
		ResponseHeaderTimeout: 60 * time.Second,
		IdleConnTimeout:       90 * time.Second,
	},
	CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) >= 5 {
			return errors.New("too many redirects")
		}
		if req.URL.Scheme != "https" || req.URL.User != nil || !market.RelayHost(req.URL.Hostname()) || (req.URL.Port() != "" && req.URL.Port() != "443") {
			return errors.New("redirect destination not allowed")
		}
		return nil
	},
}

// relayURLs keeps the https URLs on hosts the catalog downloads from.
func relayURLs(fields []string) []string {
	var out []string
	for _, raw := range fields {
		parsed, err := url.Parse(raw)
		if err != nil || parsed.Scheme != "https" || parsed.User != nil || !market.RelayHost(parsed.Hostname()) || (parsed.Port() != "" && parsed.Port() != "443") {
			continue
		}
		out = append(out, raw)
	}
	return out
}

// relay serves one "@@FETCH name url..." request of a market job: the panel
// downloads from the first URL that works and sends the file to the host,
// then NAME.ok with its SHA-256; NAME.fail tells the script it failed.
func (r *Runner) relay(ctx context.Context, user hosts.User, host hosts.Host, request string, log func(stream, message string) error) {
	fields := strings.Fields(request)
	if len(fields) < 2 {
		return
	}
	name, urls := fields[0], relayURLs(fields[1:])
	fail := func(reason string) {
		_ = log("warning", "面板代下载失败 / the panel could not relay it: "+reason)
		if r.Relay != nil {
			_ = r.Relay.Mark(ctx, user, host, name+".fail", []byte(reason))
		}
	}
	if r.Relay == nil {
		_ = log("warning", "面板代下载不可用 / relaying is unavailable")
		return
	}
	if len(urls) == 0 {
		fail("no allowed source")
		return
	}
	file, sum, used, err := relayDownload(ctx, urls, func(message string) { _ = log("system", message) })
	if err != nil {
		fail(err.Error())
		return
	}
	defer os.Remove(file)
	_ = log("system", "面板已下载 "+used+"，正在传给主机 / sending it to the host")
	if err := r.Relay.Send(ctx, user, host, name, file); err != nil {
		fail("transfer: " + err.Error())
		return
	}
	if err := r.Relay.Mark(ctx, user, host, name+".ok", []byte(sum)); err != nil {
		fail("transfer: " + err.Error())
	}
}

func relayDownload(ctx context.Context, urls []string, progress func(string)) (string, string, string, error) {
	var last error
	for _, source := range urls {
		file, sum, err := relayOne(ctx, source, progress)
		if err == nil {
			return file, sum, source, nil
		}
		progress(fmt.Sprintf("面板下载失败 / the panel could not download %s: %v", source, err))
		last = err
	}
	return "", "", "", last
}

func relayOne(ctx context.Context, source string, progress func(string)) (string, string, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, source, nil)
	if err != nil {
		return "", "", err
	}
	request.Header.Set("User-Agent", "server-panel-market-relay")
	response, err := relayClient.Do(request)
	if err != nil {
		return "", "", err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return "", "", fmt.Errorf("HTTP %d", response.StatusCode)
	}
	if response.ContentLength > relayLimit {
		return "", "", errors.New("the file is too large to relay")
	}
	temp, err := os.CreateTemp("", "sp-market-relay-*")
	if err != nil {
		return "", "", err
	}
	keep := false
	defer func() {
		temp.Close()
		if !keep {
			os.Remove(temp.Name())
		}
	}()
	progress("面板正在下载 / the panel is downloading " + source)
	hash := sha256.New()
	// A stalled transfer (no data for two minutes) is abandoned.
	body := &stallReader{reader: response.Body, cancel: response.Body.Close, limit: 2 * time.Minute}
	written, err := io.Copy(io.MultiWriter(temp, hash), io.LimitReader(body, relayLimit+1))
	body.stop()
	if err != nil {
		return "", "", err
	}
	if written > relayLimit {
		return "", "", errors.New("the file is too large to relay")
	}
	if response.ContentLength > 0 && written != response.ContentLength {
		return "", "", errors.New("the download was cut short")
	}
	keep = true
	return temp.Name(), hex.EncodeToString(hash.Sum(nil)), nil
}

// stallReader closes the body when no data arrives for limit.
type stallReader struct {
	reader io.Reader
	cancel func() error
	limit  time.Duration
	timer  *time.Timer
}

func (s *stallReader) Read(p []byte) (int, error) {
	if s.timer == nil {
		s.timer = time.AfterFunc(s.limit, func() { _ = s.cancel() })
	}
	n, err := s.reader.Read(p)
	s.timer.Reset(s.limit)
	return n, err
}

func (s *stallReader) stop() {
	if s.timer != nil {
		s.timer.Stop()
	}
}
