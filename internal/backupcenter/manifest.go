package backupcenter

import (
	"archive/tar"
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"math/rand/v2"
	"os"
	"path"
	"sort"
	"strconv"
	"strings"
)

// A drill manifest (design V 5.5) is what a backup held when it was made,
// so a restore can be checked against it: for a database, the tables and
// their approximate row counts; for a directory, how many files it had and
// the hashes of up to 50 sample files. It is kept in the backup's metadata.

const (
	metaDrillManifest = "drillManifest"
	manifestSamples   = 50
	manifestMaxTables = 2000
	// Files larger than this are counted but not sampled.
	manifestSampleLimit = 64 << 20
	// RowTolerance is how far a restored table's row count may be from the
	// recorded one: the recorded count is approximate.
	RowTolerance = 0.05
)

// FileSample is one sampled file, by its path inside the archive.
type FileSample struct {
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
	Size   int64  `json:"size"`
}

// Manifest is what a backup held.
type Manifest struct {
	Kind string `json:"kind"` // database | files
	// Database.
	Engine string           `json:"engine,omitempty"`
	Tables map[string]int64 `json:"tables,omitempty"`
	// Files: the archive's top directory (it holds the backed-up
	// directory's name), the regular files in it and a sample of them.
	Root    string       `json:"root,omitempty"`
	Files   int64        `json:"files,omitempty"`
	Samples []FileSample `json:"samples,omitempty"`
	// From says when it was made: "backup" when the backup was taken,
	// "archive" when it was read from an older backup's archive later.
	From string `json:"from"`
}

// ArtifactManifest is the manifest kept with a backup. ok is false when it
// has none.
func ArtifactManifest(item Artifact) (Manifest, bool) {
	raw := item.Metadata[metaDrillManifest]
	if raw == "" {
		return Manifest{}, false
	}
	var manifest Manifest
	if json.Unmarshal([]byte(raw), &manifest) != nil || manifest.Kind == "" {
		return Manifest{}, false
	}
	return manifest, true
}

// recordDrillManifest adds the manifest to a backup about to be saved. A
// failure only leaves the backup without one.
func recordDrillManifest(ctx context.Context, item *Artifact) {
	if item == nil || (item.Source.Kind != SourceFiles && item.Source.Kind != SourceDatabase) {
		return
	}
	manifest, err := BuildManifest(ctx, *item)
	if err != nil {
		return
	}
	manifest.From = "backup"
	raw, err := json.Marshal(manifest)
	if err != nil || len(raw) > 256<<10 {
		return
	}
	if item.Metadata == nil {
		item.Metadata = map[string]string{}
	}
	item.Metadata[metaDrillManifest] = string(raw)
}

// DrillManifest is the manifest of a backup: the one kept with it, or one
// read from its archive now (and kept from then on).
func (s *Service) DrillManifest(ctx context.Context, item Artifact) (Manifest, error) {
	if manifest, ok := ArtifactManifest(item); ok {
		return manifest, nil
	}
	manifest, err := BuildManifest(ctx, item)
	if err != nil {
		return Manifest{}, err
	}
	manifest.From = "archive"
	if raw, marshalErr := json.Marshal(manifest); marshalErr == nil && len(raw) <= 256<<10 && s.Repository != nil {
		if current, getErr := s.Repository.GetArtifact(ctx, item.ID); getErr == nil {
			if current.Metadata == nil {
				current.Metadata = map[string]string{}
			}
			current.Metadata[metaDrillManifest] = string(raw)
			_ = s.Repository.SaveArtifact(ctx, current)
		}
	}
	return manifest, nil
}

// BuildManifest reads a backup's archive or dump.
func BuildManifest(ctx context.Context, item Artifact) (Manifest, error) {
	switch item.Source.Kind {
	case SourceDatabase:
		file, err := os.Open(item.Path)
		if err != nil {
			return Manifest{}, err
		}
		defer file.Close()
		engine := strings.ToLower(item.Source.Engine)
		if engine == "" {
			engine = strings.ToLower(item.Metadata["engine"])
		}
		var reader io.Reader = file
		if strings.HasSuffix(strings.ToLower(item.Path), ".gz") {
			zipped, err := gzip.NewReader(file)
			if err != nil {
				return Manifest{}, err
			}
			defer zipped.Close()
			reader = zipped
		}
		return DumpManifest(ctx, reader, engine)
	case SourceFiles:
		archive, cleanup, err := materializeArchive(ctx, item)
		if err != nil {
			return Manifest{}, err
		}
		defer cleanup()
		file, err := os.Open(archive)
		if err != nil {
			return Manifest{}, err
		}
		defer file.Close()
		zipped, err := gzip.NewReader(file)
		if err != nil {
			return Manifest{}, err
		}
		defer zipped.Close()
		return TarManifest(ctx, zipped, item.Checksum)
	}
	return Manifest{}, fmt.Errorf("%w: no manifest for this kind of backup", ErrInvalid)
}

