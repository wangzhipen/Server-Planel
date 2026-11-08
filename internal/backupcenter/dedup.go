package backupcenter

import (
	"archive/tar"
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Deduplicated host-directory backups. The tar stream a host sends is cut into
// content-defined chunks, each kept once under <storage>/.chunks by its SHA-256
// and gzip-compressed. The artifact file itself is a small manifest listing the
// chunks, so a nightly backup of a mostly unchanged directory only adds the
// chunks that changed. The artifact's checksum and size are those of the tar
// stream, which is what verification, offsite copies and downloads reproduce.

const (
	dedupFormat     = "tar.dedup"
	dedupChunkDir   = ".chunks"
	dedupMinChunk   = 256 << 10
	dedupMaxChunk   = 4 << 20
	dedupMask       = 1<<20 - 1 // about 1 MiB on average
	dedupManifestV1 = 1
	dedupMaxEntries = 1 << 22
)

type dedupManifest struct {
	Version int          `json:"version"`
	Size    int64        `json:"size"`
	SHA256  string       `json:"sha256"`
	Chunks  []dedupChunk `json:"chunks"`
}

type dedupChunk struct {
	Hash string `json:"h"`
	Size int64  `json:"n"`
}

type dedupResult struct {
	Size        int64
	SHA256      string
	Chunks      int
	NewChunks   int
	StoredBytes int64
}

var (
	dedupGear = func() (table [256]uint64) {
		for i := range table {
			sum := sha256.Sum256([]byte("server-panel-dedup-gear-" + strconv.Itoa(i)))
			table[i] = binary.LittleEndian.Uint64(sum[:8])
		}
		return table
	}()
	dedupHashPattern = regexp.MustCompile(`^[0-9a-f]{64}$`)
	dedupLocks       sync.Map // storage root -> *sync.RWMutex
	dedupGCPending   sync.Map // storage root -> struct{}
	errNotManifest   = errors.New("not a dedup manifest")
)

// dedupLock serializes chunk collection against writers on one storage root:
// writers share it, collection takes it alone.
func dedupLock(root string) *sync.RWMutex {
	value, _ := dedupLocks.LoadOrStore(filepath.Clean(root), &sync.RWMutex{})
	return value.(*sync.RWMutex)
}

func dedupChunkPath(root, hash string) string {
	return filepath.Join(root, dedupChunkDir, hash[:2], hash)
}

// nextDedupChunk reads one content-defined chunk (gear rolling hash) into buf.
func nextDedupChunk(reader *bufio.Reader, buf []byte) ([]byte, error) {
	buf = buf[:0]
	var hash uint64
	for len(buf) < dedupMaxChunk {
		b, err := reader.ReadByte()
		if err != nil {
			if errors.Is(err, io.EOF) && len(buf) > 0 {
				return buf, nil
			}
			return buf, err
		}
		buf = append(buf, b)
		hash = hash<<1 + dedupGear[b]
		if len(buf) >= dedupMinChunk && hash&dedupMask == 0 {
			break
		}
	}
	return buf, nil
}

// writeDedup chunks a tar stream into the store under root and writes the
// manifest to manifestPath. Chunks already in the store are reused as they are.
func writeDedup(ctx context.Context, root string, source io.Reader, manifestPath string) (dedupResult, error) {
	lock := dedupLock(root)
	lock.RLock()
	defer lock.RUnlock()
	whole := sha256.New()
	reader := bufio.NewReaderSize(io.TeeReader(source, whole), 1<<20)
	manifest := dedupManifest{Version: dedupManifestV1, Chunks: []dedupChunk{}}
	result := dedupResult{}
	buf := make([]byte, 0, dedupMaxChunk)
	var compressed bytes.Buffer
	for {
		if err := ctx.Err(); err != nil {
			return dedupResult{}, err
		}
		chunk, err := nextDedupChunk(reader, buf)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return dedupResult{}, err
		}
		if len(manifest.Chunks) >= dedupMaxEntries {
			return dedupResult{}, fmt.Errorf("%w: archive is too large to deduplicate", ErrInvalid)
		}
		sum := sha256.Sum256(chunk)
		hash := hex.EncodeToString(sum[:])
		manifest.Chunks = append(manifest.Chunks, dedupChunk{Hash: hash, Size: int64(len(chunk))})
		manifest.Size += int64(len(chunk))
		path := dedupChunkPath(root, hash)
		if info, statErr := os.Lstat(path); statErr == nil && info.Mode().IsRegular() {
			continue
		}
		compressed.Reset()
		zw, _ := gzip.NewWriterLevel(&compressed, gzip.BestSpeed)
		if _, err = zw.Write(chunk); err == nil {
			err = zw.Close()
		}
		if err != nil {
			return dedupResult{}, err
		}
		if err = writeFileAtomic(path, compressed.Bytes()); err != nil {
			return dedupResult{}, err
		}
		result.NewChunks++
		result.StoredBytes += int64(compressed.Len())
	}
	manifest.SHA256 = hex.EncodeToString(whole.Sum(nil))
	encoded, err := json.Marshal(manifest)
	if err != nil {
		return dedupResult{}, err
	}
	if err = writeFileAtomic(manifestPath, encoded); err != nil {
		return dedupResult{}, err
	}
	result.Size, result.SHA256, result.Chunks = manifest.Size, manifest.SHA256, len(manifest.Chunks)
	return result, nil
}

