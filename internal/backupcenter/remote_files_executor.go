package backupcenter

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/remote"
	"github.com/google/uuid"
	"golang.org/x/crypto/ssh"
)

// ErrRemoteFilesUnsupported is returned when a host has neither a Direct SSH
// channel nor an Agent shell and file channel for directory backups.
var ErrRemoteFilesUnsupported = errors.New("directory backup is not available for this host")

const (
	remoteFilesBackupTimeout = 30 * time.Minute
	// The Agent shell is bounded by the host executor (10 minutes).
	agentFilesTimeout = 10 * time.Minute
	// agentJobTimeout bounds a tar on an Agent host; it runs detached and is
	// polled, so no single command has to stay open that long.
	agentJobTimeout = 6 * time.Hour
	agentJobPoll    = 10 * time.Second
	// agentNoSpaceExit is the exit code of a backup refused for lack of space.
	agentNoSpaceExit = 75
	// agentStagingDir is owned by the unprivileged Agent account and lies in
	// its default file roots, so archives can be pulled and pushed through the
	// Agent file channel.
	agentStagingDir = "/opt/server-panel/apps/.server-panel-software-artifacts"
	maxPatterns     = 64
	verifySamples   = 40
)

// FilesExecutor backs up and restores a directory or file that lives on a
// managed host.
type FilesExecutor interface {
	Preflight(context.Context, hosts.User, Source) (map[string]string, error)
	Backup(context.Context, hosts.User, Source, string) (DatabaseBackupResult, error)
	// RestoreTarget validates the directory the archive is extracted into
	// (the source's parent when requested is empty) and reports whether the
	// archived top-level entry already exists there.
	RestoreTarget(ctx context.Context, actor hosts.User, source Source, requested string) (target string, exists bool, err error)
	Restore(ctx context.Context, actor hosts.User, source Source, archivePath, targetDir string) error
	VerifyRestore(ctx context.Context, actor hosts.User, source Source, archivePath, targetDir string) error
}

// HostShell runs a fixed, server-generated command through the host's Agent
// shell and reports its exit code.
type HostShell func(ctx context.Context, actor hosts.User, hostID, command string, timeout time.Duration) (output string, exitCode int, err error)

// AgentFileTransfer moves files through the Agent's file channel.
type AgentFileTransfer interface {
	DownloadVerified(ctx context.Context, user hosts.User, hostID, remotePath, destination string) (int64, string, error)
	UploadFile(ctx context.Context, user hosts.User, hostID, remotePath, source string) error
}

// RemoteFilesExecutor archives a host directory with tar. Direct SSH hosts
// stream the archive over SSH; Agent hosts build it in the Agent's private
// staging directory and transfer it over the Agent file channel. Direct
// sources are limited to the server-owned roots that also bound the file
// manager (PANEL_V4_DIRECT_ALLOWED_ROOTS); Agent sources are read with the
// Agent account's own permissions.
type RemoteFilesExecutor struct {
	Hosts      *hosts.AccessResolver
	Direct     *remote.DirectResolver
	SSH        *remote.SSHClient
	HostKey    ssh.HostKeyCallback
	Roots      map[string][]string
	Shell      HostShell
	JobPoll    time.Duration // how often a background job is checked; 0 is the default
	AgentFiles AgentFileTransfer
	// PowerShell runs a script on a Windows Agent host (exit code kept).
	PowerShell HostShell
}

// remoteFilesSource reports whether a files source targets a managed host
// rather than the panel's own filesystem.
func remoteFilesSource(source Source) bool {
	return source.Kind == SourceFiles && strings.TrimSpace(source.HostID) != ""
}

func (e *RemoteFilesExecutor) allowedRoots(hostID string) []string {
	if e == nil {
		return nil
	}
	if roots, ok := e.Roots[hostID]; ok && len(roots) > 0 {
		return roots
	}
	return e.Roots["*"]
}

// agentDeniedPrefixes are pseudo or panel-owned trees that never make sense
// as backup sources or restore targets.
var agentDeniedPrefixes = []string{"/proc", "/sys", "/dev", "/run", "/etc/server-panel-agent", "/etc/server-panel-agent-v8", agentStagingDir}

func lexicalPath(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" || !strings.HasPrefix(raw, "/") || strings.ContainsAny(raw, "\x00\n\r") {
		return "", ErrInvalid
	}
	for _, segment := range strings.Split(raw, "/") {
		if segment == ".." {
			return "", ErrInvalid
		}
	}
	return path.Clean(raw), nil
}

