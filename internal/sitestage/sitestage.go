// Package sitestage keeps a staging copy of a static website on its host: the
// files are changed and looked at on a port of their own, then published over
// the live folder, which stays at hand to go back to. The host holds all of
// its state.
package sitestage

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/base64"
	"errors"
	"net/netip"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

var (
	ErrInvalid = errors.New("invalid staging request")
	ErrBusy    = errors.New("这个网站的预发布正在处理，请稍候")
	// ErrDrift: the live site changed since the copy was made.
	ErrDrift = errors.New("正式网站在复制之后被改过，发布会覆盖这些改动")
)

// Change is one file that differs: A added, M changed, D missing in the copy.
type Change struct {
	Kind string `json:"kind"`
	Path string `json:"path"`
}

// Status is a site's staging copy as its host has it.
type Status struct {
	Root        string   `json:"root"`
	SizeKB      int64    `json:"sizeKb"`
	Exists      bool     `json:"exists"`
	Files       string   `json:"files"`
	Port        int      `json:"port"`
	Allow       []string `json:"allow"`
	CreatedAt   string   `json:"createdAt"`
	PublishedAt string   `json:"publishedAt"`
	CanRollback bool     `json:"canRollback"`
	Drift       bool     `json:"drift"`
	ChangeCount int      `json:"changeCount"`
	Changes     []Change `json:"changes"`
}

// Service runs the scripts. Exec runs one as root on a host.
type Service struct {
	Exec func(ctx context.Context, hostID, script string, timeout time.Duration) (string, error)

	mu   sync.Mutex
	busy map[string]bool
}

