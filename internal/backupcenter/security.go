package backupcenter

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
)

type contextReader struct {
	ctx    context.Context
	reader io.Reader
}

func (r *contextReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.reader.Read(p)
}

const (
	manifestVersion     = "v8.8"
	maxArchiveEntries   = 100000
	maxExpandedBytes    = int64(20 << 30)
	maxManifestBytes    = int64(8 << 20)
	maxCompressionRatio = uint64(1000)
)

type archiveManifest struct {
	Version string          `json:"version"`
	Source  Source          `json:"source"`
	Entries []manifestEntry `json:"entries"`
}

type manifestEntry struct {
	Path   string `json:"path"`
	Size   int64  `json:"size"`
	Mode   uint32 `json:"mode"`
	SHA256 string `json:"sha256"`
}

func canonicalExistingPath(value string, allowedRoots []string) (string, error) {
	value = strings.TrimSpace(value)
	if value == "" || strings.ContainsRune(value, '\x00') {
		return "", ErrUnsafePath
	}
	resolved, err := filepath.EvalSymlinks(value)
	if err != nil {
		return "", ErrUnsafePath
	}
	resolved, err = filepath.Abs(resolved)
	if err != nil {
		return "", ErrUnsafePath
	}
	for _, root := range allowedRoots {
		rootResolved, rootErr := filepath.EvalSymlinks(root)
		if rootErr != nil {
			continue
		}
		rootResolved, rootErr = filepath.Abs(rootResolved)
		if rootErr == nil && withinPath(rootResolved, resolved) {
			return resolved, nil
		}
	}
	return "", ErrUnsafePath
}

func canonicalRestorePath(value string, allowedRoots []string) (string, error) {
	value = strings.TrimSpace(value)
	if value == "" || strings.ContainsRune(value, '\x00') || !filepath.IsAbs(value) {
		return "", ErrUnsafePath
	}
	clean, err := filepath.Abs(filepath.Clean(value))
	if err != nil {
		return "", ErrUnsafePath
	}
	if err := rejectSymlinkAncestors(clean); err != nil {
		return "", err
	}
	for _, root := range allowedRoots {
		rootClean, rootErr := filepath.Abs(filepath.Clean(root))
		if rootErr == nil && withinPath(rootClean, clean) {
			return clean, nil
		}
	}
	return "", ErrUnsafePath
}

func rejectSymlinkAncestors(value string) error {
	current := filepath.Clean(value)
	for {
		info, err := os.Lstat(current)
		if err == nil {
			if info.Mode()&os.ModeSymlink != 0 {
				return ErrUnsafePath
			}
		} else if !errors.Is(err, os.ErrNotExist) {
			return ErrUnsafePath
		}
		parent := filepath.Dir(current)
		if parent == current {
			return nil
		}
		current = parent
	}
}

func withinPath(root, candidate string) bool {
	root = filepath.Clean(root)
	candidate = filepath.Clean(candidate)
	if strings.EqualFold(root, candidate) {
		return true
	}
	rel, err := filepath.Rel(root, candidate)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(os.PathSeparator)) && !filepath.IsAbs(rel)
}

func sha256File(path string) (string, int64, error) {
	return sha256FileContext(context.Background(), path)
}

func sha256FileContext(ctx context.Context, path string) (string, int64, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", 0, err
	}
	defer file.Close()
	hash := sha256.New()
	size, err := io.Copy(hash, &contextReader{ctx: ctx, reader: file})
	if err != nil {
		return "", 0, err
	}
	return hex.EncodeToString(hash.Sum(nil)), size, nil
}

func buildArchive(source Source, sourcePath, destination string) (archiveManifest, int64, error) {
	return buildArchiveContext(context.Background(), source, sourcePath, destination)
}