func (e *RemoteFilesExecutor) checkPath(hostID, mode, raw string) (string, error) {
	if mode == "windows" {
		return windowsPath(raw)
	}
	clean, err := lexicalPath(raw)
	if err != nil {
		return "", err
	}
	if mode == "agent" {
		if clean == "/" {
			return "", fmt.Errorf("%w: the filesystem root cannot be archived as one unit", ErrInvalid)
		}
		for _, denied := range agentDeniedPrefixes {
			if clean == denied || strings.HasPrefix(clean, denied+"/") {
				return "", fmt.Errorf("%w: %s cannot be backed up or restored", ErrInvalid, denied)
			}
		}
		return clean, nil
	}
	roots := e.allowedRoots(hostID)
	if len(roots) == 0 {
		return "", fmt.Errorf("%w: no allowed directories are configured for this host (PANEL_V4_DIRECT_ALLOWED_ROOTS)", ErrInvalid)
	}
	for _, root := range roots {
		root = path.Clean(strings.TrimSpace(root))
		if root == "/" || clean == root || strings.HasPrefix(clean, root+"/") {
			return clean, nil
		}
	}
	return "", fmt.Errorf("%w: path is outside the host's allowed directories", ErrInvalid)
}

// remotePath validates a Direct SSH source path against the allowed roots
// using purely lexical rules; the remote side then confirms it exists.
func (e *RemoteFilesExecutor) remotePath(source Source) (string, error) {
	return e.checkPath(source.HostID, "direct", source.Path)
}

// validPatterns bounds include/exclude rules. Includes are relative to the
// backed-up directory; excludes are tar patterns such as "node_modules" or
// "*.log".
func validPatterns(values []string, relative bool) ([]string, error) {
	if len(values) > maxPatterns {
		return nil, fmt.Errorf("%w: at most %d include/exclude rules are allowed", ErrInvalid, maxPatterns)
	}
	out := make([]string, 0, len(values))
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" {
			continue
		}
		if len(value) > 256 || strings.ContainsAny(value, "\x00\n\r") {
			return nil, fmt.Errorf("%w: invalid include/exclude rule", ErrInvalid)
		}
		if relative {
			for _, segment := range strings.Split(value, "/") {
				if segment == ".." {
					return nil, fmt.Errorf("%w: include rules must stay inside the directory", ErrInvalid)
				}
			}
			value = strings.TrimPrefix(path.Clean("/"+value), "/")
			if value == "" || strings.HasPrefix(value, "../") || value == ".." {
				return nil, fmt.Errorf("%w: include rules must stay inside the directory", ErrInvalid)
			}
		}
		out = append(out, value)
	}
	return out, nil
}

// tarCreateScript archives target relative to its parent so the archive has
// one top-level entry. GNU tar exit status 1 ("file changed as we read it")
// still produces a complete archive of a live directory and is accepted;
// unreadable files are a hard failure so a backup never silently misses data.
func tarCreateScript(target string, includes, excludes []string, output string) string {
	base := path.Base(target)
	members := []string{shellQuote(base)}
	if len(includes) > 0 {
		members = members[:0]
		for _, include := range includes {
			members = append(members, shellQuote(base+"/"+include))
		}
	}
	var options strings.Builder
	for _, exclude := range excludes {
		options.WriteString(" --exclude=" + shellQuote(exclude))
	}
	if hasWildcard(includes) {
		return wildcardTarScript(target, includes, options.String(), output)
	}
	return "LC_ALL=C; export LC_ALL\n" +
		"cd -- " + shellQuote(path.Dir(target)) + " || exit 2\n" +
		"set --\n" +
		"if tar --version 2>/dev/null | grep -q 'GNU tar'; then set -- --warning=no-file-changed --warning=no-file-removed --warning=no-file-shrank --numeric-owner; fi\n" +
		"tar \"$@\" -czf " + shellQuote(output) + options.String() + " -- " + strings.Join(members, " ") + "\n" +
		"rc=$?\n[ \"$rc\" -eq 1 ] && rc=0\nexit $rc"
}

func hasWildcard(patterns []string) bool {
	for _, pattern := range patterns {
		if strings.ContainsAny(pattern, "*?[") {
			return true
		}
	}
	return false
}

