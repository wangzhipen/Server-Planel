package backupcenter

import (
	"archive/zip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	coreapp "github.com/dapenginfo/server-panel-v4/internal/appcenter"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

const (
	maxApplicationArchiveFiles = 100000
	maxApplicationArchiveBytes = int64(20 << 30)
	maxApplicationConfigBytes  = int64(1 << 20)
)

// ApplicationFileWorkspace is the only remote filesystem capability used by
// application backup/restore. Every path passed to it is derived from an
// authorized instance volume or the Deployment Engine compose root.
type ApplicationFileWorkspace interface {
	Mkdir(context.Context, hosts.User, string, string) error
	List(context.Context, hosts.User, string, string) ([]protocol.FileEntry, error)
	Download(context.Context, hosts.User, string, string, string) (int64, string, error)
	UploadFile(context.Context, hosts.User, string, string, string) error
}

type RemoteApplicationExecutorOptions struct {
	Applications ApplicationSourceReader
	Files        ApplicationFileWorkspace
	Config       ApplicationConfigurationRestorer
	Health       ApplicationHealthChecker
	Quiescer     ApplicationQuiescer
}

// RemoteApplicationExecutor implements the application data contract over
// the authenticated Agent file tunnel. It never accepts shell text or a
// browser-provided remote root.
type RemoteApplicationExecutor struct {
	Applications ApplicationSourceReader
	Files        ApplicationFileWorkspace
	Config       ApplicationConfigurationRestorer
	Health       ApplicationHealthChecker
	Quiescer     ApplicationQuiescer
}

func NewRemoteApplicationExecutor(options RemoteApplicationExecutorOptions) *RemoteApplicationExecutor {
	return &RemoteApplicationExecutor{
		Applications: options.Applications,
		Files:        options.Files,
		Config:       options.Config,
		Health:       options.Health,
		Quiescer:     options.Quiescer,
	}
}

type applicationContext struct {
	instance coreapp.AppInstance
	template coreapp.AppTemplate
	volumes  map[string]coreapp.VolumeBinding
	specs    map[string]coreapp.VolumeSpec
}

func (e *RemoteApplicationExecutor) load(ctx context.Context, actor hosts.User, source Source) (applicationContext, error) {
	if e == nil || e.Applications == nil || source.Kind != SourceApplication || strings.TrimSpace(source.ApplicationInstanceID) == "" {
		return applicationContext{}, ErrUnavailable
	}
	instance, err := e.Applications.GetInstance(ctx, actor, strings.TrimSpace(source.ApplicationInstanceID))
	if err != nil {
		return applicationContext{}, err
	}
	if strings.TrimSpace(instance.ID) == "" || instance.Status == coreapp.InstanceRemoved || strings.TrimSpace(instance.HostID) == "" {
		return applicationContext{}, ErrInvalid
	}
	switch instance.Status {
	case coreapp.InstanceRunning, coreapp.InstanceDegraded, coreapp.InstanceStopped:
		// These are the only stable lifecycle states from which a backup or
		// restore can safely establish a quiesce boundary.
	default:
		return applicationContext{}, ErrConflict
	}
	if source.HostID != "" && strings.TrimSpace(source.HostID) != instance.HostID {
		return applicationContext{}, ErrRestoreNotAllowed
	}
	template, err := e.Applications.GetTemplate(ctx, instance.TemplateID)
	if err != nil {
		return applicationContext{}, err
	}
	if err := template.Validate(); err != nil {
		return applicationContext{}, err
	}
	if template.RuntimeType != "docker-compose" || instance.RuntimeType != "docker-compose" {
		return applicationContext{}, ErrUnsupported
	}
	volumes := map[string]coreapp.VolumeBinding{}
	for _, binding := range instance.Volumes {
		volumes[binding.Name] = binding
	}
	specs := map[string]coreapp.VolumeSpec{}
	for _, spec := range template.Volumes {
		specs[spec.Name] = spec
	}
	return applicationContext{instance: instance, template: template, volumes: volumes, specs: specs}, nil
}

func (e *RemoteApplicationExecutor) Preflight(ctx context.Context, actor hosts.User, source Source) (map[string]string, error) {
	if err := source.Validate(); err != nil || source.Kind != SourceApplication {
		return nil, ErrInvalid
	}
	loaded, err := e.load(ctx, actor, source)
	if err != nil {
		return nil, err
	}
	spec := loaded.template.BackupSpec
	if !spec.IncludeCompose && !spec.IncludeConfiguration && len(spec.VolumeNames) == 0 {
		return nil, ErrUnsupported
	}
	if spec.IncludeCompose {
		if err := validateComposePath(loaded.instance.ComposeFile); err != nil {
			return nil, err
		}
	}
	if (spec.IncludeCompose || len(spec.VolumeNames) > 0) && e.Files == nil {
		return nil, ErrUnavailable
	}
	for _, name := range spec.VolumeNames {
		binding, volumeSpec, err := loaded.volume(name)
		if err != nil {
			return nil, err
		}
		if e.Files == nil {
			return nil, ErrUnavailable
		}
		if _, err := e.Files.List(ctx, actor, loaded.instance.HostID, binding.HostPath); err != nil {
			return nil, fmt.Errorf("application volume %s is unavailable: %w", name, err)
		}
		if !coreapp.PathAllowed(binding.HostPath, volumeSpec.AllowedRoots) {
			return nil, ErrUnsafePath
		}
	}
	if spec.IncludeConfiguration && e.Config == nil {
		return nil, ErrUnavailable
	}
	if spec.RequiresQuiesce && e.Quiescer == nil {
		return nil, ErrUnsupported
	}
	return map[string]string{
		"detail":          "应用实例、Compose 路径、配置恢复器与持久化卷边界通过",
		"templateVersion": loaded.instance.TemplateVersion,
		"volumeCount":     fmt.Sprint(len(spec.VolumeNames)),
		"quiesce":         fmt.Sprint(spec.RequiresQuiesce),
	}, nil
}

func (loaded applicationContext) volume(name string) (coreapp.VolumeBinding, coreapp.VolumeSpec, error) {
	binding, bindingOK := loaded.volumes[name]
	spec, specOK := loaded.specs[name]
	if !bindingOK || !specOK || !binding.Persistent || !spec.Persistent || !coreapp.PathAllowed(binding.HostPath, spec.AllowedRoots) {
		return coreapp.VolumeBinding{}, coreapp.VolumeSpec{}, ErrUnsafePath
	}
	return binding, spec, nil
}

type applicationConfigurationSnapshot struct {
	Values     map[string]any `json:"values"`
	SecretKeys []string       `json:"secretKeys,omitempty"`
}

type applicationMetadata struct {
	InstanceID      string `json:"instanceId"`
	TemplateID      string `json:"templateId"`
	TemplateVersion string `json:"templateVersion"`
	Name            string `json:"name,omitempty"`
	HostID          string `json:"hostId"`
	RuntimeType     string `json:"runtimeType"`
	ComposeProject  string `json:"composeProject,omitempty"`
	Status          string `json:"status,omitempty"`
}

func (e *RemoteApplicationExecutor) Backup(ctx context.Context, actor hosts.User, source Source, destination string) (result ApplicationBackupResult, err error) {
	if strings.TrimSpace(destination) == "" {
		return ApplicationBackupResult{}, ErrInvalid
	}
	loaded, err := e.load(ctx, actor, source)
	if err != nil {
		return ApplicationBackupResult{}, err
	}
	if _, err = e.Preflight(ctx, actor, source); err != nil {
		return ApplicationBackupResult{}, err
	}
	resume, err := e.quiesce(ctx, actor, loaded)
	if err != nil {
		return ApplicationBackupResult{}, err
	}
	defer func() {
		if resumeErr := resume(); err == nil && resumeErr != nil {
			err = resumeErr
		}
	}()
	stage, err := os.MkdirTemp("", "v88-app-backup-")
	if err != nil {
		return ApplicationBackupResult{}, err
	}
	defer os.RemoveAll(stage)
	if err = os.Chmod(stage, 0700); err != nil {
		return ApplicationBackupResult{}, err
	}
	if err = os.MkdirAll(filepath.Join(stage, "compose"), 0700); err != nil {
		return ApplicationBackupResult{}, err
	}
	if err = os.MkdirAll(filepath.Join(stage, "config"), 0700); err != nil {
		return ApplicationBackupResult{}, err
	}
	if err = os.MkdirAll(filepath.Join(stage, "metadata"), 0700); err != nil {
		return ApplicationBackupResult{}, err
	}
	if err = os.MkdirAll(filepath.Join(stage, "volumes"), 0700); err != nil {
		return ApplicationBackupResult{}, err
	}
	fileCount := 0
	metadata := applicationMetadata{
		InstanceID: loaded.instance.ID, TemplateID: loaded.instance.TemplateID, TemplateVersion: loaded.instance.TemplateVersion,
		Name: loaded.instance.Name, HostID: loaded.instance.HostID, RuntimeType: loaded.instance.RuntimeType,
		ComposeProject: loaded.instance.ComposeProject, Status: loaded.instance.Status,
	}
	metadataBytes, marshalErr := json.Marshal(metadata)
	if marshalErr != nil || int64(len(metadataBytes)) > maxApplicationConfigBytes {
		if marshalErr != nil {
			return ApplicationBackupResult{}, marshalErr
		}
		return ApplicationBackupResult{}, ErrInvalid
	}
	if err = os.WriteFile(filepath.Join(stage, "metadata", "application.json"), metadataBytes, 0600); err != nil {
		return ApplicationBackupResult{}, err
	}
	fileCount++
	if loaded.template.BackupSpec.IncludeCompose {
		if _, _, err = e.Files.Download(ctx, actor, loaded.instance.HostID, loaded.instance.ComposeFile, filepath.Join(stage, "compose", "compose.yaml")); err != nil {
			return ApplicationBackupResult{}, err
		}
		fileCount++
	}
	if loaded.template.BackupSpec.IncludeConfiguration {
		snapshot := applicationConfigurationSnapshot{Values: loaded.instance.Configuration.Values, SecretKeys: append([]string(nil), loaded.instance.Configuration.SecretKeys...)}
		data, marshalErr := json.Marshal(snapshot)
		if marshalErr != nil || int64(len(data)) > maxApplicationConfigBytes {
			if marshalErr != nil {
				return ApplicationBackupResult{}, marshalErr
			}
			return ApplicationBackupResult{}, ErrInvalid
		}
		if err = os.WriteFile(filepath.Join(stage, "config", "configuration.json"), data, 0600); err != nil {
			return ApplicationBackupResult{}, err
		}
		fileCount++
	}
	for _, name := range loaded.template.BackupSpec.VolumeNames {
		binding, _, volumeErr := loaded.volume(name)
		if volumeErr != nil {
			return ApplicationBackupResult{}, volumeErr
		}
		count, collectErr := e.downloadTree(ctx, actor, loaded.instance.HostID, binding.HostPath, filepath.Join(stage, "volumes", name))
		if collectErr != nil {
			return ApplicationBackupResult{}, collectErr
		}
		fileCount += count
	}
	manifest, _, err := buildArchive(sourceForManifest(source), stage, destination)
	if err != nil {
		return ApplicationBackupResult{}, err
	}
	checksum, size, err := sha256FileContext(ctx, destination)
	if err != nil {
		return ApplicationBackupResult{}, err
	}
	return ApplicationBackupResult{Size: size, Checksum: checksum, Format: "zip", Metadata: map[string]string{
		"templateId":            loaded.instance.TemplateID,
		"templateVersion":       loaded.instance.TemplateVersion,
		"applicationInstanceId": loaded.instance.ID,
		"entryCount":            fmt.Sprint(len(manifest.Entries)),
		"stagedFileCount":       fmt.Sprint(fileCount),
		"quiesceRequired":       fmt.Sprint(loaded.template.BackupSpec.RequiresQuiesce),
	}}, nil
}

func sourceForManifest(source Source) Source {
	manifestSource := source
	manifestSource.Path, manifestSource.Includes, manifestSource.Excludes = "", nil, nil
	return manifestSource
}

func (e *RemoteApplicationExecutor) quiesce(ctx context.Context, actor hosts.User, loaded applicationContext) (func() error, error) {
	if !loaded.template.BackupSpec.RequiresQuiesce {
		return func() error { return nil }, nil
	}
	if e.Quiescer == nil {
		return nil, ErrUnsupported
	}
	return e.Quiescer.Quiesce(ctx, actor, loaded.instance.ID)
}

func (e *RemoteApplicationExecutor) downloadTree(ctx context.Context, actor hosts.User, hostID, remoteRoot, localRoot string) (int, error) {
	if e.Files == nil || !path.IsAbs(strings.ReplaceAll(remoteRoot, "\\", "/")) {
		return 0, ErrUnavailable
	}
	if err := os.MkdirAll(localRoot, 0700); err != nil {
		return 0, err
	}
	entries, err := e.Files.List(ctx, actor, hostID, remoteRoot)
	if err != nil {
		return 0, err
	}
	count := 0
	var total int64
	var walk func(string, string, []protocol.FileEntry) error
	walk = func(currentRemote, currentLocal string, current []protocol.FileEntry) error {
		for _, entry := range current {
			if count >= maxApplicationArchiveFiles {
				return errors.New("application backup file limit exceeded")
			}
			remotePath, rel, pathErr := remoteEntryPath(currentRemote, remoteRoot, entry)
			if pathErr != nil {
				return pathErr
			}
			localPath := filepath.Join(currentLocal, filepath.FromSlash(path.Base(rel)))
			if entry.Directory {
				if err := os.MkdirAll(localPath, 0700); err != nil {
					return err
				}
				children, listErr := e.Files.List(ctx, actor, hostID, remotePath)
				if listErr != nil {
					return listErr
				}
				if err := walk(remotePath, localPath, children); err != nil {
					return err
				}
				continue
			}
			if entry.Size < 0 || entry.Size > maxApplicationArchiveBytes || total > maxApplicationArchiveBytes-entry.Size {
				return errors.New("application backup size limit exceeded")
			}
			if err := os.MkdirAll(filepath.Dir(localPath), 0700); err != nil {
				return err
			}
			downloadedSize, _, err := e.Files.Download(ctx, actor, hostID, remotePath, localPath)
			if err != nil {
				return err
			}
			if downloadedSize != entry.Size || downloadedSize < 0 || downloadedSize > maxApplicationArchiveBytes || total > maxApplicationArchiveBytes-downloadedSize {
				return errors.New("application backup downloaded size mismatch")
			}
			total += downloadedSize
			count++
		}
		return nil
	}
	if err := walk(remoteRoot, localRoot, entries); err != nil {
		return 0, err
	}
	return count, nil
}

func remoteEntryPath(currentRoot, volumeRoot string, entry protocol.FileEntry) (string, string, error) {
	root := normalizeRemotePath(volumeRoot)
	candidate := normalizeRemotePath(entry.Path)
	if candidate == "." || candidate == "" {
		candidate = path.Join(normalizeRemotePath(currentRoot), strings.TrimSpace(entry.Name))
	}
	if !remotePathWithin(root, candidate) || candidate == root {
		return "", "", ErrUnsafePath
	}
	rel := strings.TrimPrefix(candidate, root+"/")
	if _, err := safeArchiveEntryName(rel); err != nil {
		return "", "", err
	}
	return candidate, rel, nil
}

func normalizeRemotePath(value string) string {
	return path.Clean(strings.ReplaceAll(strings.TrimSpace(value), "\\", "/"))
}

func remotePathWithin(root, candidate string) bool {
	root, candidate = normalizeRemotePath(root), normalizeRemotePath(candidate)
	return candidate == root || strings.HasPrefix(candidate, root+"/")
}

func validateComposePath(value string) error {
	clean := normalizeRemotePath(value)
	if !path.IsAbs(clean) || strings.Contains(clean, "..") {
		return ErrUnsafePath
	}
	for _, root := range []string{"/opt/server-panel/compose", "/etc/server-panel/compose"} {
		if remotePathWithin(root, clean) && clean != root {
			return nil
		}
	}
	return ErrUnsafePath
}

func (e *RemoteApplicationExecutor) Restore(ctx context.Context, actor hosts.User, source Source, artifactPath string) (err error) {
	if strings.TrimSpace(artifactPath) == "" {
		return ErrInvalid
	}
	loaded, err := e.load(ctx, actor, source)
	if err != nil {
		return err
	}
	if _, err = e.Preflight(ctx, actor, source); err != nil {
		return err
	}
	actual, _, err := sha256FileContext(ctx, artifactPath)
	if err != nil {
		return err
	}
	if err = verifyArchive(artifactPath, actual); err != nil {
		return err
	}
	if err = validateApplicationArchive(artifactPath, loaded); err != nil {
		return err
	}
	resume, err := e.quiesce(ctx, actor, loaded)
	if err != nil {
		return err
	}
	defer func() {
		if resumeErr := resume(); err == nil && resumeErr != nil {
			err = resumeErr
		}
	}()
	stage, err := os.MkdirTemp("", "v88-app-restore-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	// The stage directory is created by this executor and is otherwise empty;
	// force is safe here because it only permits that executor-owned directory
	// to exist. Archive entries still cannot overwrite symlinks or escape it.
	if err = restoreArchive(artifactPath, stage, true); err != nil {
		return err
	}
	metadataBytes, readErr := os.ReadFile(filepath.Join(stage, "metadata", "application.json"))
	if readErr != nil || int64(len(metadataBytes)) > maxApplicationConfigBytes {
		if readErr != nil {
			return readErr
		}
		return ErrInvalid
	}
	var metadata applicationMetadata
	if json.Unmarshal(metadataBytes, &metadata) != nil || metadata.InstanceID != loaded.instance.ID || metadata.TemplateID != loaded.instance.TemplateID || metadata.HostID != loaded.instance.HostID {
		return ErrInvalid
	}
	if loaded.template.BackupSpec.IncludeConfiguration {
		data, readErr := os.ReadFile(filepath.Join(stage, "config", "configuration.json"))
		if readErr != nil || int64(len(data)) > maxApplicationConfigBytes {
			if readErr != nil {
				return readErr
			}
			return ErrInvalid
		}
		var snapshot applicationConfigurationSnapshot
		if json.Unmarshal(data, &snapshot) != nil || snapshot.Values == nil {
			return ErrInvalid
		}
		if e.Config == nil {
			return ErrUnavailable
		}
		if err = e.Config.RestoreConfiguration(ctx, actor, loaded.instance.ID, snapshot.Values); err != nil {
			return err
		}
	}
	if loaded.template.BackupSpec.IncludeCompose {
		if e.Files == nil {
			return ErrUnavailable
		}
		if err = e.Files.UploadFile(ctx, actor, loaded.instance.HostID, loaded.instance.ComposeFile, filepath.Join(stage, "compose", "compose.yaml")); err != nil {
			return err
		}
	}
	for _, name := range loaded.template.BackupSpec.VolumeNames {
		binding, _, volumeErr := loaded.volume(name)
		if volumeErr != nil {
			return volumeErr
		}
		localRoot := filepath.Join(stage, "volumes", name)
		if err = e.Files.Mkdir(ctx, actor, loaded.instance.HostID, binding.HostPath); err != nil {
			return err
		}
		if _, statErr := os.Stat(localRoot); errors.Is(statErr, os.ErrNotExist) {
			continue
		}
		err = filepath.Walk(localRoot, func(localPath string, info os.FileInfo, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if info.IsDir() {
				return nil
			}
			rel, relErr := filepath.Rel(localRoot, localPath)
			if relErr != nil {
				return relErr
			}
			relSlash, safeErr := safeArchiveEntryName(filepath.ToSlash(rel))
			if safeErr != nil {
				return safeErr
			}
			remoteFile := path.Join(normalizeRemotePath(binding.HostPath), relSlash)
			if !remotePathWithin(binding.HostPath, remoteFile) {
				return ErrUnsafePath
			}
			if mkdirErr := e.Files.Mkdir(ctx, actor, loaded.instance.HostID, path.Dir(remoteFile)); mkdirErr != nil {
				return mkdirErr
			}
			return e.Files.UploadFile(ctx, actor, loaded.instance.HostID, remoteFile, localPath)
		})
		if err != nil {
			return err
		}
	}
	return nil
}

func validateApplicationArchive(archivePath string, loaded applicationContext) error {
	reader, err := zip.OpenReader(archivePath)
	if err != nil {
		return err
	}
	defer reader.Close()
	allowedVolumes := map[string]bool{}
	for _, name := range loaded.template.BackupSpec.VolumeNames {
		allowedVolumes[name] = true
	}
	composeFound, configFound, metadataFound := false, false, false
	for _, entry := range reader.File {
		if entry.Name == "manifest.json" {
			continue
		}
		name, nameErr := safeArchiveEntryName(entry.Name)
		if nameErr != nil {
			return nameErr
		}
		switch {
		case name == "compose/compose.yaml":
			if !loaded.template.BackupSpec.IncludeCompose {
				return ErrInvalid
			}
			composeFound = true
		case name == "config/configuration.json":
			if !loaded.template.BackupSpec.IncludeConfiguration {
				return ErrInvalid
			}
			configFound = true
		case name == "metadata/application.json":
			metadataFound = true
		case strings.HasPrefix(name, "volumes/"):
			parts := strings.SplitN(strings.TrimPrefix(name, "volumes/"), "/", 2)
			if len(parts) != 2 || !allowedVolumes[parts[0]] {
				return ErrInvalid
			}
		default:
			return ErrInvalid
		}
	}
	if !metadataFound || loaded.template.BackupSpec.IncludeCompose && !composeFound || loaded.template.BackupSpec.IncludeConfiguration && !configFound {
		return ErrInvalid
	}
	return nil
}

func (e *RemoteApplicationExecutor) VerifyRestore(ctx context.Context, actor hosts.User, source Source) error {
	if e == nil || e.Health == nil {
		return ErrUnsupported
	}
	if source.Kind != SourceApplication || strings.TrimSpace(source.ApplicationInstanceID) == "" {
		return ErrInvalid
	}
	loaded, err := e.load(ctx, actor, source)
	if err != nil {
		return err
	}
	if e.Files == nil && len(loaded.template.BackupSpec.VolumeNames) > 0 {
		return ErrUnavailable
	}
	for _, name := range loaded.template.BackupSpec.VolumeNames {
		binding, _, volumeErr := loaded.volume(name)
		if volumeErr != nil {
			return volumeErr
		}
		if _, listErr := e.Files.List(ctx, actor, loaded.instance.HostID, binding.HostPath); listErr != nil {
			return fmt.Errorf("application volume %s verification failed: %w", name, listErr)
		}
	}
	return e.Health.VerifyHealth(ctx, actor, source.ApplicationInstanceID)
}

var _ ApplicationExecutor = (*RemoteApplicationExecutor)(nil)