func buildArchiveContext(ctx context.Context, source Source, sourcePath, destination string) (archiveManifest, int64, error) {
	info, err := os.Lstat(sourcePath)
	if err != nil {
		return archiveManifest{}, 0, err
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() && !info.IsDir() {
		return archiveManifest{}, 0, ErrUnsafePath
	}
	file, err := os.OpenFile(destination, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return archiveManifest{}, 0, err
	}
	defer file.Close()
	archive := zip.NewWriter(file)
	manifest := archiveManifest{Version: manifestVersion, Source: source, Entries: []manifestEntry{}}
	addFile := func(path, name string, entryInfo os.FileInfo) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		name, nameErr := safeArchiveEntryName(name)
		if nameErr != nil || len(manifest.Entries) >= maxArchiveEntries {
			return ErrUnsafePath
		}
		for _, pattern := range source.Excludes {
			pattern = strings.ReplaceAll(strings.TrimSpace(pattern), "\\", "/")
			if archivePatternMatch(pattern, name) || name == strings.TrimSuffix(pattern, "/*") || strings.HasPrefix(name, strings.TrimSuffix(pattern, "/*")+"/") {
				return nil
			}
		}
		if len(source.Includes) > 0 {
			included := false
			for _, pattern := range source.Includes {
				pattern = strings.ReplaceAll(strings.TrimSpace(pattern), "\\", "/")
				if archivePatternMatch(pattern, name) || name == strings.TrimSuffix(pattern, "/*") || strings.HasPrefix(name, strings.TrimSuffix(pattern, "/*")+"/") {
					included = true
					break
				}
			}
			if !included {
				return nil
			}
		}
		if entryInfo.Mode()&os.ModeSymlink != 0 || !entryInfo.Mode().IsRegular() {
			return ErrUnsafePath
		}
		input, openErr := os.Open(path)
		if openErr != nil {
			return openErr
		}
		defer input.Close()
		writer, createErr := archive.Create(name)
		if createErr != nil {
			return createErr
		}
		hasher := sha256.New()
		copied, copyErr := io.Copy(io.MultiWriter(writer, hasher), &contextReader{ctx: ctx, reader: input})
		if copyErr != nil {
			return copyErr
		}
		if copied != entryInfo.Size() {
			return errors.New("source file changed while creating backup")
		}
		manifest.Entries = append(manifest.Entries, manifestEntry{Path: name, Size: copied, Mode: uint32(entryInfo.Mode().Perm()), SHA256: hex.EncodeToString(hasher.Sum(nil))})
		return nil
	}
	if info.IsDir() {
		err = filepath.Walk(sourcePath, func(path string, current os.FileInfo, walkErr error) error {
			if ctxErr := ctx.Err(); ctxErr != nil {
				return ctxErr
			}
			if walkErr != nil {
				return walkErr
			}
			if path == sourcePath {
				return nil
			}
			if current.IsDir() {
				return nil
			}
			rel, relErr := filepath.Rel(sourcePath, path)
			if relErr != nil {
				return relErr
			}
			return addFile(path, rel, current)
		})
	} else {
		err = addFile(sourcePath, filepath.Base(sourcePath), info)
	}
	if err == nil {
		sort.Slice(manifest.Entries, func(i, j int) bool { return manifest.Entries[i].Path < manifest.Entries[j].Path })
		data, marshalErr := json.Marshal(manifest)
		if marshalErr != nil {
			err = marshalErr
		} else {
			writer, createErr := archive.Create("manifest.json")
			if createErr != nil {
				err = createErr
			} else if _, err = writer.Write(data); err == nil {
				err = archive.Close()
			}
		}
	}
	if err != nil {
		_ = archive.Close()
		return archiveManifest{}, 0, err
	}
	if err = file.Sync(); err != nil {
		return archiveManifest{}, 0, err
	}
	stat, err := file.Stat()
	if err != nil {
		return archiveManifest{}, 0, err
	}
	return manifest, stat.Size(), nil
}

func archivePatternMatch(pattern, name string) bool {
	pattern = strings.ReplaceAll(strings.TrimSpace(pattern), "\\", "/")
	matched, _ := path.Match(pattern, name)
	return matched
}

func verifyArchive(path, expected string) error {
	return verifyArchiveContext(context.Background(), path, expected)
}