// wildcardTarScript selects members with find so include rules such as
// "*.conf" or "logs/*.log" match at any depth ("*" also crosses "/"), while
// plain names still take the whole file or directory. An empty selection is
// an error rather than an empty archive.
func wildcardTarScript(target string, includes []string, excludeOptions, output string) string {
	base := path.Base(target)
	var tests []string
	for _, include := range includes {
		member := base + "/" + include
		if strings.ContainsAny(include, "*?[") {
			tests = append(tests, "-path "+shellQuote(member))
		} else {
			tests = append(tests, "-path "+shellQuote(member)+" -o -path "+shellQuote(member+"/*"))
		}
	}
	return "LC_ALL=C; export LC_ALL\n" +
		"cd -- " + shellQuote(path.Dir(target)) + " || exit 2\n" +
		"list=$(mktemp) || exit 2\n" +
		"trap 'rm -f -- \"$list\"' EXIT\n" +
		"find " + shellQuote(base) + " \\( " + strings.Join(tests, " -o ") + " \\) -print0 > \"$list\" || exit 2\n" +
		"if [ ! -s \"$list\" ]; then echo 'no files matched the include patterns' >&2; exit 3; fi\n" +
		"set --\n" +
		"if tar --version 2>/dev/null | grep -q 'GNU tar'; then set -- --warning=no-file-changed --warning=no-file-removed --warning=no-file-shrank --numeric-owner; fi\n" +
		"tar \"$@\" -czf " + shellQuote(output) + excludeOptions + " --no-recursion --null -T \"$list\" -- " + shellQuote(base) + "\n" +
		"rc=$?\n[ \"$rc\" -eq 1 ] && rc=0\nexit $rc"
}

func (e *RemoteFilesExecutor) hostMode(ctx context.Context, actor hosts.User, hostID string) (string, error) {
	if e == nil || e.Hosts == nil {
		return "", ErrUnavailable
	}
	host, err := e.Hosts.AuthorizeHost(actor, hostID)
	if err != nil {
		return "", ErrRestoreNotAllowed
	}
	switch host.ConnectionMode {
	case "agent":
		if strings.Contains(strings.ToLower(host.OS), "windows") {
			if e.PowerShell == nil || e.AgentFiles == nil {
				return "", ErrRemoteFilesUnsupported
			}
			return "windows", nil
		}
		if e.Shell == nil || e.AgentFiles == nil {
			return "", ErrRemoteFilesUnsupported
		}
		return "agent", nil
	case "direct":
		if e.Direct == nil || e.SSH == nil || e.HostKey == nil {
			return "", ErrUnavailable
		}
		return "direct", nil
	}
	return "", ErrRemoteFilesUnsupported
}

func (e *RemoteFilesExecutor) connect(ctx context.Context, actor hosts.User, hostID string) (*remote.SSHConnection, error) {
	connection, err := e.Direct.Resolve(ctx, actor, hostID)
	if err != nil {
		return nil, err
	}
	return e.SSH.Connect(ctx, connection, e.HostKey)
}

// run executes a short server-owned command over the host's channel.
func (e *RemoteFilesExecutor) run(ctx context.Context, actor hosts.User, hostID, mode, command string, timeout time.Duration) (string, error) {
	if mode == "agent" {
		output, code, err := e.Shell(ctx, actor, hostID, command, timeout)
		if err != nil {
			return output, err
		}
		if code != 0 {
			return output, fmt.Errorf("%w: %s", ErrInvalid, tailText(output, 400))
		}
		return output, nil
	}
	client, err := e.connect(ctx, actor, hostID)
	if err != nil {
		return "", err
	}
	defer client.Close()
	return client.Run(ctx, command)
}

