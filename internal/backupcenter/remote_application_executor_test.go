package backupcenter

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	coreapp "github.com/dapenginfo/server-panel-v4/internal/appcenter"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

type applicationReaderFake struct {
	instance coreapp.AppInstance
	template coreapp.AppTemplate
}

func (f applicationReaderFake) GetInstance(context.Context, hosts.User, string) (coreapp.AppInstance, error) {
	return f.instance, nil
}

func (f applicationReaderFake) GetTemplate(context.Context, string) (coreapp.AppTemplate, error) {
	return f.template, nil
}

type applicationFilesFake struct {
	files    map[string][]byte
	uploaded map[string][]byte
	mkdirs   []string
}

func (f *applicationFilesFake) Mkdir(_ context.Context, _ hosts.User, _ string, remotePath string) error {
	f.mkdirs = append(f.mkdirs, remotePath)
	return nil
}

func (f *applicationFilesFake) List(_ context.Context, _ hosts.User, _ string, remoteRoot string) ([]protocol.FileEntry, error) {
	root := normalizeRemotePath(remoteRoot)
	children := map[string]protocol.FileEntry{}
	for filePath, data := range f.files {
		candidate := normalizeRemotePath(filePath)
		if !remotePathWithin(root, candidate) || candidate == root {
			continue
		}
		rel := strings.TrimPrefix(candidate, root+"/")
		parts := strings.Split(rel, "/")
		childPath := path.Join(root, parts[0])
		entry := protocol.FileEntry{Name: parts[0], Path: childPath}
		if len(parts) > 1 {
			entry.Directory = true
		} else {
			entry.Size = int64(len(data))
		}
		children[childPath] = entry
	}
	result := make([]protocol.FileEntry, 0, len(children))
	for _, entry := range children {
		result = append(result, entry)
	}
	sort.Slice(result, func(i, j int) bool { return result[i].Path < result[j].Path })
	return result, nil
}

func (f *applicationFilesFake) Download(_ context.Context, _ hosts.User, _ string, remotePath, destination string) (int64, string, error) {
	data, ok := f.files[normalizeRemotePath(remotePath)]
	if !ok {
		return 0, "", os.ErrNotExist
	}
	if err := os.WriteFile(destination, data, 0600); err != nil {
		return 0, "", err
	}
	digest := sha256.Sum256(data)
	return int64(len(data)), hex.EncodeToString(digest[:]), nil
}

func (f *applicationFilesFake) UploadFile(_ context.Context, _ hosts.User, _ string, remotePath, source string) error {
	data, err := os.ReadFile(source)
	if err != nil {
		return err
	}
	if f.uploaded == nil {
		f.uploaded = map[string][]byte{}
	}
	f.uploaded[normalizeRemotePath(remotePath)] = append([]byte(nil), data...)
	return nil
}

type applicationConfigFake struct{ values map[string]any }

func (f *applicationConfigFake) RestoreConfiguration(_ context.Context, _ hosts.User, _ string, values map[string]any) error {
	f.values = values
	return nil
}

type applicationHealthFake struct{ calls int }

func (f *applicationHealthFake) VerifyHealth(context.Context, hosts.User, string) error {
	f.calls++
	return nil
}

type applicationQuiescerFake struct {
	quiesced int
	resumed  int
}

func (f *applicationQuiescerFake) Quiesce(context.Context, hosts.User, string) (func() error, error) {
	f.quiesced++
	return func() error {
		f.resumed++
		return nil
	}, nil
}

func TestRemoteApplicationExecutorStagesControlledArtifact(t *testing.T) {
	template, err := coreapp.NewOfficialTemplateRepository().Get(context.Background(), "nginx")
	if err != nil {
		t.Fatal(err)
	}
	instance := coreapp.AppInstance{
		ID: "app-1", TemplateID: template.ID, TemplateVersion: "1.27.1", HostID: "host-1", RuntimeType: "docker-compose",
		Status: coreapp.InstanceRunning, ComposeFile: "/opt/server-panel/compose/deployments/app-1/compose.yaml",
		Volumes:       []coreapp.VolumeBinding{{Name: "html", HostPath: "/opt/server-panel/apps/nginx/html", Persistent: true}},
		Configuration: coreapp.AppConfiguration{Values: map[string]any{"title": "safe"}, SecretKeys: []string{"token"}},
	}
	files := &applicationFilesFake{files: map[string][]byte{
		instance.ComposeFile:                           []byte("services:\n  nginx:\n    image: nginx\n"),
		"/opt/server-panel/apps/nginx/html/index.html": []byte("hello"),
		"/opt/server-panel/apps/nginx/html/empty.txt":  {},
	}}
	config := &applicationConfigFake{}
	health := &applicationHealthFake{}
	quiescer := &applicationQuiescerFake{}
	executor := NewRemoteApplicationExecutor(RemoteApplicationExecutorOptions{
		Applications: applicationReaderFake{instance: instance, template: template},
		Files:        files, Config: config, Health: health, Quiescer: quiescer,
	})
	source := Source{Kind: SourceApplication, Name: "Nginx app", HostID: instance.HostID, ApplicationInstanceID: instance.ID}
	if _, err := executor.Preflight(context.Background(), hosts.User{ID: "admin", Role: "admin"}, source); err != nil {
		t.Fatal(err)
	}
	destination := filepath.Join(t.TempDir(), "app.zip")
	result, err := executor.Backup(context.Background(), hosts.User{ID: "admin", Role: "admin"}, source, destination)
	if err != nil {
		t.Fatal(err)
	}
	if result.Format != "zip" || result.Metadata["entryCount"] != "5" || quiescer.quiesced != 1 || quiescer.resumed != 1 {
		t.Fatalf("backup result=%#v quiescer=%#v", result, quiescer)
	}
	if err := verifyArchive(destination, result.Checksum); err != nil {
		t.Fatal(err)
	}
	archive, err := os.ReadFile(destination)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(archive), "secretvalue") {
		t.Fatal("application archive contains secret value")
	}
	if err := executor.Restore(context.Background(), hosts.User{ID: "admin", Role: "admin"}, source, destination); err != nil {
		t.Fatal(err)
	}
	if err := executor.VerifyRestore(context.Background(), hosts.User{ID: "admin", Role: "admin"}, source); err != nil {
		t.Fatal(err)
	}
	if health.calls != 1 || config.values["title"] != "safe" || len(files.uploaded) != 3 {
		t.Fatalf("restore health=%d config=%#v uploads=%d", health.calls, config.values, len(files.uploaded))
	}
}
