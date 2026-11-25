package panelbackup

import (
	"archive/tar"
	"bufio"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// What deploy/panel-backup.sh puts in a bundle and a rebuild needs.
const (
	BundleDump       = "database.dump"
	BundleEnv        = "etc/server-panel.env"
	BundleSums       = "SHA256SUMS"
	CredentialKeyEnv = "PANEL_CREDENTIAL_ENCRYPTION_KEY"
)

// The certificate pairs Agents trust: the copy upgrade.sh installs under
// /var/lib/server-panel/tls and the one under /etc/server-panel it comes from.
var bundleCertificates = [][2]string{
	{"data/tls/panel.crt", "data/tls/panel.key"},
	{"etc/server-panel/tls-cert.pem", "etc/server-panel/tls-key.pem"},
}

// ErrBundle is a bundle that is not complete enough to rebuild the panel.
var ErrBundle = errors.New("面板备份包不完整")

// Contents is what Unpack found in a bundle. It says whether the credential
// encryption key is present, never what it is.
type Contents struct {
	Files         int      `json:"files"`
	Bytes         int64    `json:"bytes"`
	Checksummed   int      `json:"checksummed"`
	DumpBytes     int64    `json:"dumpBytes"`
	CredentialKey bool     `json:"credentialKey"`
	Certificates  []string `json:"certificates"`
	Dump          string   `json:"-"`
}

// Unpack extracts a plaintext bundle (panel-backup-*.tar.gz) into dir and
// checks it as panel-restore.sh does before a restore: safe paths only, every
// file in SHA256SUMS present and matching, the database dump, the env file
// with the credential encryption key, and at least one certificate pair.
// Links and special files are not extracted (SHA256SUMS lists only regular
// files). limit caps the bytes written, so a damaged or hostile archive
// cannot fill the disk.
func Unpack(ctx context.Context, archive, dir string, limit int64) (Contents, error) {
	contents := Contents{Certificates: []string{}}
	file, err := os.Open(archive)
	if err != nil {
		return contents, err
	}
	defer file.Close()
	compressed, err := gzip.NewReader(bufio.NewReader(file))
	if err != nil {
		return contents, fmt.Errorf("%w: 不是 gzip 压缩的 tar 归档", ErrBundle)
	}
	defer compressed.Close()
	reader := tar.NewReader(compressed)
	files := map[string]string{} // relative name -> sha256
	for {
		if err := ctx.Err(); err != nil {
			return contents, err
		}
		header, err := reader.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return contents, fmt.Errorf("%w: 归档无法读取：%v", ErrBundle, err)
		}
		name, ok := bundleEntryName(header.Name)
		if !ok {
			return contents, fmt.Errorf("%w: 归档包含不安全路径 %q", ErrBundle, header.Name)
		}
		if name == "" {
			continue
		}
		target := filepath.Join(dir, filepath.FromSlash(name))
		switch header.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(target, 0o700); err != nil {
				return contents, err
			}
			continue
		case tar.TypeReg, tar.TypeRegA:
		default:
			continue
		}
		if _, seen := files[name]; seen {
			return contents, fmt.Errorf("%w: 归档里 %s 出现了两次", ErrBundle, name)
		}
		if header.Size < 0 || header.Size > limit-contents.Bytes {
			return contents, fmt.Errorf("%w: 解包后超过 %d 字节上限", ErrBundle, limit)
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
			return contents, err
		}
		out, err := os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err != nil {
			return contents, err
		}
		hash := sha256.New()
		written, copyErr := io.Copy(io.MultiWriter(out, hash), io.LimitReader(reader, header.Size))
		closeErr := out.Close()
		if copyErr != nil {
			return contents, fmt.Errorf("%w: %s 无法解包：%v", ErrBundle, name, copyErr)
		}
		if closeErr != nil {
			return contents, closeErr
		}
		if written != header.Size {
			return contents, fmt.Errorf("%w: %s 被截断", ErrBundle, name)
		}
		contents.Files++
		contents.Bytes += written
		files[name] = hex.EncodeToString(hash.Sum(nil))
	}
	sums, ok := files[BundleSums]
	if !ok || sums == "" {
		return contents, fmt.Errorf("%w: 缺少 %s", ErrBundle, BundleSums)
	}
	listed, err := checkSums(filepath.Join(dir, BundleSums), files)
	if err != nil {
		return contents, err
	}
	contents.Checksummed = listed
	for _, required := range []string{BundleDump, BundleEnv} {
		if _, ok := files[required]; !ok {
			return contents, fmt.Errorf("%w: 缺少 %s", ErrBundle, required)
		}
	}
	contents.Dump = filepath.Join(dir, filepath.FromSlash(BundleDump))
	if info, err := os.Stat(contents.Dump); err == nil {
		contents.DumpBytes = info.Size()
	}
	if contents.DumpBytes == 0 {
		return contents, fmt.Errorf("%w: %s 是空的", ErrBundle, BundleDump)
	}
	if contents.CredentialKey, err = envHasValue(filepath.Join(dir, filepath.FromSlash(BundleEnv)), CredentialKeyEnv); err != nil {
		return contents, err
	}
	if !contents.CredentialKey {
		return contents, fmt.Errorf("%w: server-panel.env 里没有 %s，恢复后已保存的密码将无法解密", ErrBundle, CredentialKeyEnv)
	}
	for _, pair := range bundleCertificates {
		_, hasCert := files[pair[0]]
		_, hasKey := files[pair[1]]
		if !hasCert && !hasKey {
			continue
		}
		if !hasCert || !hasKey {
			return contents, fmt.Errorf("%w: 证书 %s 与私钥 %s 不成对", ErrBundle, pair[0], pair[1])
		}
		if err := checkCertificate(filepath.Join(dir, filepath.FromSlash(pair[0])), filepath.Join(dir, filepath.FromSlash(pair[1]))); err != nil {
			return contents, fmt.Errorf("%w: %s：%v", ErrBundle, pair[0], err)
		}
		contents.Certificates = append(contents.Certificates, pair[0])
	}
	if len(contents.Certificates) == 0 {
		return contents, fmt.Errorf("%w: 没有 Agent 信任的面板证书（data/tls/panel.crt 或 etc/server-panel/tls-cert.pem）", ErrBundle)
	}
	return contents, nil
}