func (e *RemoteFilesExecutor) Preflight(ctx context.Context, actor hosts.User, source Source) (map[string]string, error) {
	mode, err := e.hostMode(ctx, actor, source.HostID)
	if err != nil {
		return nil, err
	}
	target, err := e.checkPath(source.HostID, mode, source.Path)
	if err != nil {
		return nil, err
	}
	if _, err = validPatterns(source.Includes, true); err != nil {
		return nil, err
	}
	if _, err = validPatterns(source.Excludes, false); err != nil {
		return nil, err
	}
	if mode == "windows" {
		return e.windowsPreflight(ctx, actor, source.HostID, target)
	}
	// Report size and how many entries the backup identity cannot read, so
	// an incomplete backup is visible before it runs.
	output, err := e.run(ctx, actor, source.HostID, mode, "LC_ALL=C; if [ -e "+shellQuote(target)+" ]; then du -sk -- "+shellQuote(target)+" 2>/dev/null | tail -n 1 | cut -f1; echo \"unreadable=$(find "+shellQuote(target)+" ! -readable 2>/dev/null | head -n 1000 | wc -l)\"; else echo missing; fi", 2*time.Minute)
	if err != nil {
		return nil, err
	}
	lines := strings.Split(strings.TrimSpace(strings.ReplaceAll(output, "\r", "")), "\n")
	if len(lines) == 0 || lines[0] == "missing" || strings.TrimSpace(lines[0]) == "" {
		return nil, fmt.Errorf("%w: path does not exist on the host", ErrInvalid)
	}
	detail := "远程路径可读取，约 " + strings.TrimSpace(lines[0]) + " KiB（压缩前）"
	if mode == "agent" {
		detail += "，通过 Agent 通道传输"
	} else {
		detail += "，通过 SSH 流式传输"
	}
	for _, line := range lines[1:] {
		if value, ok := strings.CutPrefix(strings.TrimSpace(line), "unreadable="); ok && value != "0" {
			return nil, fmt.Errorf("%w: %s entries under the path are not readable by the %s account; the backup would be incomplete", ErrInvalid, value, map[string]string{"agent": "Agent", "direct": "SSH"}[mode])
		}
	}
	return map[string]string{"detail": detail}, nil
}

func randomToken() string {
	var raw [8]byte
	_, _ = rand.Read(raw[:])
	return hex.EncodeToString(raw[:])
}

func (e *RemoteFilesExecutor) Backup(ctx context.Context, actor hosts.User, source Source, destination string) (result DatabaseBackupResult, err error) {
	mode, err := e.hostMode(ctx, actor, source.HostID)
	if err != nil {
		return result, err
	}
	target, err := e.checkPath(source.HostID, mode, source.Path)
	if err != nil {
		return result, err
	}
	includes, err := validPatterns(source.Includes, true)
	if err != nil {
		return result, err
	}
	excludes, err := validPatterns(source.Excludes, false)
	if err != nil {
		return result, err
	}
	if mode == "windows" {
		err = e.windowsBackup(ctx, actor, source.HostID, target, includes, excludes, destination)
	} else if mode == "agent" {
		err = e.agentBackup(ctx, actor, source.HostID, target, includes, excludes, destination)
	} else {
		err = e.directBackup(ctx, actor, source.HostID, target, includes, excludes, destination)
	}
	if err != nil {
		_ = os.Remove(destination)
		return result, err
	}
	summary, err := inspectArchive(destination)
	if err != nil {
		_ = os.Remove(destination)
		return result, fmt.Errorf("%w: archive verification failed: %v", ErrInvalid, err)
	}
	if summary.entries == 0 {
		_ = os.Remove(destination)
		return result, fmt.Errorf("%w: remote archive is empty", ErrInvalid)
	}
	checksum, size, err := fileDigest(destination)
	if err != nil {
		return result, err
	}
	metadata := map[string]string{
		"remotePath": target, "transport": map[string]string{"agent": "agent", "windows": "agent-windows", "direct": "direct-ssh"}[mode],
		"entries": strconv.Itoa(summary.entries), "files": strconv.Itoa(summary.files), "contentBytes": strconv.FormatInt(summary.bytes, 10),
		"topLevel": summary.topLevel,
	}
	if len(includes) > 0 {
		metadata["includes"] = strings.Join(includes, ",")
	}
	if len(excludes) > 0 {
		metadata["excludes"] = strings.Join(excludes, ",")
	}
	return DatabaseBackupResult{Size: size, Checksum: checksum, Format: "tar.gz", Metadata: metadata}, nil
}

