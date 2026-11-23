package fileaccess

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"strings"
)

// Archive limits keep one request bounded in time and disk use: a request
// stops instead of filling the disk or walking a huge tree.
const (
	ArchiveMaxEntries = 50000
	ArchiveMaxBytes   = 4 << 30
)

var (
	ErrArchiveFormat  = errors.New("unsupported archive format; use .zip, .tar.gz, .tgz or .tar")
	ErrArchiveExists  = errors.New("target already exists")
	ErrArchiveLimit   = errors.New("archive exceeds the size or entry limit")
	ErrArchiveUnsafe  = errors.New("archive contains an unsafe path")
	ErrArchiveSources = errors.New("archive sources are invalid")
)

// ArchiveFile is an open file on either a local disk or SFTP.
type ArchiveFile interface {
	io.ReadWriteCloser
	io.ReaderAt
	io.Seeker
}

// ArchiveFS abstracts the two transports (local os, SFTP). Paths use
// forward slashes inside archives; Join builds host paths.
type ArchiveFS interface {
	Lstat(name string) (fs.FileInfo, error)
	ReadDir(name string) ([]fs.FileInfo, error)
	Open(name string) (ArchiveFile, error)
	// CreateExclusive creates a new file and fails if it exists.
	CreateExclusive(name string, perm fs.FileMode) (ArchiveFile, error)
	MkdirAll(name string, perm fs.FileMode) error
	RemoveAll(name string) error
	Join(elem ...string) string
	Base(name string) string
}

// ArchiveResult reports what one operation did.
type ArchiveResult struct {
	Files   int   `json:"files"`
	Dirs    int   `json:"dirs"`
	Bytes   int64 `json:"bytes"`
	Skipped int   `json:"skipped"`
}

// ArchiveFormat reads the format from a file name.
func ArchiveFormat(name string) (string, error) {
	lower := strings.ToLower(name)
	switch {
	case strings.HasSuffix(lower, ".zip"):
		return "zip", nil
	case strings.HasSuffix(lower, ".tar.gz"), strings.HasSuffix(lower, ".tgz"):
		return "tar.gz", nil
	case strings.HasSuffix(lower, ".tar"):
		return "tar", nil
	}
	return "", ErrArchiveFormat
}

type archiveWriter interface {
	dir(name string, info fs.FileInfo) error
	file(name string, info fs.FileInfo, body io.Reader) error
	Close() error
}

type zipArchive struct{ w *zip.Writer }

func (z zipArchive) dir(name string, info fs.FileInfo) error {
	header, err := zip.FileInfoHeader(info)
	if err != nil {
		return err
	}
	header.Name = name + "/"
	_, err = z.w.CreateHeader(header)
	return err
}

func (z zipArchive) file(name string, info fs.FileInfo, body io.Reader) error {
	header, err := zip.FileInfoHeader(info)
	if err != nil {
		return err
	}
	header.Name, header.Method = name, zip.Deflate
	w, err := z.w.CreateHeader(header)
	if err != nil {
		return err
	}
	_, err = io.Copy(w, body)
	return err
}

func (z zipArchive) Close() error { return z.w.Close() }

type tarArchive struct {
	w  *tar.Writer
	gz *gzip.Writer
}

func (t tarArchive) dir(name string, info fs.FileInfo) error {
	return t.w.WriteHeader(&tar.Header{Typeflag: tar.TypeDir, Name: name + "/", Mode: int64(info.Mode().Perm()), ModTime: info.ModTime()})
}

func (t tarArchive) file(name string, info fs.FileInfo, body io.Reader) error {
	if err := t.w.WriteHeader(&tar.Header{Typeflag: tar.TypeReg, Name: name, Mode: int64(info.Mode().Perm()), Size: info.Size(), ModTime: info.ModTime()}); err != nil {
		return err
	}
	_, err := io.CopyN(t.w, body, info.Size())
	return err
}

func (t tarArchive) Close() error {
	err := t.w.Close()
	if t.gz != nil {
		if closeErr := t.gz.Close(); err == nil {
			err = closeErr
		}
	}
	return err
}