func writeFileAtomic(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	file, err := os.CreateTemp(filepath.Dir(path), ".dedup-*")
	if err != nil {
		return err
	}
	temp := file.Name()
	_, err = file.Write(data)
	if err == nil {
		err = file.Sync()
	}
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = os.Rename(temp, path)
	}
	if err != nil {
		_ = os.Remove(temp)
	}
	return err
}

func readDedupManifest(path string) (dedupManifest, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return dedupManifest{}, err
	}
	var manifest dedupManifest
	if err := json.Unmarshal(data, &manifest); err != nil || manifest.Version != dedupManifestV1 || !dedupHashPattern.MatchString(manifest.SHA256) {
		return dedupManifest{}, fmt.Errorf("%w: unreadable dedup manifest", ErrChecksum)
	}
	var total int64
	for _, chunk := range manifest.Chunks {
		if !dedupHashPattern.MatchString(chunk.Hash) || chunk.Size <= 0 || chunk.Size > dedupMaxChunk {
			return dedupManifest{}, fmt.Errorf("%w: unreadable dedup manifest", ErrChecksum)
		}
		total += chunk.Size
	}
	if total != manifest.Size {
		return dedupManifest{}, fmt.Errorf("%w: dedup manifest sizes disagree", ErrChecksum)
	}
	return manifest, nil
}

// dedupReader streams the tar back from its chunks. Every chunk is checked
// against its hash before any of it is handed out.
type dedupReader struct {
	ctx      context.Context
	root     string
	manifest dedupManifest
	next     int
	current  []byte
}

func openDedup(ctx context.Context, manifestPath string) (*dedupReader, error) {
	manifest, err := readDedupManifest(manifestPath)
	if err != nil {
		return nil, err
	}
	return &dedupReader{ctx: ctx, root: filepath.Dir(manifestPath), manifest: manifest}, nil
}

func (r *dedupReader) Read(p []byte) (int, error) {
	for len(r.current) == 0 {
		if r.next >= len(r.manifest.Chunks) {
			return 0, io.EOF
		}
		if err := r.ctx.Err(); err != nil {
			return 0, err
		}
		chunk := r.manifest.Chunks[r.next]
		data, err := readDedupChunk(r.root, chunk)
		if err != nil {
			return 0, err
		}
		r.current = data
		r.next++
	}
	n := copy(p, r.current)
	r.current = r.current[n:]
	return n, nil
}

func readDedupChunk(root string, chunk dedupChunk) ([]byte, error) {
	file, err := os.Open(dedupChunkPath(root, chunk.Hash))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("%w: chunk %s is missing", ErrChecksum, chunk.Hash[:12])
		}
		return nil, err
	}
	defer file.Close()
	zr, err := gzip.NewReader(file)
	if err != nil {
		return nil, fmt.Errorf("%w: chunk %s is damaged", ErrChecksum, chunk.Hash[:12])
	}
	data, err := io.ReadAll(io.LimitReader(zr, dedupMaxChunk+1))
	if err != nil || int64(len(data)) != chunk.Size {
		return nil, fmt.Errorf("%w: chunk %s is damaged", ErrChecksum, chunk.Hash[:12])
	}
	sum := sha256.Sum256(data)
	if hex.EncodeToString(sum[:]) != chunk.Hash {
		return nil, fmt.Errorf("%w: chunk %s is damaged", ErrChecksum, chunk.Hash[:12])
	}
	return data, nil
}

