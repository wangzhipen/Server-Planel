//go:build linux

package dockerbroker

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
)

const projectRoot = "/var/lib/server-panel-docker-broker"

func protectedProjectPath(path string) error {
	for current := path; ; current = filepath.Dir(current) {
		i, err := os.Lstat(current)
		if err != nil {
			return err
		}
		st, ok := i.Sys().(*syscall.Stat_t)
		if !ok || st.Uid != 0 || i.Mode()&os.ModeSymlink != 0 || i.Mode().Perm()&0022 != 0 {
			return ErrDenied
		}
		if current == "/" {
			break
		}
	}
	return nil
}
func prepareProjectRoot() error {
	if err := protectedProjectPath("/var/lib"); err != nil {
		return err
	}
	if err := os.Mkdir(projectRoot, 0750); err != nil && !errors.Is(err, os.ErrExist) {
		return err
	}
	return protectedProjectPath(projectRoot)
}
func readProjectFile(path string) ([]byte, error) {
	if err := protectedProjectPath(path); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > 256<<10 {
		return nil, ErrDenied
	}
	return io.ReadAll(io.LimitReader(f, (256<<10)+1))
}
func writeProjectFile(path string, data []byte) error {
	return writeProjectFileMode(path, data, 0600)
}
func writeProjectFileMode(path string, data []byte, mode os.FileMode) error {
	if err := protectedProjectPath(filepath.Dir(path)); err != nil {
		return err
	}
	if _, err := os.Lstat(path); err == nil {
		if err = protectedProjectPath(path); err != nil {
			return err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".project-stage-")
	if err != nil {
		return err
	}
	temp := f.Name()
	defer os.Remove(temp)
	if err = f.Chmod(mode); err == nil {
		_, err = f.Write(data)
	}
	if err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	if err = os.Rename(temp, path); err != nil {
		return err
	}
	dir, err := os.Open(filepath.Dir(path))
	if err != nil {
		return err
	}
	defer dir.Close()
	return dir.Sync()
}
func projectPolicy() (ProjectPolicy, error) {
	data, err := readProjectFile(projectRoot + "/policy.json")
	if errors.Is(err, os.ErrNotExist) {
		return DefaultProjectPolicy(), nil
	}
	if err != nil {
		return ProjectPolicy{}, err
	}
	return DecodeProjectPolicy(string(data))
}
func ensureProjectDir(name string) (string, error) {
	dir := projectRoot + "/" + name
	if err := os.Mkdir(dir, 0700); err != nil && !errors.Is(err, os.ErrExist) {
		return "", err
	}
	if err := protectedProjectPath(dir); err != nil {
		return "", err
	}
	if err := os.Mkdir(dir+"/data", 0700); err != nil && !errors.Is(err, os.ErrExist) {
		return "", err
	}
	if err := prepareProjectData(dir + "/data"); err != nil {
		return "", err
	}
	return dir, nil
}

// The private root-owned project ancestor blocks other host users. Only this
// project's containers receive the data bind. Sticky permissions allow approved
// non-root image identities to create their own files without granting the
// broker CAP_CHOWN or inspecting attacker-controlled children.
func prepareProjectData(path string) error {
	if err := protectedProjectPath(filepath.Dir(path)); err != nil {
		return err
	}
	i, err := os.Lstat(path)
	if err != nil {
		return err
	}
	st, ok := i.Sys().(*syscall.Stat_t)
	if !ok || st.Uid != 0 || !i.IsDir() || i.Mode()&os.ModeSymlink != 0 {
		return ErrDenied
	}
	return os.Chmod(path, os.ModeSticky|0777)
}

// protectedProjectDataDirectory accepts the one intentionally writable
// directory in a managed project. Its ancestors and owner remain protected;
// the root-owned sticky bit prevents one container identity from removing
// another identity's files while allowing approved containers to persist data.
func protectedProjectDataDirectory(path string) error {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return ErrDenied
	}
	if err := protectedProjectPath(filepath.Dir(path)); err != nil {
		return err
	}
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || stat.Uid != 0 || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 || info.Mode()&os.ModeSticky == 0 || info.Mode().Perm() != 0777 {
		return ErrDenied
	}
	return nil
}