// CreateArchive packs sources (files or directories, each stored under its
// own base name) into target. Symlinks and special files are skipped; the
// target is never overwritten and is removed again on failure.
func CreateArchive(fsys ArchiveFS, sources []string, target string) (ArchiveResult, error) {
	var result ArchiveResult
	format, err := ArchiveFormat(target)
	if err != nil {
		return result, err
	}
	if len(sources) == 0 || len(sources) > 1000 {
		return result, ErrArchiveSources
	}
	out, err := fsys.CreateExclusive(target, 0o644)
	if err != nil {
		if _, statErr := fsys.Lstat(target); statErr == nil {
			return result, ErrArchiveExists
		}
		return result, err
	}
	var writer archiveWriter
	switch format {
	case "zip":
		writer = zipArchive{zip.NewWriter(out)}
	case "tar.gz":
		gz := gzip.NewWriter(out)
		writer = tarArchive{w: tar.NewWriter(gz), gz: gz}
	default:
		writer = tarArchive{w: tar.NewWriter(out)}
	}
	fail := func(err error) (ArchiveResult, error) {
		_ = writer.Close()
		_ = out.Close()
		_ = fsys.RemoveAll(target)
		return result, err
	}
	seen := map[string]bool{}
	var add func(hostPath, name string, info fs.FileInfo) error
	add = func(hostPath, name string, info fs.FileInfo) error {
		if result.Files+result.Dirs >= ArchiveMaxEntries {
			return ErrArchiveLimit
		}
		if Forbidden(hostPath) {
			result.Skipped++
			return nil
		}
		switch {
		case info.Mode()&fs.ModeSymlink != 0, !info.IsDir() && !info.Mode().IsRegular():
			result.Skipped++
			return nil
		case info.IsDir():
			if hostPath == target {
				return nil
			}
			if err := writer.dir(name, info); err != nil {
				return err
			}
			result.Dirs++
			children, err := fsys.ReadDir(hostPath)
			if err != nil {
				return err
			}
			for _, child := range children {
				if err := add(fsys.Join(hostPath, child.Name()), name+"/"+child.Name(), child); err != nil {
					return err
				}
			}
			return nil
		}
		if hostPath == target {
			return nil
		}
		result.Bytes += info.Size()
		if result.Bytes > ArchiveMaxBytes {
			return ErrArchiveLimit
		}
		body, err := fsys.Open(hostPath)
		if err != nil {
			return err
		}
		defer body.Close()
		if err := writer.file(name, info, body); err != nil {
			return err
		}
		result.Files++
		return nil
	}
	for _, source := range sources {
		info, err := fsys.Lstat(source)
		if err != nil {
			return fail(err)
		}
		name := fsys.Base(source)
		if name == "" || name == "." || name == "/" || seen[name] {
			return fail(ErrArchiveSources)
		}
		seen[name] = true
		if err := add(source, name, info); err != nil {
			return fail(err)
		}
	}
	if err := writer.Close(); err != nil {
		_ = out.Close()
		_ = fsys.RemoveAll(target)
		return result, err
	}
	if err := out.Close(); err != nil {
		_ = fsys.RemoveAll(target)
		return result, err
	}
	return result, nil
}

// safeEntry cleans an archive member name; it rejects absolute paths, parent
// references and drive letters.
func safeEntry(name string) (string, error) {
	name = strings.ReplaceAll(name, "\\", "/")
	if strings.HasPrefix(name, "/") || (len(name) > 1 && name[1] == ':') {
		return "", ErrArchiveUnsafe
	}
	clean := path.Clean(name)
	if clean == "." || clean == ".." || strings.HasPrefix(clean, "../") {
		return "", ErrArchiveUnsafe
	}
	for _, part := range strings.Split(clean, "/") {
		if part == ".." {
			return "", ErrArchiveUnsafe
		}
	}
	return clean, nil
}

type extractor struct {
	fsys    ArchiveFS
	target  string
	result  ArchiveResult
	created map[string]bool
}

func (e *extractor) count(size int64) error {
	e.result.Bytes += size
	if e.result.Files+e.result.Dirs >= ArchiveMaxEntries || e.result.Bytes > ArchiveMaxBytes {
		return ErrArchiveLimit
	}
	return nil
}

func (e *extractor) mkdir(clean string) error {
	if clean == "." || e.created[clean] {
		return nil
	}
	if err := e.fsys.MkdirAll(e.fsys.Join(append([]string{e.target}, strings.Split(clean, "/")...)...), 0o755); err != nil {
		return err
	}
	e.created[clean] = true
	return nil
}

