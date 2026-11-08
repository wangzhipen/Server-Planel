package backupcenter

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"math/rand"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/taskcenter"
)

func dedupTestFiles(seed int64) map[string][]byte {
	random := rand.New(rand.NewSource(seed))
	files := map[string][]byte{}
	for i := 0; i < 6; i++ {
		data := make([]byte, 700<<10+random.Intn(400<<10))
		random.Read(data)
		files["site/data/blob-"+strconv.Itoa(i)+".bin"] = data
	}
	files["site/index.html"] = []byte("<h1>hello</h1>\n")
	return files
}

func writeDedupTarGz(t *testing.T, path string, files map[string][]byte) {
	t.Helper()
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	zw := gzip.NewWriter(file)
	tw := tar.NewWriter(zw)
	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: int64(len(files[name])), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write(files[name]); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
}

func tarGzContents(t *testing.T, path string) map[string][]byte {
	t.Helper()
	file, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	zr, err := gzip.NewReader(file)
	if err != nil {
		t.Fatal(err)
	}
	tr := tar.NewReader(zr)
	out := map[string][]byte{}
	for {
		header, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return out
		}
		if err != nil {
			t.Fatal(err)
		}
		data, _ := io.ReadAll(tr)
		out[header.Name] = data
	}
}

func tarSHA(t *testing.T, gzPath string) string {
	t.Helper()
	file, _ := os.Open(gzPath)
	defer file.Close()
	zr, err := gzip.NewReader(file)
	if err != nil {
		t.Fatal(err)
	}
	hash := sha256.New()
	_, _ = io.Copy(hash, zr)
	return hex.EncodeToString(hash.Sum(nil))
}

func chunkFiles(t *testing.T, root string) []string {
	t.Helper()
	var out []string
	_ = filepath.WalkDir(filepath.Join(root, dedupChunkDir), func(path string, entry os.DirEntry, err error) error {
		if err == nil && !entry.IsDir() {
			out = append(out, path)
		}
		return nil
	})
	return out
}

func TestDedupReusesUnchangedChunksAndRebuildsTheArchive(t *testing.T) {
	root := t.TempDir()
	ctx := context.Background()
	files := dedupTestFiles(1)
	first := filepath.Join(root, "first.partial")
	writeDedupTarGz(t, first, files)
	want := tarSHA(t, first)
	one, err := dedupArchive(ctx, first, filepath.Join(root, "one.artifact"))
	if err != nil {
		t.Fatal(err)
	}
	if one.SHA256 != want || one.NewChunks != one.Chunks || one.Chunks < 3 {
		t.Fatalf("first run = %#v, tar sha %s", one, want)
	}

	// Change one file in the middle; most chunks must be shared.
	files["site/data/blob-3.bin"][1000] ^= 0xff
	files["site/new.txt"] = []byte("added")
	second := filepath.Join(root, "second.partial")
	writeDedupTarGz(t, second, files)
	two, err := dedupArchive(ctx, second, filepath.Join(root, "two.artifact"))
	if err != nil {
		t.Fatal(err)
	}
	if two.NewChunks == 0 || two.NewChunks > two.Chunks/2 {
		t.Fatalf("second run stored %d of %d chunks", two.NewChunks, two.Chunks)
	}

	archive, cleanup, err := materializeArchive(ctx, Artifact{Path: filepath.Join(root, "two.artifact"), Format: dedupFormat, Checksum: two.SHA256})
	if err != nil {
		t.Fatal(err)
	}
	got := tarGzContents(t, archive)
	cleanup()
	if _, err := os.Stat(archive); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("rebuilt archive left behind: %v", err)
	}
	if len(got) != len(files) {
		t.Fatalf("rebuilt %d files, want %d", len(got), len(files))
	}
	for name, data := range files {
		if !bytes.Equal(got[name], data) {
			t.Fatalf("%s differs after rebuild", name)
		}
	}
	if err := verifyArtifactContext(ctx, filepath.Join(root, "one.artifact"), one.SHA256, dedupFormat); err != nil {
		t.Fatalf("first artifact no longer verifies: %v", err)
	}
	if err := verifyArtifactContext(ctx, filepath.Join(root, "one.artifact"), two.SHA256, dedupFormat); !errors.Is(err, ErrChecksum) {
		t.Fatalf("wrong checksum accepted: %v", err)
	}
}