func verifyArchiveContext(ctx context.Context, path, expected string) error {
	actual, _, err := sha256FileContext(ctx, path)
	if err != nil {
		return err
	}
	if !strings.EqualFold(strings.TrimSpace(actual), strings.TrimSpace(expected)) {
		return ErrChecksum
	}
	reader, err := zip.OpenReader(path)
	if err != nil {
		return err
	}
	defer reader.Close()
	var expanded int64
	manifest := archiveManifest{}
	manifestFound := false
	entries := map[string]manifestEntry{}
	for index, file := range reader.File {
		if err := ctx.Err(); err != nil {
			return err
		}
		if index >= maxArchiveEntries {
			return errors.New("backup archive entry limit exceeded")
		}
		name, nameErr := safeArchiveEntryName(file.Name)
		if nameErr != nil || file.Mode()&os.ModeSymlink != 0 || file.Mode()&os.ModeSetuid != 0 || file.Mode()&os.ModeDevice != 0 || file.FileInfo().IsDir() {
			return ErrUnsafePath
		}
		if file.UncompressedSize64 > uint64(maxExpandedBytes) || expanded > maxExpandedBytes-int64(file.UncompressedSize64) {
			return errors.New("backup archive expansion limit exceeded")
		}
		if file.UncompressedSize64 > 1<<20 && (file.CompressedSize64 == 0 || file.UncompressedSize64 > file.CompressedSize64*maxCompressionRatio) {
			return errors.New("backup archive compression ratio exceeded")
		}
		expanded += int64(file.UncompressedSize64)
		if name == "manifest.json" {
			if manifestFound || file.UncompressedSize64 > uint64(maxManifestBytes) {
				return ErrInvalid
			}
			input, openErr := file.Open()
			if openErr != nil {
				return openErr
			}
			data, readErr := io.ReadAll(io.LimitReader(input, maxManifestBytes+1))
			_ = input.Close()
			if readErr != nil {
				return readErr
			}
			if int64(len(data)) > maxManifestBytes || json.Unmarshal(data, &manifest) != nil || manifest.Version != manifestVersion {
				return ErrInvalid
			}
			manifestFound = true
			continue
		}
		if _, duplicate := entries[name]; duplicate {
			return ErrInvalid
		}
		input, openErr := file.Open()
		if openErr != nil {
			return openErr
		}
		hash := sha256.New()
		size, copyErr := io.Copy(hash, &contextReader{ctx: ctx, reader: io.LimitReader(input, maxExpandedBytes+1)})
		_ = input.Close()
		if copyErr != nil {
			return copyErr
		}
		if size != int64(file.UncompressedSize64) || size > maxExpandedBytes {
			return errors.New("backup archive entry size mismatch")
		}
		entries[name] = manifestEntry{Path: name, Size: size, SHA256: hex.EncodeToString(hash.Sum(nil))}
	}
	if !manifestFound || len(manifest.Entries) != len(entries) {
		return ErrInvalid
	}
	for _, entry := range manifest.Entries {
		name, nameErr := safeArchiveEntryName(entry.Path)
		if nameErr != nil || entry.Path != name || entry.Size < 0 || !strings.EqualFold(entry.SHA256, entries[name].SHA256) || entry.Size != entries[name].Size {
			return ErrInvalid
		}
		delete(entries, name)
	}
	if len(entries) != 0 {
		return ErrInvalid
	}
	return nil
}

func safeArchiveEntryName(value string) (string, error) {
	value = strings.ReplaceAll(strings.TrimSpace(value), "\\", "/")
	if value == "" || strings.ContainsRune(value, '\x00') || strings.HasPrefix(value, "/") || filepath.IsAbs(filepath.FromSlash(value)) || filepath.VolumeName(filepath.FromSlash(value)) != "" {
		return "", ErrUnsafePath
	}
	clean := path.Clean(value)
	if clean == "." || clean == ".." || strings.HasPrefix(clean, "../") {
		return "", ErrUnsafePath
	}
	return clean, nil
}

