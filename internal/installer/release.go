package installer

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/software"
)

type MirrorSelection struct {
	Profile      string `json:"profile"`
	URL          string `json:"url"`
	Ecosystem    string `json:"ecosystem"`
	FallbackUsed bool   `json:"fallbackUsed"`
}

func DefaultMirrors() *software.MirrorManager {
	return software.NewMirrorManager([]software.MirrorProfile{
		{ID: "cn-aliyun", Ecosystem: "apt", URL: "https://mirrors.aliyun.com", Priority: 10},
		{ID: "cn-tuna", Ecosystem: "apt", URL: "https://mirrors.tuna.tsinghua.edu.cn", Priority: 20},
		{ID: "official", Ecosystem: "apt", URL: "https://archive.ubuntu.com", Priority: 100},
		{ID: "cn-go-proxy", Ecosystem: "go", URL: "https://goproxy.cn", Priority: 10},
		{ID: "npm-taobao", Ecosystem: "npm", URL: "https://registry.npmmirror.com", Priority: 10},
	})
}

func SelectMirror(profiles []software.MirrorProfile, ecosystem, profile string) (MirrorSelection, error) {
	profile = strings.ToUpper(strings.TrimSpace(profile))
	ecosystem = strings.ToLower(strings.TrimSpace(ecosystem))
	manager := software.NewMirrorManager(profiles)
	probes := manager.Probe(context.Background(), ecosystem)
	for _, probe := range probes {
		if profile == "CN_FAST" && strings.EqualFold(probe.Profile.ID, "official") {
			continue
		}
		if profile == "OFFICIAL" && !strings.EqualFold(probe.Profile.ID, "official") {
			continue
		}
		if probe.Reachable {
			return MirrorSelection{Profile: profile, URL: probe.Profile.URL, Ecosystem: ecosystem}, nil
		}
	}
	return MirrorSelection{}, wrap(ErrMirrorUnavailable, "镜像不可用；请明确选择备用官方源", nil)
}

func ValidateReleaseURL(raw string, allowHTTP bool) error {
	return software.ValidateArtifactURL(raw, allowHTTP)
}

func DownloadArtifact(ctx context.Context, source, destination string, expectedSHA256 string, maxBytes int64) (ReleaseArtifact, error) {
	if err := ValidateReleaseURL(source, false); err != nil {
		return ReleaseArtifact{}, wrap(ErrReleaseDownloadFailed, "release 地址被拒绝", err)
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, source, nil)
	if err != nil {
		return ReleaseArtifact{}, wrap(ErrReleaseDownloadFailed, "release 请求无效", err)
	}
	response, err := (&http.Client{Timeout: 2 * time.Minute, CheckRedirect: func(_ *http.Request, _ []*http.Request) error { return fmt.Errorf("release redirect is not allowed") }}).Do(request)
	if err != nil {
		return ReleaseArtifact{}, wrap(ErrReleaseDownloadFailed, "release 下载失败", err)
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return ReleaseArtifact{}, wrap(ErrReleaseDownloadFailed, fmt.Sprintf("release 下载返回 HTTP %d", response.StatusCode), nil)
	}
	if maxBytes > 0 && response.ContentLength > maxBytes {
		return ReleaseArtifact{}, wrap(ErrReleaseDownloadFailed, "release 超出大小限制", nil)
	}
	if err := os.MkdirAll(filepath.Dir(destination), 0o750); err != nil {
		return ReleaseArtifact{}, err
	}
	tmp, err := os.CreateTemp(filepath.Dir(destination), ".release-*.part")
	if err != nil {
		return ReleaseArtifact{}, err
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath)
	_ = tmp.Chmod(0o600)
	reader := io.Reader(response.Body)
	if maxBytes > 0 {
		reader = io.LimitReader(response.Body, maxBytes+1)
	}
	size, copyErr := io.Copy(tmp, reader)
	closeErr := tmp.Close()
	if copyErr != nil {
		return ReleaseArtifact{}, wrap(ErrReleaseDownloadFailed, "release 写入失败", copyErr)
	}
	if closeErr != nil {
		return ReleaseArtifact{}, closeErr
	}
	if maxBytes > 0 && size > maxBytes {
		return ReleaseArtifact{}, wrap(ErrReleaseDownloadFailed, "release 超出大小限制", nil)
	}
	verified, err := VerifyFileSHA256(tmpPath, expectedSHA256, maxBytes)
	if err != nil {
		return ReleaseArtifact{}, err
	}
	if err := os.Rename(tmpPath, destination); err != nil {
		return ReleaseArtifact{}, err
	}
	verified.Path = destination
	return verified, nil
}

func LoadReleaseManifest(path string) (ReleaseManifest, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return ReleaseManifest{}, err
	}
	var manifest ReleaseManifest
	if err := json.Unmarshal(data, &manifest); err != nil {
		return ReleaseManifest{}, err
	}
	if err := manifest.Validate(); err != nil {
		return ReleaseManifest{}, err
	}
	return manifest, nil
}