// TarManifest counts the regular files of a tar stream and hashes a sample
// of them. The sample is chosen by a reservoir seeded from seed, so the same
// archive always gives the same sample.
func TarManifest(ctx context.Context, stream io.Reader, seed string) (Manifest, error) {
	manifest := Manifest{Kind: "files", Samples: []FileSample{}}
	digest := sha256.Sum256([]byte(seed))
	random := rand.New(rand.NewPCG(uint64FromBytes(digest[:8]), uint64FromBytes(digest[8:16])))
	reader := tar.NewReader(stream)
	seen := int64(0)
	for {
		if err := ctx.Err(); err != nil {
			return Manifest{}, err
		}
		header, err := reader.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return Manifest{}, err
		}
		name := strings.TrimPrefix(path.Clean("/"+header.Name), "/")
		if manifest.Root == "" && name != "" {
			manifest.Root = strings.SplitN(name, "/", 2)[0]
		}
		if header.Typeflag == tar.TypeLink {
			// A hard link comes back as one more regular file.
			manifest.Files++
			continue
		}
		if header.Typeflag != tar.TypeReg {
			continue
		}
		manifest.Files++
		if header.Size > manifestSampleLimit {
			continue
		}
		seen++
		slot := -1
		if len(manifest.Samples) < manifestSamples {
			slot = len(manifest.Samples)
			manifest.Samples = append(manifest.Samples, FileSample{})
		} else if pick := random.Int64N(seen); pick < manifestSamples {
			slot = int(pick)
		}
		if slot < 0 {
			continue
		}
		hash := sha256.New()
		size, err := io.Copy(hash, reader)
		if err != nil {
			return Manifest{}, err
		}
		manifest.Samples[slot] = FileSample{Path: name, SHA256: hex.EncodeToString(hash.Sum(nil)), Size: size}
	}
	sort.Slice(manifest.Samples, func(i, j int) bool { return manifest.Samples[i].Path < manifest.Samples[j].Path })
	return manifest, nil
}

func uint64FromBytes(value []byte) uint64 {
	out := uint64(0)
	for _, b := range value {
		out = out<<8 | uint64(b)
	}
	return out
}

// DumpManifest lists the tables of a plain SQL dump with their approximate
// row counts: MySQL and MariaDB extended INSERTs (rows counted by their
// "),(" separators) and PostgreSQL COPY blocks (one row per line).
func DumpManifest(ctx context.Context, stream io.Reader, engine string) (Manifest, error) {
	manifest := Manifest{Kind: "database", Engine: engine, Tables: map[string]int64{}}
	reader := bufio.NewReaderSize(stream, 1<<20)
	copying := ""
	lineStart := true
	current := ""
	lines := 0
	for {
		fragment, isPrefix, err := reader.ReadLine()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return Manifest{}, err
		}
		if lines++; lines%10000 == 0 && ctx.Err() != nil {
			return Manifest{}, ctx.Err()
		}
		if lineStart {
			current = ""
			switch {
			case copying != "":
				if bytes.Equal(fragment, []byte(`\.`)) {
					copying = ""
				} else {
					manifest.Tables[copying]++
				}
			case bytes.HasPrefix(fragment, []byte("CREATE TABLE ")):
				if name := dumpTableName(string(fragment[len("CREATE TABLE "):])); name != "" && len(manifest.Tables) < manifestMaxTables {
					if _, ok := manifest.Tables[name]; !ok {
						manifest.Tables[name] = 0
					}
				}
			case bytes.HasPrefix(fragment, []byte("INSERT INTO ")):
				if name := dumpTableName(string(fragment[len("INSERT INTO "):])); name != "" {
					if _, ok := manifest.Tables[name]; ok {
						current = name
						manifest.Tables[name]++
						manifest.Tables[name] += int64(bytes.Count(fragment, []byte("),(")))
					}
				}
			case bytes.HasPrefix(fragment, []byte("COPY ")) && bytes.HasSuffix(fragment, []byte("FROM stdin;")):
				if name := dumpTableName(string(fragment[len("COPY "):])); name != "" {
					if _, ok := manifest.Tables[name]; !ok && len(manifest.Tables) < manifestMaxTables {
						manifest.Tables[name] = 0
					}
					if _, ok := manifest.Tables[name]; ok {
						copying = name
					}
				}
			}
		} else if current != "" {
			manifest.Tables[current] += int64(bytes.Count(fragment, []byte("),(")))
		}
		lineStart = !isPrefix
	}
	return manifest, nil
}

// dumpTableName reads the table name at the start of the text, without
// quotes or the public schema: `orders` (, "public"."orders", public.orders.
func dumpTableName(text string) string {
	text = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(text), "IF NOT EXISTS "))
	end := strings.IndexAny(text, " (")
	if end < 0 {
		end = len(text)
	}
	name := strings.NewReplacer("`", "", `"`, "").Replace(text[:end])
	if index := strings.LastIndex(name, "."); index >= 0 {
		schema := name[:index]
		if schema != "public" {
			return ""
		}
		name = name[index+1:]
	}
	if name == "" || len(name) > 128 {
		return ""
	}
	return name
}