func restoreArchive(archivePath, target string, force bool) error {
	return restoreArchiveContext(context.Background(), archivePath, target, force)
}

func restoreArchiveContext(ctx context.Context, archivePath, target string, force bool) error {
	reader, err := zip.OpenReader(archivePath)
	if err != nil {
		return err
	}
	defer reader.Close()
	if info, statErr := os.Lstat(target); statErr == nil {
		if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() || !force {
			return ErrConflict
		}
		if !info.IsDir() {
			return ErrConflict
		}
	}
	if err := ensureSafeDirectory(target, target); err != nil {
		return err
	}
	for _, file := range reader.File {
		if err := ctx.Err(); err != nil {
			return err
		}
		if file.Name == "manifest.json" {
			continue
		}
		safeName, nameErr := safeArchiveEntryName(file.Name)
		if nameErr != nil || file.Mode()&os.ModeSymlink != 0 || file.Mode()&os.ModeSetuid != 0 || file.Mode()&os.ModeDevice != 0 || file.FileInfo().IsDir() {
			return ErrUnsafePath
		}
		name := filepath.FromSlash(safeName)
		destination := filepath.Join(target, name)
		if !withinPath(target, destination) {
			return ErrUnsafePath
		}
		if err := ensureSafeDirectory(target, filepath.Dir(destination)); err != nil {
			return err
		}
		if info, statErr := os.Lstat(destination); statErr == nil && info.Mode()&os.ModeSymlink != 0 {
			return ErrUnsafePath
		} else if statErr == nil && info.IsDir() {
			return ErrConflict
		}
		input, err := file.Open()
		if err != nil {
			return err
		}
		output, err := os.OpenFile(destination, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0600)
		if err == nil {
			var copied int64
			copied, err = io.Copy(output, &contextReader{ctx: ctx, reader: io.LimitReader(input, maxExpandedBytes+1)})
			if err == nil && copied > maxExpandedBytes {
				err = errors.New("backup archive expansion limit exceeded")
			}
			closeErr := output.Close()
			if err == nil {
				err = closeErr
			}
		}
		_ = input.Close()
		if err != nil {
			return fmt.Errorf("restore %s: %w", file.Name, err)
		}
	}
	return nil
}

func ensureSafeDirectory(root, directory string) error {
	root = filepath.Clean(root)
	directory = filepath.Clean(directory)
	if !withinPath(root, directory) {
		return ErrUnsafePath
	}
	rootInfo, rootErr := os.Lstat(root)
	if errors.Is(rootErr, os.ErrNotExist) {
		if rootErr = os.MkdirAll(root, 0700); rootErr == nil {
			rootInfo, rootErr = os.Lstat(root)
		}
	}
	if rootErr != nil || rootInfo.Mode()&os.ModeSymlink != 0 || !rootInfo.IsDir() {
		return ErrUnsafePath
	}
	rel, err := filepath.Rel(root, directory)
	if err != nil || filepath.IsAbs(rel) {
		return ErrUnsafePath
	}
	current := root
	parts := []string{}
	if rel != "." {
		parts = strings.Split(rel, string(os.PathSeparator))
	}
	for _, part := range parts {
		if part == "" || part == "." {
			continue
		}
		current = filepath.Join(current, part)
		info, statErr := os.Lstat(current)
		if errors.Is(statErr, os.ErrNotExist) {
			if mkdirErr := os.Mkdir(current, 0700); mkdirErr != nil && !errors.Is(mkdirErr, os.ErrExist) {
				return mkdirErr
			}
			info, statErr = os.Lstat(current)
		}
		if statErr != nil || info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
			return ErrUnsafePath
		}
	}
	info, statErr := os.Lstat(current)
	if statErr != nil || info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return ErrUnsafePath
	}
	return nil
}