func TestDedupDetectsDamagedAndMissingChunks(t *testing.T) {
	root := t.TempDir()
	ctx := context.Background()
	gz := filepath.Join(root, "a.partial")
	writeDedupTarGz(t, gz, dedupTestFiles(2))
	manifest := filepath.Join(root, "a.artifact")
	result, err := dedupArchive(ctx, gz, manifest)
	if err != nil {
		t.Fatal(err)
	}
	chunks := chunkFiles(t, root)
	// A chunk rewritten with different content but a valid gzip stream.
	var other bytes.Buffer
	zw := gzip.NewWriter(&other)
	_, _ = zw.Write(bytes.Repeat([]byte("x"), 1000))
	_ = zw.Close()
	if err := os.WriteFile(chunks[0], other.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := verifyArtifactContext(ctx, manifest, result.SHA256, dedupFormat); !errors.Is(err, ErrChecksum) {
		t.Fatalf("damaged chunk not detected: %v", err)
	}
	if _, _, err := materializeArchive(ctx, Artifact{Path: manifest, Format: dedupFormat, Checksum: result.SHA256}); !errors.Is(err, ErrChecksum) {
		t.Fatalf("damaged chunk rebuilt: %v", err)
	}
	if err := os.Remove(chunks[0]); err != nil {
		t.Fatal(err)
	}
	if err := verifyArtifactContext(ctx, manifest, result.SHA256, dedupFormat); !errors.Is(err, ErrChecksum) {
		t.Fatalf("missing chunk not detected: %v", err)
	}
	if err := os.WriteFile(manifest, []byte(`{"version":1,"size":5,"sha256":"`+result.SHA256+`","chunks":[{"h":"../../etc","n":5}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := verifyArtifactContext(ctx, manifest, result.SHA256, dedupFormat); !errors.Is(err, ErrChecksum) {
		t.Fatalf("hostile manifest accepted: %v", err)
	}
}

func TestDedupCollectionKeepsChunksStillInUse(t *testing.T) {
	root := t.TempDir()
	ctx := context.Background()
	files := dedupTestFiles(3)
	writeDedupTarGz(t, filepath.Join(root, "a.partial"), files)
	one, err := dedupArchive(ctx, filepath.Join(root, "a.partial"), filepath.Join(root, "a.artifact"))
	if err != nil {
		t.Fatal(err)
	}
	files["site/data/blob-0.bin"] = []byte("replaced")
	writeDedupTarGz(t, filepath.Join(root, "b.partial"), files)
	two, err := dedupArchive(ctx, filepath.Join(root, "b.partial"), filepath.Join(root, "b.artifact"))
	if err != nil {
		t.Fatal(err)
	}
	// Plain archives in the same root are not manifests and are left alone.
	if err := os.WriteFile(filepath.Join(root, "plain.artifact"), []byte("PK\x03\x04 zip"), 0o600); err != nil {
		t.Fatal(err)
	}
	before := len(chunkFiles(t, root))
	if removed, _, err := collectDedupChunks(root); err != nil || removed != 0 {
		t.Fatalf("collection with both manifests removed %d, %v", removed, err)
	}
	if err := os.Remove(filepath.Join(root, "a.artifact")); err != nil {
		t.Fatal(err)
	}
	removed, freed, err := collectDedupChunks(root)
	if err != nil || removed == 0 || freed <= 0 || removed >= before {
		t.Fatalf("removed %d of %d (%d bytes), %v", removed, before, freed, err)
	}
	if err := verifyArtifactContext(ctx, filepath.Join(root, "b.artifact"), two.SHA256, dedupFormat); err != nil {
		t.Fatalf("collection broke the remaining artifact: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "plain.artifact")); err != nil {
		t.Fatal(err)
	}
	_ = one

	// A manifest that cannot be parsed stops collection instead of losing data.
	if err := os.WriteFile(filepath.Join(root, "broken.artifact"), []byte(`{"version":1,"chunks":[`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(root, "b.artifact")); err != nil {
		t.Fatal(err)
	}
	if _, _, err := collectDedupChunks(root); err == nil {
		t.Fatal("collection ran past an unreadable manifest")
	}
	if len(chunkFiles(t, root)) == 0 {
		t.Fatal("chunks removed despite the unreadable manifest")
	}
}

func TestDedupFetchedReplacesManifestOnlyWhenItMatches(t *testing.T) {
	root := t.TempDir()
	ctx := context.Background()
	writeDedupTarGz(t, filepath.Join(root, "a.partial"), dedupTestFiles(4))
	manifest := filepath.Join(root, "a.artifact")
	result, err := dedupArchive(ctx, filepath.Join(root, "a.partial"), manifest)
	if err != nil {
		t.Fatal(err)
	}
	reader, err := openDedup(ctx, manifest)
	if err != nil {
		t.Fatal(err)
	}
	var tarData bytes.Buffer
	if _, err := io.Copy(&tarData, reader); err != nil {
		t.Fatal(err)
	}
	// Lose every chunk, as if the panel disk had been replaced.
	if err := os.RemoveAll(filepath.Join(root, dedupChunkDir)); err != nil {
		t.Fatal(err)
	}
	fetched := filepath.Join(root, ".offsite-fetch-1")
	if err := os.WriteFile(fetched, tarData.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := dedupFetched(ctx, fetched, manifest, "00"+result.SHA256[2:]); !errors.Is(err, ErrChecksum) {
		t.Fatalf("mismatching fetch accepted: %v", err)
	}
	if _, err := os.Stat(manifest + ".fetching"); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("staged manifest left behind")
	}
	if err := dedupFetched(ctx, fetched, manifest, result.SHA256); err != nil {
		t.Fatal(err)
	}
	if err := verifyArtifactContext(ctx, manifest, result.SHA256, dedupFormat); err != nil {
		t.Fatal(err)
	}
}

// dedupFilesExecutor stands in for a host: Backup writes a tar.gz of files.
type dedupFilesExecutor struct {
	files    map[string][]byte
	restored map[string][]byte
}

func (e *dedupFilesExecutor) Preflight(context.Context, hosts.User, Source) (map[string]string, error) {
	return map[string]string{}, nil
}

func (e *dedupFilesExecutor) Backup(_ context.Context, _ hosts.User, _ Source, destination string) (DatabaseBackupResult, error) {
	file, err := os.Create(destination)
	if err != nil {
		return DatabaseBackupResult{}, err
	}
	zw := gzip.NewWriter(file)
	tw := tar.NewWriter(zw)
	names := make([]string, 0, len(e.files))
	for name := range e.files {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		_ = tw.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: int64(len(e.files[name])), Typeflag: tar.TypeReg})
		_, _ = tw.Write(e.files[name])
	}
	_ = tw.Close()
	_ = zw.Close()
	_ = file.Close()
	sum, size, err := sha256File(destination)
	return DatabaseBackupResult{Size: size, Checksum: sum, Format: "tar.gz", Metadata: map[string]string{"entries": strconv.Itoa(len(names))}}, err
}

func (e *dedupFilesExecutor) RestoreTarget(_ context.Context, _ hosts.User, _ Source, requested string) (string, bool, error) {
	return requested, false, nil
}

func (e *dedupFilesExecutor) Restore(context.Context, hosts.User, Source, string, string) error {
	return nil
}

func (e *dedupFilesExecutor) VerifyRestore(context.Context, hosts.User, Source, string, string) error {
	return nil
}

func TestDedupBackupThroughTheServiceVerifiesAndDownloads(t *testing.T) {
	root := t.TempDir()
	storage := filepath.Join(root, "storage")
	repository := NewMemoryRepository(storage)
	tasks := taskcenter.NewService(newReliabilityTaskStore())
	service := NewService(repository, storage, []string{root}, tasks)
	host := hosts.Host{ID: "web", ConnectionMode: "agent", Enabled: true}
	service.HostAccess = hosts.NewAccessResolver(hosts.NewMemoryRepository(host), nil)
	executor := &dedupFilesExecutor{files: dedupTestFiles(5)}
	service.FilesExecutor = executor
	actor := hosts.User{ID: "admin", Role: "admin"}
	source := Source{ID: "files-site", Kind: SourceFiles, HostID: "web", Name: "site", Path: "/srv/site", Dedup: true}

	run := func(key string) Artifact {
		t.Helper()
		plan, err := service.PlanBackupAs(context.Background(), actor, PreflightRequest{Source: source, StorageID: "local"})
		if err != nil || !plan.CanExecute {
			t.Fatalf("plan=%#v err=%v", plan, err)
		}
		_, task, err := service.CreateBackup(context.Background(), actor, CreateRequest{Source: source, PlanID: plan.ID, StorageID: "local", Confirm: true, IdempotencyKey: key})
		if err != nil {
			t.Fatal(err)
		}
		waitTaskState(t, tasks, actor.ID, task.ID, taskcenter.Success)
		job := waitBackupJob(t, repository, mustBackupJobID(t, task), ArtifactSucceeded)
		item, err := repository.GetArtifact(context.Background(), job.ArtifactID)
		if err != nil {
			t.Fatal(err)
		}
		return item
	}
	first := run("dedup-1")
	if first.Format != dedupFormat || first.Metadata["dedupError"] != "" || first.Metadata["dedupChunks"] == "" {
		t.Fatalf("first artifact = %#v", first)
	}
	if _, err := os.Stat(filepath.Join(storage, first.ID+".partial")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("the plain archive was kept next to the manifest")
	}
	executor.files["site/index.html"] = []byte("<h1>changed</h1>\n")
	second := run("dedup-2")
	if second.Metadata["dedupNewChunks"] == second.Metadata["dedupChunks"] {
		t.Fatalf("second backup shared nothing: %#v", second.Metadata)
	}
	if _, verification, err := service.VerifyArtifact(context.Background(), actor, second.ID); err != nil || verification.State != VerificationVerified {
		t.Fatalf("verify = %#v, %v", verification, err)
	}
	file, item, err := service.OpenArtifact(context.Background(), actor, second.ID)
	if err != nil {
		t.Fatal(err)
	}
	downloaded := filepath.Join(root, "download.tar.gz")
	out, _ := os.Create(downloaded)
	_, _ = io.Copy(out, file)
	_ = out.Close()
	_ = file.Close()
	if got := tarGzContents(t, downloaded); string(got["site/index.html"]) != "<h1>changed</h1>\n" || item.Format != dedupFormat {
		t.Fatalf("download content = %q", got["site/index.html"])
	}
	usage, err := service.listStorage(context.Background(), nil)
	if err != nil || len(usage) == 0 || usage[0].DedupBytes <= 0 || usage[0].DedupLogicalBytes != first.Size+second.Size || usage[0].DedupBytes >= usage[0].DedupLogicalBytes {
		t.Fatalf("storage usage = %#v, %v", usage, err)
	}

	// Without the switch the same source keeps a plain tar.gz.
	source.Dedup = false
	plain := run("plain-1")
	if plain.Format != "tar.gz" {
		t.Fatalf("plain artifact format = %s", plain.Format)
	}
}