func (e *RemoteFilesExecutor) directBackup(ctx context.Context, actor hosts.User, hostID, target string, includes, excludes []string, destination string) error {
	client, err := e.connect(ctx, actor, hostID)
	if err != nil {
		return err
	}
	defer client.Close()
	file, err := os.OpenFile(destination, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	writeErr := client.RunToWriter(ctx, tarCreateScript(target, includes, excludes, "-"), file, remoteFilesBackupTimeout)
	return errors.Join(writeErr, file.Close())
}

// sourceSpaceCheck refuses a backup that could fill the host's disk: the archive
// is written there first. Compression is not counted, so the estimate is safe.
func sourceSpaceCheck(target string, excludes []string) string {
	var options strings.Builder
	for _, exclude := range excludes {
		options.WriteString(" --exclude=" + shellQuote(exclude))
	}
	return "need=$(du -sk" + options.String() + " -- " + shellQuote(target) + " 2>/dev/null | cut -f1); free=$(df -Pk -- " + shellQuote(agentStagingDir) + " 2>/dev/null | awk 'NR==2 {print $4}')\n" +
		"if [ -n \"$need\" ] && [ -n \"$free\" ] && [ $((need + 524288)) -gt \"$free\" ]; then echo \"needs up to $((need / 1024)) MB plus 512 MB in reserve, $((free / 1024)) MB is free\"; exit " + strconv.Itoa(agentNoSpaceExit) + "; fi\n"
}

// agentJob runs a script detached on the host at the lowest priority and polls
// for its result, so it outlives the limit on a single command. A cancelled
// context stops the job.
func (e *RemoteFilesExecutor) agentJob(ctx context.Context, actor hosts.User, hostID, script string) (string, int, error) {
	job := agentStagingDir + "/.job-" + randomToken()
	quoted := shellQuote(job)
	cleanup := func(stop bool) {
		cleanupCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		command := "rm -f -- " + quoted + ".*"
		if stop {
			command = "[ -f " + quoted + ".pid ] && kill -- -$(cat " + quoted + ".pid) 2>/dev/null; " + command
		}
		_, _, _ = e.Shell(cleanupCtx, actor, hostID, command, 20*time.Second)
	}
	body := "echo $$ > " + quoted + ".pid\nrenice -n 19 $$ >/dev/null 2>&1; ionice -c3 -p $$ >/dev/null 2>&1\n( " + script + "\n)\nrc=$?\necho $rc > " + quoted + ".rc.new && mv -f " + quoted + ".rc.new " + quoted + ".rc\n"
	start := "umask 077; printf %s " + base64.StdEncoding.EncodeToString([]byte(body)) + " | base64 -d > " + quoted + ".sh || exit 1\n" +
		"nohup setsid sh " + quoted + ".sh > " + quoted + ".out 2>&1 < /dev/null &\necho __STARTED__"
	output, code, err := e.Shell(ctx, actor, hostID, start, time.Minute)
	if err != nil {
		cleanup(true)
		return "", 0, err
	}
	if code != 0 || !strings.Contains(output, "__STARTED__") {
		cleanup(true)
		return output, code, fmt.Errorf("%w: the job could not start on the host: %s", ErrInvalid, tailText(output, 300))
	}
	jobCtx, cancel := context.WithTimeout(ctx, agentJobTimeout)
	defer cancel()
	poll := "if [ -f " + quoted + ".rc ]; then echo __DONE__ $(cat " + quoted + ".rc); tail -c 4096 " + quoted + ".out; elif kill -0 $(cat " + quoted + ".pid 2>/dev/null) 2>/dev/null; then echo __RUNNING__; else echo __GONE__; tail -c 4096 " + quoted + ".out; fi"
	unreachable := 0
	for {
		select {
		case <-jobCtx.Done():
			cleanup(true)
			return "", 0, jobCtx.Err()
		case <-time.After(e.jobPollInterval()):
		}
		output, _, err := e.Shell(jobCtx, actor, hostID, poll, time.Minute)
		if err != nil {
			// A tunnel drop must not fail hours of work: the job keeps running.
			if unreachable++; unreachable < 30 || jobCtx.Err() != nil {
				continue
			}
			cleanup(true)
			return "", 0, err
		}
		unreachable = 0
		switch {
		case strings.Contains(output, "__RUNNING__"):
			continue
		case strings.Contains(output, "__GONE__"):
			cleanup(false)
			return "", 0, fmt.Errorf("%w: the job stopped on the host before finishing (the host may have restarted or run out of memory): %s", ErrInvalid, tailText(output, 300))
		}
		_, rest, _ := strings.Cut(output, "__DONE__")
		rest = strings.TrimSpace(rest)
		first, tail, _ := strings.Cut(rest, "\n")
		status, convErr := strconv.Atoi(strings.TrimSpace(first))
		if convErr != nil {
			cleanup(false)
			return output, 0, fmt.Errorf("%w: unexpected job result: %s", ErrInvalid, tailText(output, 300))
		}
		cleanup(false)
		return tail, status, nil
	}
}

func (e *RemoteFilesExecutor) jobPollInterval() time.Duration {
	if e.JobPoll > 0 {
		return e.JobPoll
	}
	return agentJobPoll
}

func (e *RemoteFilesExecutor) agentBackup(ctx context.Context, actor hosts.User, hostID, target string, includes, excludes []string, destination string) (err error) {
	staging := agentStagingDir + "/.backup-" + randomToken() + ".tar.gz"
	defer func() {
		cleanupCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		_, _, _ = e.Shell(cleanupCtx, actor, hostID, "rm -f -- "+shellQuote(staging), 20*time.Second)
	}()
	// The Agent shell may be root's (via the root broker); hand the archive to
	// the staging directory's owner so the Agent's file channel can read it.
	script := "umask 077\n" + sourceSpaceCheck(target, excludes) + "(\n" + tarCreateScript(target, includes, excludes, staging) + "\n)\nstatus=$?\nchown --reference=" + shellQuote(agentStagingDir) + " -- " + shellQuote(staging) + " 2>/dev/null\nexit $status"
	output, code, err := e.agentJob(ctx, actor, hostID, script)
	if err != nil {
		return err
	}
	if code == agentNoSpaceExit {
		return fmt.Errorf("%w: not enough free space on the host for the temporary archive: %s; free some space or exclude large directories", ErrInvalid, tailText(output, 200))
	}
	if code != 0 {
		return fmt.Errorf("%w: tar failed on the host (exit %d): %s", ErrInvalid, code, tailText(output, 600))
	}
	_, _, err = e.AgentFiles.DownloadVerified(ctx, actor, hostID, staging, destination)
	return err
}

// RestoreTarget resolves the extraction directory and reports whether the
// archived top-level entry already exists there.
func (e *RemoteFilesExecutor) RestoreTarget(ctx context.Context, actor hosts.User, source Source, requested string) (string, bool, error) {
	mode, err := e.hostMode(ctx, actor, source.HostID)
	if err != nil {
		return "", false, err
	}
	original, err := e.checkPath(source.HostID, mode, source.Path)
	if err != nil {
		return "", false, err
	}
	targetDir := path.Dir(original)
	if mode == "windows" {
		targetDir = windowsDir(original)
	}
	if strings.TrimSpace(requested) != "" {
		checked, err := e.checkPath(source.HostID, mode, requested)
		if err != nil {
			return "", false, err
		}
		// The archive holds the directory itself: choosing that same directory
		// means in place, not a copy nested inside it.
		if checked != original {
			targetDir = checked
		}
	}
	entry := path.Join(targetDir, path.Base(original))
	if mode == "windows" {
		exists, err := e.windowsRestoreTarget(ctx, actor, source.HostID, targetDir, entry)
		return targetDir, exists, err
	}
	// Check that the restoring identity (root over SSH, or the unprivileged
	// Agent account) can create the tree and overwrite what already exists,
	// so a restore is blocked up front instead of failing half-way.
	script := "if [ -e " + shellQuote(entry) + " ]; then echo exists; echo \"unwritable=$(find " + shellQuote(entry) + " ! -writable 2>/dev/null | head -n 1000 | wc -l)\"; else echo absent; fi\n" +
		"d=" + shellQuote(targetDir) + "; while [ ! -e \"$d\" ]; do d=$(dirname \"$d\"); done; [ -w \"$d\" ] || echo dir-readonly"
	output, err := e.run(ctx, actor, source.HostID, mode, script, time.Minute)
	if err != nil {
		return "", false, err
	}
	account := map[string]string{"agent": "the Agent account", "direct": "the SSH user"}[mode]
	if strings.Contains(output, "dir-readonly") {
		return "", false, fmt.Errorf("%w: %s cannot write to %s; choose a writable restore directory", ErrInvalid, account, targetDir)
	}
	for _, line := range strings.Split(strings.ReplaceAll(output, "\r", ""), "\n") {
		if value, ok := strings.CutPrefix(strings.TrimSpace(line), "unwritable="); ok && value != "0" {
			return "", false, fmt.Errorf("%w: %s entries under %s are not writable by %s; restore into another directory%s", ErrInvalid, value, entry, account, map[string]string{"agent": " or use a Direct SSH (root) connection", "direct": ""}[mode])
		}
	}
	return targetDir, strings.Contains(output, "exists"), nil
}

func tarExtractScript(targetDir, input string) string {
	return "LC_ALL=C; export LC_ALL\n" +
		"mkdir -p -- " + shellQuote(targetDir) + " && cd -- " + shellQuote(targetDir) + " || exit 2\n" +
		"set --\n" +
		"if tar --version 2>/dev/null | grep -q 'GNU tar'; then set -- --numeric-owner --no-same-permissions; fi\n" +
		"tar \"$@\" -xzf " + shellQuote(input)
}

func (e *RemoteFilesExecutor) Restore(ctx context.Context, actor hosts.User, source Source, archivePath, targetDir string) error {
	mode, err := e.hostMode(ctx, actor, source.HostID)
	if err != nil {
		return err
	}
	if targetDir, err = e.checkPath(source.HostID, mode, targetDir); err != nil {
		return err
	}
	if _, err = inspectArchive(archivePath); err != nil {
		return fmt.Errorf("%w: archive is not readable: %v", ErrInvalid, err)
	}
	if mode == "windows" {
		return e.windowsRestore(ctx, actor, source.HostID, archivePath, targetDir)
	}
	if mode == "agent" {
		staging := agentStagingDir + "/.restore-" + randomToken() + ".tar.gz"
		defer func() {
			cleanupCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			_, _, _ = e.Shell(cleanupCtx, actor, source.HostID, "rm -f -- "+shellQuote(staging), 20*time.Second)
		}()
		if err = e.AgentFiles.UploadFile(ctx, actor, source.HostID, staging, archivePath); err != nil {
			return err
		}
		output, code, runErr := e.agentJob(ctx, actor, source.HostID, tarExtractScript(targetDir, staging))
		if runErr != nil {
			return runErr
		}
		if code != 0 {
			return fmt.Errorf("%w: extraction failed on the host (exit %d): %s", ErrInvalid, code, tailText(output, 600))
		}
		return nil
	}
	file, err := os.Open(archivePath)
	if err != nil {
		return err
	}
	defer file.Close()
	client, err := e.connect(ctx, actor, source.HostID)
	if err != nil {
		return err
	}
	defer client.Close()
	_, err = client.RunFromReader(ctx, tarExtractScript(targetDir, "-"), file, remoteFilesBackupTimeout)
	return err
}

// VerifyRestore checks that the restored tree exists and that a sample of
// archived regular files is present with the archived sizes.
func (e *RemoteFilesExecutor) VerifyRestore(ctx context.Context, actor hosts.User, source Source, archivePath, targetDir string) error {
	mode, err := e.hostMode(ctx, actor, source.HostID)
	if err != nil {
		return err
	}
	if targetDir, err = e.checkPath(source.HostID, mode, targetDir); err != nil {
		return err
	}
	if mode == "windows" {
		return e.windowsVerifyRestore(ctx, actor, source.HostID, archivePath, targetDir)
	}
	summary, err := inspectArchive(archivePath)
	if err != nil {
		return err
	}
	var script strings.Builder
	script.WriteString("cd -- " + shellQuote(targetDir) + " || exit 2\n[ -e " + shellQuote(summary.topLevel) + " ] || { echo missing-top; exit 3; }\n")
	for _, sample := range summary.samples {
		script.WriteString("printf '%s\\n' \"$(stat -c %s -- " + shellQuote(sample.name) + " 2>/dev/null || echo -)\"\n")
	}
	output, err := e.run(ctx, actor, source.HostID, mode, script.String(), 2*time.Minute)
	if err != nil {
		return fmt.Errorf("restored tree verification failed: %w", err)
	}
	lines := strings.Split(strings.TrimSpace(strings.ReplaceAll(output, "\r", "")), "\n")
	if len(summary.samples) > 0 && len(lines) < len(summary.samples) {
		return fmt.Errorf("%w: restored tree verification returned incomplete output", ErrInvalid)
	}
	offset := len(lines) - len(summary.samples)
	for index, sample := range summary.samples {
		got := strings.TrimSpace(lines[offset+index])
		if got != strconv.FormatInt(sample.size, 10) {
			return fmt.Errorf("%w: restored file %s has size %s, archive has %d", ErrInvalid, sample.name, got, sample.size)
		}
	}
	return nil
}

type archiveSample struct {
	name string
	size int64
}

type archiveSummary struct {
	entries, files int
	bytes          int64
	topLevel       string
	samples        []archiveSample
}

// inspectArchive reads the whole gzip/tar stream, which proves the archive is
// complete, and collects a bounded, evenly spread sample of regular files.
func inspectArchive(archivePath string) (archiveSummary, error) {
	var summary archiveSummary
	file, err := os.Open(archivePath)
	if err != nil {
		return summary, err
	}
	defer file.Close()
	zipped, err := gzip.NewReader(file)
	if err != nil {
		return summary, err
	}
	defer zipped.Close()
	reader := tar.NewReader(zipped)
	var all []archiveSample
	for {
		header, nextErr := reader.Next()
		if errors.Is(nextErr, io.EOF) {
			break
		}
		if nextErr != nil {
			return summary, nextErr
		}
		if err := validateTarHeader(header); err != nil {
			return summary, err
		}
		name := strings.TrimPrefix(path.Clean(header.Name), "./")
		if summary.topLevel == "" {
			summary.topLevel, _, _ = strings.Cut(name, "/")
		}
		summary.entries++
		if header.Typeflag == tar.TypeReg {
			summary.files++
			summary.bytes += header.Size
			if len(all) < 4096 {
				all = append(all, archiveSample{name: name, size: header.Size})
			}
		}
		if _, copyErr := io.Copy(io.Discard, reader); copyErr != nil {
			return summary, copyErr
		}
	}
	if len(all) <= verifySamples {
		summary.samples = all
	} else {
		step := float64(len(all)) / float64(verifySamples)
		for index := 0; index < verifySamples; index++ {
			summary.samples = append(summary.samples, all[int(float64(index)*step)])
		}
	}
	return summary, nil
}

func fileDigest(filePath string) (string, int64, error) {
	file, err := os.Open(filePath)
	if err != nil {
		return "", 0, err
	}
	defer file.Close()
	hash := sha256.New()
	size, err := io.Copy(hash, file)
	if err != nil {
		return "", 0, err
	}
	return hex.EncodeToString(hash.Sum(nil)), size, nil
}

func tailText(value string, limit int) string {
	value = strings.TrimSpace(strings.ReplaceAll(value, "\r", ""))
	if len(value) <= limit {
		return value
	}
	return "…" + value[len(value)-limit:]
}

// remoteFilesInPlace reports whether a host directory restore extracts back
// over the original location, which requires a safety backup first.
func remoteFilesInPlace(source Source, targetDir string) bool {
	if !remoteFilesSource(source) {
		return false
	}
	if original, err := lexicalPath(source.Path); err == nil {
		return path.Dir(original) == path.Clean(targetDir)
	}
	if original, err := windowsPath(source.Path); err == nil {
		if target, targetErr := windowsPath(targetDir); targetErr == nil {
			return strings.EqualFold(windowsDir(original), target)
		}
	}
	return false
}

func (s *Service) remoteFilesRestorePlan(ctx context.Context, actor hosts.User, artifactID string, item Artifact, targetPath string) RestorePlan {
	plan := RestorePlan{ID: uuid.NewString(), ArtifactID: artifactID, SourceKind: item.Source.Kind,
		Steps:     []string{"校验 Artifact SHA256 与归档结构", "检查目标主机路径与覆盖冲突", "通过 SSH / Agent 通道传输并解压", "抽样比对恢复后的文件大小"},
		Conflicts: []string{}, Warnings: []string{}, RequiresConfirm: true, Cancellable: false, CanExecute: true}
	if s.FilesExecutor == nil {
		plan.Warnings = append(plan.Warnings, "主机目录恢复执行器未配置")
		plan.CanExecute = false
		return plan
	}
	target, exists, err := s.FilesExecutor.RestoreTarget(ctx, actor, item.Source, targetPath)
	if err != nil {
		plan.Warnings = append(plan.Warnings, "目标路径预检未通过: "+safeError(err))
		plan.CanExecute = false
		return plan
	}
	plan.TargetPath = target
	if exists {
		plan.Conflicts = append(plan.Conflicts, "目标位置已存在同名目录：恢复会覆盖归档中的同名文件，归档外的文件保留")
	}
	if remoteFilesInPlace(item.Source, target) {
		plan.RequiresSafetyBackup = exists
		if exists {
			plan.Warnings = append(plan.Warnings, "原位恢复：执行前会先对当前目录创建安全备份，失败时可一键回滚")
		}
	}
	if item.Verification != VerificationVerified {
		plan.Warnings = append(plan.Warnings, "Artifact 尚未完成完整性校验")
		plan.CanExecute = false
	}
	return plan
}
