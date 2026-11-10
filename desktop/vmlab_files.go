//go:build windows

package main

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Files move between this computer and a running machine over SSH with the
// lab key (Windows' ssh.exe; nothing to set up): a folder is listed with
// find, a file goes in through cat and comes out through cat. The lab's user
// has sudo without a password, so every folder can be browsed; what is
// uploaded under the user's home belongs to the user.

const labUploadLimit = 16 << 30

type labFileEntry struct {
	Name     string    `json:"name"`
	Dir      bool      `json:"dir"`
	Link     bool      `json:"link,omitempty"`
	Size     int64     `json:"size"`
	Modified time.Time `json:"modified"`
}

// guestPath cleans an absolute path inside a machine.
func guestPath(value string) (string, error) {
	if value == "" || !strings.HasPrefix(value, "/") || strings.ContainsAny(value, "\x00\r\n") {
		return "", errors.New("give an absolute path inside the machine, like /home/lab")
	}
	return path.Clean(value), nil
}

func guestName(value string) error {
	if value == "" || value == "." || value == ".." || strings.ContainsAny(value, "/\x00\r\n") || len(value) > 255 {
		return errors.New("the file name is not valid inside the machine")
	}
	return nil
}

// sshStream runs one command on a machine with stdin and stdout connected.
func (l *Lab) sshStream(ctx context.Context, vm labVM, command string, stdin io.Reader, stdout io.Writer) error {
	program, err := sshProgram()
	if err != nil {
		return err
	}
	run := exec.CommandContext(ctx, program, l.sshArgs(vm, command)...)
	run.SysProcAttr = hiddenProcess()
	run.Stdin, run.Stdout = stdin, stdout
	var stderr bytes.Buffer
	run.Stderr = &stderr
	if err := run.Run(); err != nil {
		if message := strings.TrimSpace(stderr.String()); message != "" {
			return errors.New(clip(message, 300))
		}
		return err
	}
	return nil
}

func (l *Lab) runningMachine(id string) (labVM, error) {
	vm, err := l.machine(id)
	if err != nil {
		return vm, err
	}
	if !l.running(vm) {
		return vm, errors.New("start the machine first: files move while it runs")
	}
	return vm, nil
}

// listFiles lists a folder inside a machine, folders first.
func (l *Lab) listFiles(id, dir string) (string, []labFileEntry, error) {
	vm, err := l.runningMachine(id)
	if err != nil {
		return "", nil, err
	}
	if dir == "" {
		dir = "/home/" + vm.Username
	}
	if dir, err = guestPath(dir); err != nil {
		return "", nil, err
	}
	var out bytes.Buffer
	command := "sudo find " + shellQuote(dir) + " -mindepth 1 -maxdepth 1 -printf '%y\\t%s\\t%T@\\t%f\\n'"
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if err := l.sshStream(ctx, vm, command, nil, &out); err != nil {
		if strings.Contains(err.Error(), "No such file") {
			return dir, nil, fmt.Errorf("%s does not exist inside the machine", dir)
		}
		return dir, nil, err
	}
	entries := []labFileEntry{}
	scanner := bufio.NewScanner(&out)
	scanner.Buffer(make([]byte, 64<<10), 1<<20)
	for scanner.Scan() {
		fields := strings.SplitN(scanner.Text(), "\t", 4)
		if len(fields) != 4 {
			continue
		}
		size, _ := strconv.ParseInt(fields[1], 10, 64)
		seconds, _ := strconv.ParseFloat(fields[2], 64)
		entries = append(entries, labFileEntry{Name: fields[3], Dir: fields[0] == "d", Link: fields[0] == "l", Size: size, Modified: time.Unix(int64(seconds), 0)})
		if len(entries) >= 5000 {
			break
		}
	}
	sort.Slice(entries, func(a, b int) bool {
		if entries[a].Dir != entries[b].Dir {
			return entries[a].Dir
		}
		return strings.ToLower(entries[a].Name) < strings.ToLower(entries[b].Name)
	})
	return dir, entries, nil
}

// ownerFor is who owns what is put at target: the lab user under its home.
func ownerFor(vm labVM, target string) string {
	home := "/home/" + vm.Username
	if target == home || strings.HasPrefix(target, home+"/") {
		return vm.Username
	}
	return ""
}

// uploadFile writes what body holds to dir/name inside a running machine;
// it appears under its name only once all of it arrived.
func (l *Lab) uploadFile(ctx context.Context, id, dir, name string, body io.Reader) error {
	vm, err := l.runningMachine(id)
	if err != nil {
		return err
	}
	if dir, err = guestPath(dir); err != nil {
		return err
	}
	if err := guestName(name); err != nil {
		return err
	}
	target := path.Join(dir, name)
	script := "set -e; mkdir -p \"$1\"; cat > \"$2.part\"; mv -f \"$2.part\" \"$2\""
	if owner := ownerFor(vm, target); owner != "" {
		script += "; chown " + owner + ": \"$2\""
	}
	command := "sudo sh -c " + shellQuote(script) + " _ " + shellQuote(dir) + " " + shellQuote(target)
	limited := &io.LimitedReader{R: body, N: labUploadLimit + 1}
	if err := l.sshStream(ctx, vm, command, limited, io.Discard); err != nil {
		_, _ = l.runSSH(context.Background(), vm, "sudo rm -f "+shellQuote(target+".part"), 30*time.Second)
		return fmt.Errorf("the upload did not finish: %w", err)
	}
	if limited.N <= 0 {
		_, _ = l.runSSH(context.Background(), vm, "sudo rm -f "+shellQuote(target), 30*time.Second)
		return fmt.Errorf("a file is at most %d GB", labUploadLimit>>30)
	}
	l.remember(id, labHistory{Kind: "file:upload", Detail: target})
	return nil
}