// verifyDedupContext rebuilds the whole tar, checks it against the artifact
// checksum and reads every entry, like verifyTarGzContext does for tar.gz.
func verifyDedupContext(ctx context.Context, manifestPath, checksum string) error {
	reader, err := openDedup(ctx, manifestPath)
	if err != nil {
		return err
	}
	if !strings.EqualFold(reader.manifest.SHA256, checksum) {
		return ErrChecksum
	}
	whole := sha256.New()
	tee := io.TeeReader(reader, whole)
	archive := tar.NewReader(tee)
	entries := 0
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		_, err := archive.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			if errors.Is(err, ErrChecksum) || errors.Is(err, context.Canceled) {
				return err
			}
			return ErrChecksum
		}
		if _, err := io.Copy(io.Discard, archive); err != nil {
			if errors.Is(err, ErrChecksum) || errors.Is(err, context.Canceled) {
				return err
			}
			return ErrChecksum
		}
		entries++
	}
	if _, err := io.Copy(io.Discard, tee); err != nil {
		return err
	}
	if entries == 0 || !strings.EqualFold(hex.EncodeToString(whole.Sum(nil)), checksum) {
		return ErrChecksum
	}
	return nil
}

// dedupArchive replaces a verified tar.gz from a host with a deduplicated
// manifest at manifestPath. On any failure the tar.gz is left as it was.
func dedupArchive(ctx context.Context, gzPath, manifestPath string) (dedupResult, error) {
	file, err := os.Open(gzPath)
	if err != nil {
		return dedupResult{}, err
	}
	defer file.Close()
	zr, err := gzip.NewReader(file)
	if err != nil {
		return dedupResult{}, err
	}
	defer zr.Close()
	root := filepath.Dir(manifestPath)
	result, err := writeDedup(ctx, root, zr, manifestPath)
	if err == nil {
		err = verifyDedupContext(ctx, manifestPath, result.SHA256)
	}
	if err != nil {
		_ = os.Remove(manifestPath)
		return dedupResult{}, err
	}
	return result, nil
}

// materializeArchive gives the executors a tar.gz to work with. Plain
// artifacts are used in place; deduplicated ones are rebuilt into a temporary
// file next to the manifest, removed by the returned cleanup.
func materializeArchive(ctx context.Context, item Artifact) (string, func(), error) {
	if item.Format != dedupFormat {
		return item.Path, func() {}, nil
	}
	reader, err := openDedup(ctx, item.Path)
	if err != nil {
		return "", func() {}, err
	}
	file, err := os.CreateTemp(filepath.Dir(item.Path), ".dedup-restore-*.tar.gz")
	if err != nil {
		return "", func() {}, err
	}
	temp := file.Name()
	cleanup := func() { _ = os.Remove(temp) }
	zw, _ := gzip.NewWriterLevel(file, gzip.BestSpeed)
	whole := sha256.New()
	_, err = io.Copy(zw, io.TeeReader(reader, whole))
	if closeErr := zw.Close(); err == nil {
		err = closeErr
	}
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err == nil && !strings.EqualFold(hex.EncodeToString(whole.Sum(nil)), item.Checksum) {
		err = ErrChecksum
	}
	if err != nil {
		cleanup()
		return "", func() {}, err
	}
	return temp, cleanup, nil
}