func (e *extractor) file(clean string, mode fs.FileMode, body io.Reader, size int64) error {
	if err := e.count(max(size, 0)); err != nil {
		return err
	}
	if err := e.mkdir(path.Dir(clean)); err != nil {
		return err
	}
	perm := mode.Perm() & 0o755
	if perm == 0 {
		perm = 0o644
	}
	out, err := e.fsys.CreateExclusive(e.fsys.Join(append([]string{e.target}, strings.Split(clean, "/")...)...), perm|0o600)
	if err != nil {
		return fmt.Errorf("%s: %w", clean, err)
	}
	// The declared size was counted against the limit; never copy more.
	written, err := io.Copy(out, io.LimitReader(body, max(size, 0)+1))
	closeErr := out.Close()
	if err == nil {
		err = closeErr
	}
	if err == nil && written != size {
		err = fmt.Errorf("%s: size mismatch", clean)
	}
	e.result.Files++
	return err
}

// ExtractArchive unpacks archive into target, which must not exist yet and
// is created. Only regular files and directories are extracted; links and
// devices are skipped. On failure the partly written target is removed.
func ExtractArchive(fsys ArchiveFS, archive, target string) (ArchiveResult, error) {
	format, err := ArchiveFormat(archive)
	if err != nil {
		return ArchiveResult{}, err
	}
	if _, err := fsys.Lstat(target); err == nil {
		return ArchiveResult{}, ErrArchiveExists
	}
	in, err := fsys.Open(archive)
	if err != nil {
		return ArchiveResult{}, err
	}
	defer in.Close()
	info, err := fsys.Lstat(archive)
	if err != nil || !info.Mode().IsRegular() {
		return ArchiveResult{}, ErrArchiveSources
	}
	if err := fsys.MkdirAll(target, 0o755); err != nil {
		return ArchiveResult{}, err
	}
	e := &extractor{fsys: fsys, target: target, created: map[string]bool{}}
	if format == "zip" {
		err = e.zip(in, info.Size())
	} else {
		err = e.tar(in, format == "tar.gz")
	}
	if err != nil {
		_ = fsys.RemoveAll(target)
		return e.result, err
	}
	return e.result, nil
}

func (e *extractor) zip(in ArchiveFile, size int64) error {
	reader, err := zip.NewReader(in, size)
	if err != nil {
		return fmt.Errorf("not a valid zip file: %w", err)
	}
	for _, member := range reader.File {
		clean, err := safeEntry(member.Name)
		if err != nil {
			return err
		}
		mode := member.Mode()
		switch {
		case mode.IsDir() || strings.HasSuffix(member.Name, "/"):
			if err := e.count(0); err != nil {
				return err
			}
			if err := e.mkdir(clean); err != nil {
				return err
			}
			e.result.Dirs++
		case mode.IsRegular():
			body, err := member.Open()
			if err != nil {
				return err
			}
			err = e.file(clean, mode, body, int64(member.UncompressedSize64))
			_ = body.Close()
			if err != nil {
				return err
			}
		default:
			e.result.Skipped++
		}
	}
	return nil
}

func (e *extractor) tar(in io.Reader, gzipped bool) error {
	if gzipped {
		gz, err := gzip.NewReader(in)
		if err != nil {
			return fmt.Errorf("not a valid gzip file: %w", err)
		}
		defer gz.Close()
		in = gz
	}
	reader := tar.NewReader(in)
	for {
		header, err := reader.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("not a valid tar file: %w", err)
		}
		if header.Typeflag == tar.TypeXGlobalHeader || header.Typeflag == tar.TypeXHeader {
			continue
		}
		clean, err := safeEntry(header.Name)
		if err != nil {
			return err
		}
		switch header.Typeflag {
		case tar.TypeDir:
			if err := e.count(0); err != nil {
				return err
			}
			if err := e.mkdir(clean); err != nil {
				return err
			}
			e.result.Dirs++
		case tar.TypeReg, tar.TypeRegA:
			if err := e.file(clean, fs.FileMode(header.Mode), reader, header.Size); err != nil {
				return err
			}
		default:
			e.result.Skipped++
		}
	}
}