func (h *handler) executeProject(ctx context.Context, r protocol.DockerRequest) protocol.DockerResponse {
	failure := func(message string) protocol.DockerResponse { return protocol.DockerResponse{Error: message} }
	if ValidateProjectEnvelope(r) != nil {
		return failure("Project request is invalid")
	}
	if prepareProjectRoot() != nil {
		return failure("Protected project storage is unavailable")
	}
	lock, err := os.OpenFile(projectRoot+"/operations.lock", os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW, 0600)
	if err != nil {
		return failure("Project lock is unavailable")
	}
	defer lock.Close()
	if err = protectedProjectPath(projectRoot + "/operations.lock"); err != nil {
		return failure("Project lock is unprotected")
	}
	if syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil {
		return failure("Another project operation is active")
	}
	defer syscall.Flock(int(lock.Fd()), syscall.LOCK_UN)
	if r.Action == "project_policy_set" {
		p, err := DecodeProjectPolicy(r.BrokerPolicy)
		if err != nil {
			return failure("Project policy is invalid")
		}
		data, _ := json.Marshal(p)
		if writeProjectFile(projectRoot+"/policy.json", data) != nil {
			return failure("Project policy persistence failed")
		}
		return protocol.DockerResponse{Success: true, Output: string(data)}
	}
	p, err := projectPolicy()
	if err != nil {
		return failure("Protected project policy is unavailable")
	}
	if r.Action == "project_policy_get" {
		data, _ := json.Marshal(p)
		return protocol.DockerResponse{Success: true, Output: string(data)}
	}
	name, _ := ProjectRuntimeName(r.ProjectOwner, r.ProjectName)
	dir := projectRoot + "/" + name
	runner, ok := h.runner.(InputRunner)
	if !ok {
		return failure("Structured project execution is unavailable")
	}
	if r.Action == "project_exists" {
		exists, existsErr := managedProjectExists(dir)
		if existsErr != nil {
			return failure("Managed project storage could not be verified")
		}
		data, _ := json.Marshal(map[string]bool{"exists": exists})
		return protocol.DockerResponse{Success: true, Output: string(data)}
	}
	if r.Action == "project_delete" {
		if deleteErr := deleteManagedProject(ctx, projectRoot, name, h.runner); deleteErr != nil {
			return failure("Managed project data could not be removed")
		}
		return protocol.DockerResponse{Success: true, Output: `{"deleted":true}`}
	}
	if r.Action == "project_uninstall" && r.DeleteData {
		exists, existsErr := managedProjectExists(dir)
		if existsErr != nil {
			return failure("Managed project storage could not be verified")
		}
		if !exists {
			return protocol.DockerResponse{Success: true, Output: `{"exists":false}`}
		}
		// An earlier attempt that stopped halfway has already removed the
		// configuration: finish it instead of failing on the missing file.
		if _, readErr := os.Lstat(dir + "/project.json"); errors.Is(readErr, os.ErrNotExist) {
			if deleteErr := deleteManagedProject(ctx, projectRoot, name, h.runner); deleteErr != nil {
				return failure("Managed project data could not be removed")
			}
			return protocol.DockerResponse{Success: true, Output: `{"exists":false}`}
		}
	}
	if r.Action == "project_save" {
		filesJSON, _ := json.Marshal(r.ProjectFiles)
		filesHash := sha256.Sum256(filesJSON)
		generation := "files-" + hex.EncodeToString(filesHash[:])
		filesDir := dir + "/" + generation
		if _, statErr := os.Lstat(dir); statErr == nil {
			if protectedProjectPath(dir) != nil {
				return failure("Managed project storage is unprotected")
			}
			storedBytes, readErr := readProjectFile(dir + "/project.json")
			if readErr == nil {
				var stored projectRecord
				if json.Unmarshal(storedBytes, &stored) != nil || stored.Canonical == "" || !regexp.MustCompile(`^files-[a-f0-9]{64}$`).MatchString(stored.Generation) {
					return failure("Existing managed project configuration is invalid")
				}
				output, runErr := h.runner.Run(ctx, "ps", "-aq", "--filter", "label=com.docker.compose.project="+name)
				if runErr != nil {
					return failure("Existing managed project containers could not be verified")
				}
				if strings.TrimSpace(output) != "" {
					if requireErr := h.requireComposeOwnedContainers(ctx, runner, []byte(stored.Canonical), name); requireErr != nil {
						return failure("Existing project contains containers outside its managed ownership")
					}
					if !equalProjectFiles(stored.Files, r.ProjectFiles) {
						return failure("Stop the managed project before changing its uploaded files")
					}
				}
			} else if !errors.Is(readErr, os.ErrNotExist) {
				return failure("Existing managed project configuration could not be verified")
			}
		} else if !errors.Is(statErr, os.ErrNotExist) {
			return failure("Managed project storage could not be inspected")
		}
		canonical, err := canonicalizeProjectWithFiles([]byte(r.ComposeContent), name, dir, filesDir, p)
		if err != nil {
			return failure("Project configuration exceeds the approved image, resource, port or mount policy")
		}
		total := len(r.ComposeContent)
		for file, content := range r.ProjectFiles {
			if !regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$`).MatchString(file) || strings.Contains(file, "..") || file == "compose.yml" {
				return failure("Project file name is invalid")
			}
			total += len(content)
		}
		if total > 45000 {
			return failure("Project files exceed the size limit")
		}
		if _, err = ensureProjectDir(name); err != nil {
			return failure("Project directory preparation failed")
		}
		// Immutable upload generations are separate from writable runtime data.
		// All files are durable and verified before the single manifest promotion.
		if err = os.Mkdir(filesDir, 0755); err != nil && !errors.Is(err, os.ErrExist) {
			return failure("Project file generation preparation failed")
		}
		if protectedProjectPath(filesDir) != nil {
			return failure("Project file generation is unprotected")
		}
		if os.Chmod(filesDir, 0755) != nil {
			return failure("Project file permissions could not be prepared")
		}
		for file, content := range r.ProjectFiles {
			existing, err := readProjectFile(filesDir + "/" + file)
			if err == nil {
				if string(existing) != content {
					return failure("Immutable project files do not match")
				}
				if os.Chmod(filesDir+"/"+file, 0644) != nil {
					return failure("Project file permissions could not be prepared")
				}
			} else if errors.Is(err, os.ErrNotExist) {
				if writeProjectFileMode(filesDir+"/"+file, []byte(content), 0644) != nil {
					return failure("Project file persistence failed")
				}
			} else {
				return failure("Project file verification failed")
			}
		}
		record, _ := json.Marshal(projectRecord{Source: r.ComposeContent, Canonical: string(canonical), Files: r.ProjectFiles, Generation: generation})
		if writeProjectFile(dir+"/project.json", record) != nil {
			return failure("Project configuration persistence failed")
		}

		return protocol.DockerResponse{Success: true, Output: "Project configuration saved"}
	}
	record, err := readProjectFile(dir + "/project.json")
	if err != nil {
		return failure("Project configuration is unavailable for the current user")
	}
	var stored projectRecord
	if json.Unmarshal(record, &stored) != nil || stored.Source == "" || stored.Canonical == "" {
		return failure("Project configuration is invalid")
	}
	if !regexp.MustCompile(`^files-[a-f0-9]{64}$`).MatchString(stored.Generation) {
		return failure("Project file generation is invalid")
	}
	source := []byte(stored.Source)
	content := []byte(stored.Canonical)
	if r.Action == "project_read" {
		if protectedProjectDataDirectory(dir+"/data") != nil {
			return failure("Managed project data directory could not be verified")
		}
		actualFiles := map[string]string{}
		if !regexp.MustCompile(`^files-[a-f0-9]{64}$`).MatchString(stored.Generation) {
			return failure("Project file generation is invalid")
		}
		for file := range stored.Files {
			if !regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$`).MatchString(file) || strings.Contains(file, "..") {
				return failure("Project file metadata is invalid")
			}
			data, err := readProjectFile(dir + "/" + stored.Generation + "/" + file)
			if err != nil {
				return failure("Project file read verification failed")
			}
			actualFiles[file] = string(data)
		}
		data, _ := json.Marshal(map[string]any{"name": r.ProjectName, "runtimeName": name, "composeContent": string(source), "projectFiles": actualFiles, "dataRetained": true})
		return protocol.DockerResponse{Success: true, Output: string(data)}
	}
	if r.Action == "project_up" || r.Action == "project_validate" {
		current, err := canonicalizeProjectWithFiles(source, name, dir, dir+"/"+stored.Generation, p)
		if err != nil || string(current) != string(content) {
			return failure("Project no longer meets the administrator policy; review its configuration")
		}
	}
	if r.Action == "project_up" {
		if h.requireProjectBudget(ctx, content, name, p) != nil {
			return failure("Project resource budget is exhausted; remove unused managed containers or reduce CPU and memory")
		}
	}
	if err := h.requireComposeOwnedContainers(ctx, runner, content, name); err != nil {
		return failure("Project contains unmanaged containers")
	}
	verb := map[string][]string{"project_validate": {"config", "--quiet"}, "project_ps": {"ps", "--all", "--format", "json"}, "project_logs": {"logs", "--no-color", "--tail", "100"}, "project_up": {"up", "-d"}, "project_stop": {"stop", "--timeout", "20"}, "project_restart": {"restart", "--timeout", "20"}, "project_down": {"down", "--timeout", "20"}, "project_uninstall": {"down", "--timeout", "20"}}[r.Action]
	if len(verb) == 0 {
		return failure("Project action is invalid")
	}
	args := append([]string{"compose", "--project-name", name, "--project-directory", dir, "--file", "-"}, verb...)
	output, err := runner.RunInput(ctx, content, args...)
	if err != nil {
		return failure(safeDockerOperationFailure(r.Action, output, err))
	}
	if r.Action == "project_uninstall" {
		if r.DeleteData {
			if deleteErr := deleteManagedProject(ctx, projectRoot, name, h.runner); deleteErr != nil {
				return failure("Managed project data could not be removed")
			}
			return protocol.DockerResponse{Success: true, Output: `{"exists":false}`}
		}
		return protocol.DockerResponse{Success: true, Output: `{"exists":true}`}
	}
	return protocol.DockerResponse{Success: true, Output: boundBrokerOutput(output)}
}