// TableCheck compares the tables found after a restore with the manifest.
// Every table must be there; a row count may differ by RowTolerance (an
// empty table must stay empty). At most limit tables are compared, chosen
// by name so the same ones are checked each time.
func TableCheck(want map[string]int64, got map[string]int64, limit int) []DrillStep {
	names := make([]string, 0, len(want))
	for name := range want {
		names = append(names, name)
	}
	sort.Strings(names)
	missing := []string{}
	for _, name := range names {
		if _, ok := got[name]; !ok {
			missing = append(missing, name)
		}
	}
	steps := []DrillStep{}
	if len(missing) > 0 {
		shown := missing
		if len(shown) > 10 {
			shown = shown[:10]
		}
		steps = append(steps, DrillStep{Name: "表清单与备份时一致", Detail: "缺少 " + strconv.Itoa(len(missing)) + " 张表：" + strings.Join(shown, "、"), Key: "tablesMissing", Params: map[string]string{"n": strconv.Itoa(len(missing)), "tables": strings.Join(shown, ", ")}})
	} else {
		steps = append(steps, DrillStep{Name: "表清单与备份时一致", OK: true, Detail: strconv.Itoa(len(names)) + " 张表", Key: "tablesPresent", Params: map[string]string{"n": strconv.Itoa(len(names))}})
	}
	if limit <= 0 {
		limit = 20
	}
	compared, off := 0, []string{}
	offParams := []string{}
	for _, name := range names {
		actual, ok := got[name]
		if !ok || compared >= limit {
			continue
		}
		compared++
		expected := want[name]
		if !RowsWithin(expected, actual) {
			off = append(off, fmt.Sprintf("%s %d → %d", name, expected, actual))
			offParams = append(offParams, fmt.Sprintf("%s %d → %d", name, expected, actual))
		}
	}
	if len(off) > 0 {
		steps = append(steps, DrillStep{Name: "行数与备份时相符", Detail: strings.Join(off, "；"), Key: "rowsOff", Params: map[string]string{"tables": strings.Join(offParams, "; "), "n": strconv.Itoa(len(off))}})
	} else {
		steps = append(steps, DrillStep{Name: "行数与备份时相符", OK: true, Detail: "抽查 " + strconv.Itoa(compared) + " 张表，误差在 ±5% 内", Key: "rowsMatch", Params: map[string]string{"n": strconv.Itoa(compared)}})
	}
	return steps
}

// RowsWithin reports whether a restored row count matches a recorded one.
func RowsWithin(expected, actual int64) bool {
	if expected == 0 {
		return actual == 0
	}
	return math.Abs(float64(actual-expected)) <= math.Ceil(float64(expected)*RowTolerance)
}

// FileCheck compares a restored directory with the manifest: the number of
// regular files and the hashes of the samples (path → sha256, "" when the
// file is missing).
func FileCheck(want Manifest, files int64, hashes map[string]string) []DrillStep {
	steps := []DrillStep{}
	if files == want.Files {
		steps = append(steps, DrillStep{Name: "文件总数一致", OK: true, Detail: strconv.FormatInt(files, 10) + " 个文件", Key: "filesCount", Params: map[string]string{"n": strconv.FormatInt(files, 10)}})
	} else {
		steps = append(steps, DrillStep{Name: "文件总数一致", Detail: fmt.Sprintf("备份时 %d 个，还原后 %d 个", want.Files, files), Key: "filesCountOff", Params: map[string]string{"want": strconv.FormatInt(want.Files, 10), "got": strconv.FormatInt(files, 10)}})
	}
	bad := []string{}
	for _, sample := range want.Samples {
		if hashes[sample.Path] != sample.SHA256 {
			bad = append(bad, sample.Path)
		}
	}
	if len(bad) > 0 {
		shown := bad
		if len(shown) > 5 {
			shown = shown[:5]
		}
		steps = append(steps, DrillStep{Name: "抽样文件哈希一致", Detail: strconv.Itoa(len(bad)) + " 个不一致：" + strings.Join(shown, "、"), Key: "hashesOff", Params: map[string]string{"n": strconv.Itoa(len(bad)), "files": strings.Join(shown, ", ")}})
	} else {
		steps = append(steps, DrillStep{Name: "抽样文件哈希一致", OK: true, Detail: "抽查 " + strconv.Itoa(len(want.Samples)) + " 个文件", Key: "hashesMatch", Params: map[string]string{"n": strconv.Itoa(len(want.Samples))}})
	}
	return steps
}

// OpenArchive is a backup's file as a .tar.gz (a deduplicated backup is
// put back together in a temporary file) or its dump; cleanup removes what
// it made.
func (s *Service) OpenArchive(ctx context.Context, item Artifact) (string, func(), error) {
	if item.Source.Kind == SourceDatabase {
		return item.Path, func() {}, nil
	}
	return materializeArchive(ctx, item)
}