// bundleEntryName returns the slash-separated name of an entry relative to
// the bundle root ("" for the root itself), refusing absolute paths and "..".
func bundleEntryName(raw string) (string, bool) {
	if strings.HasPrefix(raw, "/") || strings.Contains(raw, "\\") {
		return "", false
	}
	for _, part := range strings.Split(raw, "/") {
		if part == ".." {
			return "", false
		}
	}
	name := path.Clean("/" + raw)
	return strings.TrimPrefix(name, "/"), true
}

// checkSums verifies every line of SHA256SUMS ("<hex>  ./name") against the
// files extracted, returning how many it listed.
func checkSums(sumsPath string, files map[string]string) (int, error) {
	raw, err := os.ReadFile(sumsPath)
	if err != nil {
		return 0, err
	}
	listed := 0
	for _, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimRight(line, "\r")
		if strings.TrimSpace(line) == "" {
			continue
		}
		sum, name, ok := strings.Cut(line, "  ")
		if !ok {
			sum, name, ok = strings.Cut(line, " *")
		}
		if !ok || len(sum) != 64 {
			return listed, fmt.Errorf("%w: %s 格式不对", ErrBundle, BundleSums)
		}
		clean, safe := bundleEntryName(name)
		if !safe || clean == "" {
			return listed, fmt.Errorf("%w: %s 包含不安全路径", ErrBundle, BundleSums)
		}
		actual, present := files[clean]
		if !present {
			return listed, fmt.Errorf("%w: %s 列出的 %s 不在归档里", ErrBundle, BundleSums, clean)
		}
		if !strings.EqualFold(actual, sum) {
			return listed, fmt.Errorf("%w: %s 校验和不符", ErrBundle, clean)
		}
		listed++
	}
	if listed == 0 {
		return 0, fmt.Errorf("%w: %s 是空的", ErrBundle, BundleSums)
	}
	return listed, nil
}

// envHasValue reports whether an env file sets name to something non-empty.
// The value itself is never returned.
func envHasValue(file, name string) (bool, error) {
	raw, err := os.ReadFile(file)
	if err != nil {
		return false, err
	}
	found := false
	for _, line := range strings.Split(string(raw), "\n") {
		key, value, ok := strings.Cut(strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), "export ")), "=")
		if !ok || strings.TrimSpace(key) != name {
			continue
		}
		value = strings.TrimSpace(value)
		value = strings.Trim(value, `"'`)
		// The last assignment wins, as it does for systemd and the shell.
		found = value != ""
	}
	return found, nil
}

// checkCertificate makes sure a certificate parses and its key file holds a
// PEM private key. Nothing from either file is returned.
func checkCertificate(certFile, keyFile string) error {
	raw, err := os.ReadFile(certFile)
	if err != nil {
		return err
	}
	block, _ := pem.Decode(raw)
	if block == nil || block.Type != "CERTIFICATE" {
		return errors.New("不是 PEM 证书")
	}
	if _, err := x509.ParseCertificate(block.Bytes); err != nil {
		return errors.New("证书无法解析")
	}
	key, err := os.ReadFile(keyFile)
	if err != nil {
		return err
	}
	keyBlock, _ := pem.Decode(key)
	if keyBlock == nil || !strings.Contains(keyBlock.Type, "PRIVATE KEY") {
		return errors.New("私钥文件不是 PEM 私钥")
	}
	return nil
}