// downloadFile copies a file from a running machine to Downloads, as a job.
func (l *Lab) downloadFile(id, file string) (*labJob, string, error) {
	vm, err := l.runningMachine(id)
	if err != nil {
		return nil, "", err
	}
	if file, err = guestPath(file); err != nil {
		return nil, "", err
	}
	dir, err := exportDir()
	if err != nil {
		return nil, "", err
	}
	sizeText, err := l.runSSH(context.Background(), vm, "sudo stat -L -c %s "+shellQuote(file)+" && sudo test -f "+shellQuote(file), 30*time.Second)
	if err != nil {
		return nil, "", fmt.Errorf("%s is not a file inside the machine", file)
	}
	size, _ := strconv.ParseInt(strings.TrimSpace(strings.SplitN(sizeText, "\n", 2)[0]), 10, 64)
	if free := diskFreeMB(dir); free > 0 && size>>20+256 > free {
		return nil, "", fmt.Errorf("%s has %d MB free; the file is %d MB", dir, free, size>>20)
	}
	local := uniquePath(filepath.Join(dir, safeLocalName(path.Base(file))))
	job, err := l.startJob("download", id, "Downloading "+path.Base(file)+" from "+vm.Name, func(ctx context.Context, job *labJob) error {
		out, err := os.OpenFile(local+".part", os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err != nil {
			return err
		}
		counter := &progressWriter{out: out, total: size, report: func(done float64) {
			l.report(job, done, fmt.Sprintf("Downloading %s (%.0f%%)", path.Base(file), done*100))
		}}
		err = l.sshStream(ctx, vm, "sudo cat "+shellQuote(file), nil, counter)
		closeErr := out.Close()
		if err == nil {
			err = closeErr
		}
		if err != nil {
			os.Remove(local + ".part")
			return err
		}
		if err := os.Rename(local+".part", local); err != nil {
			return err
		}
		l.report(job, 1, "Saved to "+local)
		revealFile(local)
		return nil
	})
	return job, local, err
}

// makeFolder and removeEntry change a running machine's files.
func (l *Lab) makeFolder(id, dir string) error {
	vm, err := l.runningMachine(id)
	if err != nil {
		return err
	}
	if dir, err = guestPath(dir); err != nil {
		return err
	}
	script := "mkdir -p " + shellQuote(dir)
	if owner := ownerFor(vm, dir); owner != "" {
		script += " && chown " + owner + ": " + shellQuote(dir)
	}
	if output, err := l.runSSH(context.Background(), vm, "sudo sh -c "+shellQuote(script), 30*time.Second); err != nil {
		return fmt.Errorf("could not create the folder: %s", clip(output, 200))
	}
	return nil
}

// removeEntry deletes a file, or a folder only when it is empty.
func (l *Lab) removeEntry(id, target string) error {
	vm, err := l.runningMachine(id)
	if err != nil {
		return err
	}
	if target, err = guestPath(target); err != nil {
		return err
	}
	if target == "/" || strings.Count(target, "/") < 2 && !strings.HasPrefix(target, "/tmp") {
		return errors.New("that belongs to the system; remove it from the console if you mean it")
	}
	command := "sudo sh -c " + shellQuote("if [ -d \"$1\" ] && [ ! -L \"$1\" ]; then rmdir \"$1\"; else rm -f \"$1\"; fi") + " _ " + shellQuote(target)
	if output, err := l.runSSH(context.Background(), vm, command, 30*time.Second); err != nil {
		if strings.Contains(output, "not empty") {
			return errors.New("the folder is not empty; empty it first or remove it from the console")
		}
		return fmt.Errorf("could not remove it: %s", clip(output, 200))
	}
	l.remember(id, labHistory{Kind: "file:remove", Detail: target})
	return nil
}

// safeLocalName makes a name from inside the machine one Windows accepts.
func safeLocalName(name string) string {
	name = strings.Map(func(r rune) rune {
		if r < 32 || strings.ContainsRune(`<>:"/\|?*`, r) {
			return '_'
		}
		return r
	}, name)
	name = strings.TrimRight(name, ". ")
	if name == "" {
		name = "file"
	}
	return name
}

// uniquePath adds (2), (3)... before the extension while the path is taken.
func uniquePath(target string) string {
	if _, err := os.Stat(target); errors.Is(err, os.ErrNotExist) {
		return target
	}
	extension := filepath.Ext(target)
	stem := strings.TrimSuffix(target, extension)
	for number := 2; ; number++ {
		candidate := fmt.Sprintf("%s (%d)%s", stem, number, extension)
		if _, err := os.Stat(candidate); errors.Is(err, os.ErrNotExist) {
			return candidate
		}
	}
}

type progressWriter struct {
	out    io.Writer
	total  int64
	done   int64
	last   time.Time
	report func(float64)
}

func (w *progressWriter) Write(data []byte) (int, error) {
	count, err := w.out.Write(data)
	w.done += int64(count)
	if w.total > 0 && time.Since(w.last) > 300*time.Millisecond {
		w.last = time.Now()
		w.report(min(0.99, float64(w.done)/float64(w.total)))
	}
	return count, err
}