func managedProjectExists(dir string) (bool, error) {
	info, err := os.Lstat(dir)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return false, ErrDenied
	}
	if err := protectedProjectPath(dir); err != nil {
		return false, err
	}
	return true, nil
}

func deleteManagedProject(ctx context.Context, root, name string, runner Runner) error {
	if runner == nil || !regexp.MustCompile(`^sp-[a-f0-9]{12}-[a-z][a-z0-9-]{0,31}$`).MatchString(name) {
		return ErrDenied
	}
	dir := filepath.Join(root, name)
	if err := protectedProjectPath(root); err != nil {
		return err
	}
	exists, err := managedProjectExists(dir)
	if err != nil || !exists {
		return err
	}
	containers, err := runner.Run(ctx, "ps", "-aq", "--filter", "label=com.docker.compose.project="+name)
	if err != nil {
		return errors.New("project container state could not be verified")
	}
	if strings.TrimSpace(containers) != "" {
		return errors.New("project containers remain")
	}
	if err = os.RemoveAll(dir); err != nil {
		if reclaimErr := reclaimProjectData(ctx, dir, runner); reclaimErr != nil {
			return errors.Join(err, reclaimErr)
		}
		if err = os.RemoveAll(dir); err != nil {
			return err
		}
	}
	parent, err := os.Open(root)
	if err != nil {
		return err
	}
	syncErr := parent.Sync()
	closeErr := parent.Close()
	return errors.Join(syncErr, closeErr)
}

// reclaimProjectData hands data files back to root. Redis and PostgreSQL write
// as uid 999 into 0700 directories, and the broker runs without
// CAP_DAC_OVERRIDE. Any approved image already on the host can do it: none is
// pulled, and the helper has no network.
func reclaimProjectData(ctx context.Context, dir string, runner Runner) error {
	policy, err := projectPolicy()
	if err != nil {
		return err
	}
	for _, image := range policy.Images {
		if present, checkErr := runner.Run(ctx, "images", "-q", image); checkErr != nil || strings.TrimSpace(present) == "" {
			continue
		}
		_, err = runner.Run(ctx, "run", "--rm", "--network", "none", "--user", "0:0", "--entrypoint", "chown", "-v", dir+":/reclaim", image, "-R", "0:0", "/reclaim")
		return err
	}
	return errors.New("no approved image is available to reclaim project data")
}

func equalProjectFiles(left, right map[string]string) bool {
	if len(left) != len(right) {
		return false
	}
	for name, content := range left {
		if right[name] != content {
			return false
		}
	}
	return true
}

type projectRecord struct {
	Source     string            `json:"source"`
	Canonical  string            `json:"canonical"`
	Files      map[string]string `json:"files"`
	Generation string            `json:"generation"`
}