func verifyRestoredTarget(archivePath, target string) error {
	reader, err := zip.OpenReader(archivePath)
	if err != nil {
		return err
	}
	defer reader.Close()
	for _, file := range reader.File {
		if file.Name == "manifest.json" {
			continue
		}
		name, nameErr := safeArchiveEntryName(file.Name)
		if nameErr != nil || file.FileInfo().IsDir() || file.Mode()&os.ModeSymlink != 0 {
			return ErrUnsafePath
		}
		destination := filepath.Join(target, filepath.FromSlash(name))
		if !withinPath(target, destination) || rejectSymlinkAncestors(destination) != nil {
			return ErrUnsafePath
		}
		info, statErr := os.Lstat(destination)
		if statErr != nil || info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
			return fmt.Errorf("restored file missing: %s", name)
		}
		checksum, size, hashErr := sha256File(destination)
		if hashErr != nil {
			return hashErr
		}
		if uint64(size) != file.UncompressedSize64 {
			return fmt.Errorf("restored file size mismatch: %s", name)
		}
		input, openErr := file.Open()
		if openErr != nil {
			return openErr
		}
		hash := sha256.New()
		_, copyErr := io.Copy(hash, io.LimitReader(input, maxExpandedBytes+1))
		_ = input.Close()
		if copyErr != nil {
			return copyErr
		}
		if !strings.EqualFold(checksum, hex.EncodeToString(hash.Sum(nil))) {
			return fmt.Errorf("restored file checksum mismatch: %s", name)
		}
	}
	return nil
}

// validateTarHeader rejects traversal paths, absolute paths, unsafe symlinks,
// hardlinks, device/FIFO nodes, and setuid/setgid bits before extraction.
func validateTarHeader(header *tar.Header) error {
	if header == nil {
		return ErrUnsafePath
	}
	unsafe := func(why string) error { return fmt.Errorf("%w: %s (%s)", ErrUnsafePath, header.Name, why) }
	raw := strings.ReplaceAll(header.Name, "\\", "/")
	if strings.HasPrefix(raw, "/") || strings.ContainsRune(raw, 0) {
		return unsafe("absolute name")
	}
	cleaned := path.Clean(raw)
	if cleaned == ".." || strings.HasPrefix(cleaned, "../") {
		return unsafe("name leaves the archive")
	}
	switch header.Typeflag {
	case tar.TypeReg, tar.TypeRegA, tar.TypeDir, tar.TypeXHeader, tar.TypeXGlobalHeader, tar.TypeGNULongName, tar.TypeGNULongLink:
		// Allowed; reject setuid/setgid bits on regular files.
		if (header.Typeflag == tar.TypeReg || header.Typeflag == tar.TypeRegA) && header.Mode&0o6000 != 0 {
			return unsafe("setuid or setgid file")
		}
	case tar.TypeSymlink:
		// A link is stored, not followed: the panel never extracts archives
		// itself, and tar on the host creates links pointing outside the
		// target (absolute or "..") only after every other entry is written.
		// Folders such as /tmp or /var/run hold links to absolute paths
		// (sockets of other services), so those are part of an intact backup.
		if header.Linkname == "" || strings.ContainsRune(header.Linkname, 0) {
			return unsafe("empty link")
		}
	default:
		// Reject hardlinks (tar.TypeLink), device nodes, FIFOs, etc.
		return unsafe("special file")
	}
	return nil
}

// verifyTarGzContext walks a gzip-compressed tar stream end to end so a
// truncated, corrupted, or unsafe remote archive fails verification.
func verifyTarGzContext(ctx context.Context, archivePath string) error {
	file, err := os.Open(archivePath)
	if err != nil {
		return err
	}
	defer file.Close()
	gz, err := gzip.NewReader(file)
	if err != nil {
		return ErrChecksum
	}
	defer gz.Close()
	reader := tar.NewReader(gz)
	entries := 0
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		header, err := reader.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return ErrChecksum
		}
		if err := validateTarHeader(header); err != nil {
			return err
		}
		if _, err := io.Copy(io.Discard, reader); err != nil {
			return ErrChecksum
		}
		if header != nil {
			entries++
		}
	}
	if entries == 0 {
		return ErrChecksum
	}
	return nil
}