// collectDedupChunks removes chunks no manifest under root refers to. It
// holds the root's lock alone, so no backup is writing chunks meanwhile.
func collectDedupChunks(root string) (removed int, freed int64, err error) {
	lock := dedupLock(root)
	lock.Lock()
	defer lock.Unlock()
	chunkRoot := filepath.Join(root, dedupChunkDir)
	live := map[string]bool{}
	entries, err := os.ReadDir(root)
	if err != nil {
		return 0, 0, err
	}
	cutoff := time.Now().Add(-time.Hour)
	for _, entry := range entries {
		if !entry.Type().IsRegular() {
			continue
		}
		if strings.HasPrefix(entry.Name(), ".dedup-restore-") {
			// A rebuilt archive whose cleanup did not run.
			if info, infoErr := entry.Info(); infoErr == nil && info.ModTime().Before(cutoff) && os.Remove(filepath.Join(root, entry.Name())) == nil {
				removed++
				freed += info.Size()
			}
			continue
		}
		if strings.HasPrefix(entry.Name(), ".") {
			continue
		}
		info, infoErr := entry.Info()
		if infoErr != nil || info.Size() > 64<<20 {
			continue
		}
		manifest, readErr := readDedupManifestQuiet(filepath.Join(root, entry.Name()))
		if errors.Is(readErr, errNotManifest) {
			continue
		}
		if readErr != nil {
			// A manifest that cannot be read might still own chunks; keep all.
			return 0, 0, readErr
		}
		for _, chunk := range manifest.Chunks {
			live[chunk.Hash] = true
		}
	}
	err = filepath.WalkDir(chunkRoot, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil || entry.IsDir() {
			return nil
		}
		name := entry.Name()
		info, infoErr := entry.Info()
		if infoErr != nil {
			return nil
		}
		if strings.HasPrefix(name, ".dedup-") {
			// A temporary file left by an interrupted write.
			if info.ModTime().Before(cutoff) && os.Remove(path) == nil {
				removed++
				freed += info.Size()
			}
			return nil
		}
		if !dedupHashPattern.MatchString(name) || live[name] {
			return nil
		}
		if os.Remove(path) == nil {
			removed++
			freed += info.Size()
		}
		return nil
	})
	return removed, freed, err
}

// readDedupManifestQuiet reads a file only if it starts like a manifest, so
// collection does not load every tar.gz and zip in the storage root.
func readDedupManifestQuiet(path string) (dedupManifest, error) {
	file, err := os.Open(path)
	if err != nil {
		return dedupManifest{}, err
	}
	head := make([]byte, 16)
	n, _ := io.ReadFull(file, head)
	_ = file.Close()
	if !bytes.HasPrefix(head[:n], []byte(`{"version":`)) {
		return dedupManifest{}, errNotManifest
	}
	return readDedupManifest(path)
}

// scheduleDedupCollection runs collection in the background once per burst
// of deletions on a root.
func scheduleDedupCollection(root string) {
	root = filepath.Clean(root)
	if _, busy := dedupGCPending.LoadOrStore(root, struct{}{}); busy {
		return
	}
	go func() {
		time.Sleep(2 * time.Second)
		dedupGCPending.Delete(root)
		_, _, _ = collectDedupChunks(root)
	}()
}

// dedupUsage is the size of the chunk store under root.
func dedupUsage(root string) int64 {
	var total int64
	_ = filepath.WalkDir(filepath.Join(root, dedupChunkDir), func(_ string, entry fs.DirEntry, walkErr error) error {
		if walkErr == nil && !entry.IsDir() {
			if info, err := entry.Info(); err == nil {
				total += info.Size()
			}
		}
		return nil
	})
	return total
}

// dedupFetched turns a tar fetched from an offsite copy back into chunks and
// a manifest at manifestPath, checked against the artifact's checksum.
func dedupFetched(ctx context.Context, tarPath, manifestPath, checksum string) error {
	file, err := os.Open(tarPath)
	if err != nil {
		return err
	}
	defer file.Close()
	// The new manifest replaces the old one only once it checks out. Its
	// interim name has no leading dot, so collection counts its chunks.
	staged := manifestPath + ".fetching"
	result, err := writeDedup(ctx, filepath.Dir(manifestPath), file, staged)
	if err == nil && !strings.EqualFold(result.SHA256, checksum) {
		err = ErrChecksum
	}
	if err == nil {
		err = verifyDedupContext(ctx, staged, checksum)
	}
	if err == nil {
		err = os.Rename(staged, manifestPath)
	}
	if err != nil {
		_ = os.Remove(staged)
	}
	return err
}