var slugPattern = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{0,120}[a-z0-9])?$`)

func slugOf(domain string) (string, error) {
	slug := strings.ReplaceAll(strings.ToLower(strings.TrimSpace(domain)), ".", "-")
	if !slugPattern.MatchString(slug) {
		return "", ErrInvalid
	}
	return slug, nil
}

// lock keeps two changes of one site apart.
func (s *Service) lock(key string) (func(), error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.busy[key] {
		return nil, ErrBusy
	}
	if s.busy == nil {
		s.busy = map[string]bool{}
	}
	s.busy[key] = true
	return func() { s.mu.Lock(); delete(s.busy, key); s.mu.Unlock() }, nil
}

func pack(script string) string {
	var packed bytes.Buffer
	writer, _ := gzip.NewWriterLevel(&packed, gzip.BestCompression)
	_, _ = writer.Write([]byte(script))
	_ = writer.Close()
	return `S=""; [ "$(id -u)" = 0 ] || S="sudo -n"; printf %s '` + base64.StdEncoding.EncodeToString(packed.Bytes()) + `' | base64 -d | gzip -dc | $S sh`
}

func (s *Service) run(ctx context.Context, hostID, script string, timeout time.Duration) (string, error) {
	output, err := s.Exec(ctx, hostID, pack(script), timeout)
	output = strings.ReplaceAll(output, "\r", "")
	for _, line := range strings.Split(output, "\n") {
		if reason, ok := strings.CutPrefix(line, "__FAILED__ "); ok {
			return "", failure(reason)
		}
	}
	if strings.Contains("\n"+output, "\n__OK__") {
		return output, nil
	}
	if err == nil {
		err = errors.New("主机没有返回结果，请刷新后查看")
	}
	return "", err
}

func failure(reason string) error {
	switch word, detail, _ := strings.Cut(reason, " "); word {
	case "inactive":
		return errors.New("网站未启用，或不是由面板创建的网站")
	case "nginx-missing":
		return errors.New("这台主机没有安装 Nginx")
	case "dynamic":
		return errors.New("预发布只支持静态网站，反向代理和 PHP 网站不支持")
	case "folder":
		return errors.New("预发布不支持这个网站目录（家目录、系统目录或经过符号链接）")
	case "space":
		return errors.New("磁盘空间不足，没有改动")
	case "big":
		return errors.New("网站目录超过 5 GB，不适合做预发布副本")
	case "copy":
		return errors.New("复制文件失败，没有改动")
	case "port":
		return errors.New("这个端口已被占用，请换一个")
	case "closed":
		return errors.New("Nginx 打不开这个端口，没有改动。开启 SELinux 的主机请用 8008、8009 或 9000")
	case "locked":
		return errors.New("网站目录无法替换（可能是挂载点或开启了防篡改锁定），没有改动")
	case "none":
		return errors.New("没有预发布副本，或没有可以恢复的上一版")
	case "exists":
		return errors.New("这个网站已有预发布副本")
	case "empty":
		return errors.New("预发布副本是空的，没有发布")
	case "drift":
		return ErrDrift
	case "nginx":
		return errors.New("Nginx 拒绝了这次修改，已恢复原配置：" + detail)
	default:
		return errors.New(reason)
	}
}

// Status reads the copy and what differs from the live site.
func (s *Service) Status(ctx context.Context, hostID, domain string) (Status, error) {
	slug, err := slugOf(domain)
	if err != nil {
		return Status{}, err
	}
	output, err := s.run(ctx, hostID, script(slug, statusBody), 2*time.Minute)
	if err != nil {
		return Status{}, err
	}
	return parseStatus(output), nil
}

func parseStatus(output string) Status {
	status := Status{Allow: []string{}, Changes: []Change{}}
	stamp := func(value string) string {
		seconds, err := strconv.ParseInt(strings.TrimSpace(value), 10, 64)
		if err != nil {
			return ""
		}
		return time.Unix(seconds, 0).UTC().Format(time.RFC3339)
	}
	for _, line := range strings.Split(output, "\n") {
		word, value, _ := strings.Cut(line, " ")
		switch word {
		case "ROOT":
			status.Root = value
		case "SIZE":
			status.SizeKB, _ = strconv.ParseInt(value, 10, 64)
		case "FILES":
			status.Exists, status.Files = true, value
		case "PORT":
			status.Port, _ = strconv.Atoi(value)
		case "ALLOW":
			status.Allow = append(status.Allow, value)
		case "CREATED":
			status.CreatedAt = stamp(value)
		case "PUBLISHED":
			status.PublishedAt = stamp(value)
		case "PREVIOUS":
			status.CanRollback = true
		case "DRIFT":
			status.Drift = true
		case "CHANGES":
			status.ChangeCount, _ = strconv.Atoi(strings.TrimSpace(value))
		case "DIFF":
			if kind, path, ok := strings.Cut(value, " "); ok {
				status.Changes = append(status.Changes, Change{Kind: kind, Path: path})
			}
		}
	}
	return status
}

// Request is one change to a staging copy.
type Request struct {
	Action string   `json:"action"` // create | configure | refresh | publish | rollback | remove
	Port   int      `json:"port"`
	Allow  []string `json:"allow"`
	Force  bool     `json:"force"`
}

// Do carries a request out and returns the copy as it is then.
func (s *Service) Do(ctx context.Context, hostID, domain string, request Request) (Status, error) {
	slug, err := slugOf(domain)
	if err != nil {
		return Status{}, err
	}
	var command string
	switch request.Action {
	case "create", "configure":
		allow, err := checkAddress(request)
		if err != nil {
			return Status{}, err
		}
		command = confScript(slug, request.Port, allow, request.Action == "create")
	case "refresh":
		command = refreshScript(slug)
	case "publish":
		command = publishScript(slug, request.Force)
	case "rollback":
		command = script(slug, rollbackBody)
	case "remove":
		command = script(slug, removeBody)
	default:
		return Status{}, ErrInvalid
	}
	unlock, err := s.lock(hostID + "/" + slug)
	if err != nil {
		return Status{}, err
	}
	defer unlock()
	// A copy that has begun is seen through: closing the page must not stop
	// it half way.
	ctx = context.WithoutCancel(ctx)
	if _, err = s.run(ctx, hostID, command, 10*time.Minute); err != nil {
		return Status{}, err
	}
	return s.Status(ctx, hostID, domain)
}

func checkAddress(request Request) ([]string, error) {
	if request.Port < 1024 || request.Port > 65535 || len(request.Allow) > 20 {
		return nil, ErrInvalid
	}
	allow := []string{}
	for _, entry := range request.Allow {
		entry = strings.TrimSpace(entry)
		if entry == "" {
			continue
		}
		if address, err := netip.ParseAddr(entry); err == nil && address.Zone() == "" {
			allow = append(allow, address.String())
			continue
		}
		prefix, err := netip.ParsePrefix(entry)
		if err != nil {
			return nil, ErrInvalid
		}
		allow = append(allow, prefix.Masked().String())
	}
	return allow, nil
}
