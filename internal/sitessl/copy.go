package sitessl

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"
)

// A certificate can be copied to other sites, on the same host or others
// (a wildcard certificate covers every subdomain). The copies are linked to
// their source and refreshed each time the source is renewed.

// Target is one site to copy a certificate to.
type Target struct {
	HostID string `json:"hostId"`
	Domain string `json:"domain"`
}

// CopyResult is the outcome for one target.
type CopyResult struct {
	Target
	ID    string `json:"id,omitempty"`
	Error string `json:"error,omitempty"`
}

const copySplit = "__SP_KEY__"

// readPair fetches a site's installed chain and key from its host.
func (s *Service) readPair(ctx context.Context, cert Cert) (string, string, error) {
	script := fmt.Sprintf(`K=%s/%s; [ -f "$K/fullchain.pem" ] && [ -f "$K/key.pem" ] || { echo "__FAILED__ no certificate on the host"; exit 0; }
cat "$K/fullchain.pem"; echo; echo %s; cat "$K/key.pem"`, sslRoot, slugOf(cert.Domain), copySplit)
	output, err := s.run(ctx, cert.HostID, script, 30*time.Second)
	if err != nil {
		return "", "", err
	}
	chain, key, ok := strings.Cut(output, copySplit)
	if !ok {
		return "", "", errors.New("无法读取主机上的证书文件")
	}
	start := strings.Index(chain, "-----BEGIN CERTIFICATE-----")
	if start < 0 {
		return "", "", errors.New("无法读取主机上的证书文件")
	}
	return strings.TrimSpace(chain[start:]), strings.TrimSpace(key), nil
}

// Copy installs the certificate of source on each target and links them.
func (s *Service) Copy(ctx context.Context, sourceID string, targets []Target) ([]CopyResult, error) {
	if err := s.ready(); err != nil {
		return nil, err
	}
	source, err := s.Store.Get(ctx, sourceID)
	if err != nil {
		return nil, err
	}
	if source.NotAfter == "" || source.State == "issuing" {
		return nil, invalid("这张证书还没有签发完成")
	}
	if source.CopyOf != "" {
		return nil, invalid("这是复制来的证书，请从源证书 %s 复制", source.CopyOf)
	}
	if len(targets) == 0 || len(targets) > 50 {
		return nil, invalid("请选择 1–50 个目标网站")
	}
	chain, key, err := s.readPair(ctx, source)
	if err != nil {
		return nil, err
	}
	results := []CopyResult{}
	for _, target := range targets {
		result := CopyResult{Target: target}
		domain, err := normalizeDomain(target.Domain)
		if err == nil && certID(target.HostID, domain) == source.ID {
			err = invalid("目标就是源证书所在的网站")
		}
		if err == nil {
			result.ID, err = s.installCopy(ctx, source, target.HostID, domain, chain, key)
		}
		if err != nil {
			result.Error = acmeText(err)
		} else if !contains(source.CopiedTo, result.ID) {
			source.CopiedTo = append(source.CopiedTo, result.ID)
		}
		results = append(results, result)
	}
	if latest, err := s.Store.Get(ctx, source.ID); err == nil {
		latest.CopiedTo = source.CopiedTo
		_ = s.Store.Save(ctx, latest)
	}
	return results, nil
}

func contains(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}

func (s *Service) installCopy(ctx context.Context, source Cert, hostID, domain, chain, key string) (string, error) {
	options := Options{ForceHTTPS: source.ForceHTTPS, HSTS: source.HSTS}
	if existing, err := s.Store.Get(ctx, certID(hostID, domain)); err == nil {
		// Keep the target's own HTTPS behaviour when it already had one.
		options.ForceHTTPS, options.HSTS = existing.ForceHTTPS, existing.HSTS
		if existing.Source == "letsencrypt" && existing.AutoRenew && existing.CopyOf == "" {
			return "", invalid("这个网站有自己的自动续期证书，请先关闭它的自动续期")
		}
	}
	cert, err := s.Upload(ctx, hostID, domain, chain, key, options)
	if err != nil {
		return "", err
	}
	cert.Source, cert.CopyOf = "copy", source.ID
	return cert.ID, s.Store.Save(ctx, cert)
}

// syncCopies pushes a renewed certificate to its copies. A copy whose site
// is gone or that was replaced by its own certificate is unlinked.
func (s *Service) syncCopies(ctx context.Context, source Cert) {
	if len(source.CopiedTo) == 0 {
		return
	}
	chain, key, err := s.readPair(ctx, source)
	if err != nil {
		log.Printf("site ssl: read %s for its copies: %v", source.ID, err)
		return
	}
	kept := []string{}
	failed := []string{}
	for _, id := range source.CopiedTo {
		copyCert, err := s.Store.Get(ctx, id)
		if err != nil || copyCert.CopyOf != source.ID {
			continue
		}
		kept = append(kept, id)
		if _, err := s.installCopy(ctx, source, copyCert.HostID, copyCert.Domain, chain, key); err != nil {
			failed = append(failed, fmt.Sprintf("%s（%s）：%s", copyCert.Domain, s.hostName(copyCert.HostID), acmeText(err)))
			copyCert.LastError, copyCert.UpdatedAt = "同步源证书失败："+acmeText(err), stamp(s.now())
			_ = s.Store.Save(ctx, copyCert)
		}
	}
	if latest, err := s.Store.Get(ctx, source.ID); err == nil {
		latest.CopiedTo = kept
		_ = s.Store.Save(ctx, latest)
	}
	if len(failed) > 0 && s.Notify != nil {
		s.Notify("warning", "证书副本同步失败："+source.Domain, "以下网站没有拿到续期后的证书：\n"+strings.Join(failed, "\n"))
	}
}
