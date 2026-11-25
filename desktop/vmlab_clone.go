//go:build windows

package main

import (
	"archive/zip"
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// A machine can be cloned, exported to one file and imported from one.
//
// A clone copies only what its disk changed from the base image. It must
// not appear as the same host twice: its first start is without a network
// (QEMU's restrict=on; SSH still reaches it through its forward), and while
// the panel cannot see it, it is given a new machine-id and the Agent's
// enrollment is removed. It then starts normally and, when asked, installs
// the Agent afresh as a new host.
//
// An export is a zip of machine.json (its settings, as the lab keeps them,
// without anything about this computer) and disk.qcow2, a standalone disk
// that needs no base image. An import makes a new machine from one, either
// as the same host moved here, or as a new one (the clone's treatment).

const labExportPrefix = "ServerPanel-VM-"

type labCloneRequest struct {
	Name         string `json:"name"`
	AgentCommand string `json:"agentCommand"`
	Start        bool   `json:"start"`
}

type labImportRequest struct {
	Path         string `json:"path"`
	Name         string `json:"name"`
	NewIdentity  bool   `json:"newIdentity"`
	AgentCommand string `json:"agentCommand"`
	Start        bool   `json:"start"`
	// A disk made by other software: what is on it and the machine around it.
	ImageID    string `json:"imageId,omitempty"`
	Username   string `json:"username,omitempty"`
	CPUs       int    `json:"cpus,omitempty"`
	MemoryMB   int    `json:"memoryMb,omitempty"`
	DiskGB     int    `json:"diskGb,omitempty"`
	LabNetwork bool   `json:"labNetwork,omitempty"`
	Autostart  bool   `json:"autostart,omitempty"`
}

type labExport struct {
	Format     int       `json:"format"`
	Client     string    `json:"client"`
	ExportedAt time.Time `json:"exportedAt"`
	Machine    labVM     `json:"machine"`
}

// labIdentityReset runs inside a clone: the Agent forgets its enrollment and
// the system gets a new machine-id, which the panel knows hosts by.
const labIdentityReset = "sudo sh -c 'systemctl disable --now server-panel-agent-v8.service server-panel-software-broker.service server-panel-docker-broker.service >/dev/null 2>&1; " +
	"rm -rf /etc/server-panel-agent-v8 /etc/server-panel-agent; rm -f /etc/machine-id /var/lib/dbus/machine-id; systemd-machine-id-setup >/dev/null 2>&1; " +
	"if [ -d /var/lib/dbus ]; then ln -sf /etc/machine-id /var/lib/dbus/machine-id; fi; cat /etc/machine-id'"

func newMAC() string {
	mac := make([]byte, 3)
	_, _ = rand.Read(mac)
	return fmt.Sprintf("52:54:00:%02x:%02x:%02x", mac[0], mac[1], mac[2])
}

// portable is a machine's settings without anything that belongs to this
// computer or to its last run.
func portable(vm labVM) labVM {
	return labVM{
		Name: vm.Name, ImageID: vm.ImageID, CPUs: vm.CPUs, MemoryMB: vm.MemoryMB, DiskGB: vm.DiskGB,
		Username: vm.Username, Password: vm.Password, PasswordHash: vm.PasswordHash, Agent: vm.Agent,
		Note: vm.Note, Group: vm.Group, Forwards: vm.Forwards, Standalone: vm.Standalone, LabIP: vm.LabIP,
		DataDisks: append([]labDataDisk(nil), vm.DataDisks...),
	}
}

// checkNewName validates a name for a new machine.
func (l *Lab) checkNewName(name string) error {
	if !labNamePattern.MatchString(name) {
		return errors.New("the name must start with a letter and use 2 to 31 lowercase letters, digits or -")
	}
	for _, vm := range l.machines() {
		if vm.Name == name {
			return errors.New("a machine with this name already exists")
		}
	}
	return nil
}

// qemuImgProgress runs qemu-img with -p and reports its progress (0 to 1).
func qemuImgProgress(ctx context.Context, program string, args []string, progress func(float64)) error {
	command := exec.CommandContext(ctx, program, args...)
	command.SysProcAttr = hiddenProcess()
	stdout, err := command.StdoutPipe()
	if err != nil {
		return err
	}
	var stderr bytes.Buffer
	command.Stderr = &stderr
	if err := command.Start(); err != nil {
		return err
	}
	percent := regexp.MustCompile(`\(([0-9.]+)/100%\)`)
	scanner := bufio.NewScanner(stdout)
	scanner.Split(func(data []byte, atEOF bool) (int, []byte, error) {
		if index := bytes.IndexAny(data, "\r\n"); index >= 0 {
			return index + 1, data[:index], nil
		}
		if atEOF && len(data) > 0 {
			return len(data), data, nil
		}
		return 0, nil, nil
	})
	for scanner.Scan() {
		if match := percent.FindStringSubmatch(scanner.Text()); match != nil {
			if value, err := strconv.ParseFloat(match[1], 64); err == nil {
				progress(value / 100)
			}
		}
	}
	if err := command.Wait(); err != nil {
		return fmt.Errorf("qemu-img: %s", clip(stderr.String(), 300))
	}
	return nil
}

// stoppedForCopy claims a stopped machine for reading its disk.
func (l *Lab) stoppedForCopy(id, what string) (labVM, error) {
	vm, err := l.machine(id)
	if err != nil {
		return vm, err
	}
	if l.running(vm) {
		return vm, errors.New("shut the machine down first: its disk is copied while it is off, so the copy is consistent")
	}
	if !l.claim(id, what) {
		return vm, errors.New("the machine is busy")
	}
	return vm, nil
}

func (l *Lab) copyNeedsMB(disk string) int64 {
	info, err := os.Stat(disk)
	if err != nil {
		return 2048
	}
	return info.Size()>>20 + 1024
}

func (l *Lab) clone(sourceID string, request labCloneRequest) (*labJob, labVM, error) {
	// Check what the user typed before the engine, so a bad name is
	// reported as such even where QEMU is not installed yet.
	request.Name = strings.TrimSpace(request.Name)
	if err := l.checkNewName(request.Name); err != nil {
		return nil, labVM{}, err
	}
	engine := l.refreshEngine(false)
	if !engine.Found {
		return nil, labVM{}, errors.New("install QEMU first")
	}
	if !validAgentCommand(request.AgentCommand) {
		return nil, labVM{}, errors.New("the Agent install command is not the panel's own")
	}
	source, err := l.stoppedForCopy(sourceID, "being cloned")
	if err != nil {
		return nil, labVM{}, err
	}
	sourceDisk := filepath.Join(l.vmDir(source.ID), "disk.qcow2")
	image, known := labImageByID(source.ImageID)
	base := ""
	if !source.Standalone {
		if !known {
			l.release(sourceID)
			return nil, labVM{}, errors.New("unknown image")
		}
		base = l.imagePath(image)
	}
	if need := l.copyNeedsMB(sourceDisk); engine.DiskFree > 0 && engine.DiskFree < need {
		l.release(sourceID)
		return nil, labVM{}, fmt.Errorf("the disk holding the lab has only %d MB free; free some space first", engine.DiskFree)
	}
	vm := portable(source)
	vm.ID, vm.Name, vm.MAC, vm.CreatedAt = shortID(), request.Name, newMAC(), time.Now()
	vm.Forwards, vm.Agent, vm.Isolated = nil, false, true
	vm.Note = "clone of " + source.Name
	if vm.LabIP != "" {
		if vm.LabIP, err = l.nextLabIP(""); err != nil {
			l.release(sourceID)
			return nil, labVM{}, err
		}
	}
	job, err := l.startJob("clone", vm.ID, "Cloning "+source.Name, func(ctx context.Context, job *labJob) error {
		if err := os.MkdirAll(l.vmDir(vm.ID), 0o700); err != nil {
			l.release(sourceID)
			return err
		}
		args := []string{"convert", "-p", "-f", "qcow2", "-O", "qcow2"}
		if base != "" {
			// Only what the source changed from its image is copied.
			args = append(args, "-B", base, "-F", "qcow2")
		}
		args = append(args, sourceDisk, filepath.Join(l.vmDir(vm.ID), "disk.qcow2"))
		err := qemuImgProgress(ctx, qemuImgFor(engine.Path), args, func(done float64) {
			l.report(job, 0.02+0.5*done, fmt.Sprintf("Copying %s's disk (%.0f%%)", source.Name, done*100))
		})
		if err == nil {
			err = l.copyDataDisks(ctx, job, source, vm.ID, engine.Path, 0.52)
		}
		l.release(sourceID)
		if err != nil {
			os.RemoveAll(l.vmDir(vm.ID))
			return err
		}
		return l.firstStart(ctx, job, vm, true, request.AgentCommand, request.Start)
	})
	if err != nil {
		l.release(sourceID)
	}
	return job, vm, err
}

// firstStart saves a machine made from another one's disk, gives it its own
// identity when asked and starts it.
func (l *Lab) firstStart(ctx context.Context, job *labJob, vm labVM, newIdentity bool, agentCommand string, start bool) error {
	vm.Isolated = newIdentity
	if err := l.saveMachine(vm); err != nil {
		os.RemoveAll(l.vmDir(vm.ID))
		return err
	}
	if err := l.writeSeed(vm, ""); err != nil {
		os.RemoveAll(l.vmDir(vm.ID))
		return err
	}
	if newIdentity {
		discard := func(err error) error {
			if current, e := l.machine(vm.ID); e == nil {
				_ = l.kill(current)
			}
			time.Sleep(time.Second)
			os.RemoveAll(l.vmDir(vm.ID))
			return err
		}
		l.report(job, 0.55, "Starting "+vm.Name+" without a network to give it its own identity")
		if err := l.boot(vm.ID); err != nil {
			return discard(err)
		}
		if err := l.waitReady(ctx, job, vm.ID, false); err != nil {
			return discard(err)
		}
		current, err := l.machine(vm.ID)
		if err != nil {
			return discard(err)
		}
		output, err := l.runSSH(ctx, current, labIdentityReset, 2*time.Minute)
		if err != nil || len(strings.TrimSpace(output)) < 32 {
			return discard(fmt.Errorf("could not give the copy its own identity: %s", clip(output, 300)))
		}
		logf("vmlab: %s has machine-id %s", vm.Name, strings.TrimSpace(output))
		l.report(job, 0.8, "Restarting "+vm.Name+" with its network")
		if askShutdown(current) == nil {
			for wait := 0; wait < 120 && l.running(current); wait++ {
				time.Sleep(500 * time.Millisecond)
			}
		}
		_ = l.kill(current)
		if err := l.updateMachine(vm.ID, func(vm *labVM) { vm.Isolated, vm.Want, vm.PID = false, "stopped", 0 }); err != nil {
			return err
		}
	}
	if agentCommand != "" {
		start = true
	}
	if !start {
		l.report(job, 1, vm.Name+" is ready")
		return nil
	}
	l.report(job, 0.85, "Starting "+vm.Name)
	if err := l.boot(vm.ID); err != nil {
		return fmt.Errorf("the machine was created but did not start: %w", err)
	}
	if err := l.waitReady(ctx, job, vm.ID, false); err != nil {
		return fmt.Errorf("%s is running but not ready: %w", vm.Name, err)
	}
	if agentCommand != "" {
		l.report(job, 0.98, "Installing the Agent on "+vm.Name)
		current, err := l.machine(vm.ID)
		if err != nil {
			return err
		}
		output, err := l.runSSH(ctx, current, "sudo sh -c "+shellQuote(guestAgentCommand(agentCommand)), 15*time.Minute)
		if err != nil {
			l.recordEvent(vm.ID, labEventAgentFailed, clip(output, 500), nil)
			return fmt.Errorf("the install did not finish: %s", clip(output, 600))
		}
		if err := l.agentRunning(ctx, current); err != nil {
			l.recordEvent(vm.ID, labEventAgentFailed, err.Error(), nil)
			return err
		}
		l.recordEvent(vm.ID, labEventReady, "", func(vm *labVM) { vm.Agent = true })
	}
	l.report(job, 1, vm.Name+" is ready")
	return nil
}

// ---- export ----

func exportDir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	dir := filepath.Join(home, "Downloads")
	return dir, os.MkdirAll(dir, 0o700)
}

// exportMachine writes a stopped machine to Downloads: as one zip this lab
// imports again (format "" or "lab"), or as a bare qcow2 or vmdk disk for
// other software.
func (l *Lab) exportMachine(id, format string) (*labJob, string, error) {
	switch format {
	case "", "lab", "qcow2", "vmdk":
	default:
		return nil, "", errors.New("export as lab, qcow2 or vmdk")
	}
	engine := l.refreshEngine(false)
	if !engine.Found {
		return nil, "", errors.New("install QEMU first")
	}
	dir, err := exportDir()
	if err != nil {
		return nil, "", err
	}
	vm, err := l.machine(id)
	if err != nil {
		return nil, "", err
	}
	if l.running(vm) {
		return nil, "", errors.New("shut the machine down first: its disk is copied while it is off, so the copy is consistent")
	}
	disk := filepath.Join(l.vmDir(id), "disk.qcow2")
	if need := l.copyNeedsMB(disk) * 2; diskFreeMB(dir) > 0 && diskFreeMB(dir) < need {
		return nil, "", fmt.Errorf("%s has %d MB free; the export needs about %d MB", dir, diskFreeMB(dir), need)
	}
	stamp := vm.Name + "-" + time.Now().Format("20060102-1504")
	if format == "qcow2" || format == "vmdk" {
		path := filepath.Join(dir, stamp+"."+format)
		arguments := []string{"convert", "-p", "-f", "qcow2", "-O", format}
		if format == "qcow2" {
			arguments = append(arguments, "-c")
		} else {
			// One growing file that VMware Workstation, ESXi uploads and VirtualBox all open.
			arguments = append(arguments, "-o", "subformat=streamOptimized")
		}
		arguments = append(arguments, disk, path+".part")
		job, err := l.startJob("export", id, "Exporting "+vm.Name, func(ctx context.Context, job *labJob) error {
			defer os.Remove(path + ".part")
			if err := qemuImgProgress(ctx, qemuImgFor(engine.Path), arguments, func(done float64) {
				l.report(job, 0.02+0.96*done, fmt.Sprintf("Writing %s's disk (%.0f%%)", vm.Name, done*100))
			}); err != nil {
				return err
			}
			if err := os.Rename(path+".part", path); err != nil {
				return err
			}
			l.report(job, 1, "Exported to "+path)
			return nil
		})
		return job, path, err
	}
	path := filepath.Join(dir, labExportPrefix+stamp+".zip")
	job, err := l.startJob("export", id, "Exporting "+vm.Name, func(ctx context.Context, job *labJob) error {
		flat := path + ".disk.part"
		defer os.Remove(flat)
		// The whole system in one disk, compressed, with no snapshots.
		err := qemuImgProgress(ctx, qemuImgFor(engine.Path), []string{"convert", "-p", "-c", "-f", "qcow2", "-O", "qcow2", disk, flat}, func(done float64) {
			l.report(job, 0.02+0.78*done, fmt.Sprintf("Writing %s's disk (%.0f%%)", vm.Name, done*100))
		})
		if err != nil {
			return err
		}
		var data []string
		for _, disk := range vm.DataDisks {
			part := path + "." + dataDiskFile(disk.ID) + ".part"
			defer os.Remove(part)
			if err := qemuImgProgress(ctx, qemuImgFor(engine.Path), []string{"convert", "-p", "-c", "-f", "qcow2", "-O", "qcow2", l.dataDiskPath(vm, disk.ID), part}, func(done float64) {
				l.report(job, 0.8, fmt.Sprintf("Writing %s's %s (%.0f%%)", vm.Name, dataDiskSerial(disk.ID), done*100))
			}); err != nil {
				return err
			}
			data = append(data, part)
		}
		l.report(job, 0.8, "Packing "+filepath.Base(path))
		if err := writeExport(ctx, path, vm, flat, data, func(done float64) {
			l.report(job, 0.8+0.2*done, "")
		}); err != nil {
			os.Remove(path)
			return err
		}
		l.report(job, 1, "Exported to "+path)
		return nil
	})
	return job, path, err
}

func writeExport(ctx context.Context, path string, vm labVM, disk string, data []string, progress func(float64)) error {
	file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer file.Close()
	archive := zip.NewWriter(file)
	machine := portable(vm)
	machine.Standalone = true
	manifest, _ := json.MarshalIndent(labExport{Format: 1, Client: Version, ExportedAt: time.Now(), Machine: machine}, "", "  ")
	writer, err := archive.Create("machine.json")
	if err != nil {
		return err
	}
	if _, err := writer.Write(manifest); err != nil {
		return err
	}
	// The disk is already compressed: stored as it is.
	writer, err = archive.CreateHeader(&zip.FileHeader{Name: "disk.qcow2", Method: zip.Store, Modified: time.Now()})
	if err != nil {
		return err
	}
	in, err := os.Open(disk)
	if err != nil {
		return err
	}
	defer in.Close()
	info, _ := in.Stat()
	if err := copyWithProgress(ctx, writer, in, info.Size(), progress); err != nil {
		return err
	}
	// The data disks, as data-<n>.qcow2 in the order of machine.json.
	for index, file := range data {
		writer, err := archive.CreateHeader(&zip.FileHeader{Name: dataDiskFile(vm.DataDisks[index].ID), Method: zip.Store, Modified: time.Now()})
		if err != nil {
			return err
		}
		in, err := os.Open(file)
		if err != nil {
			return err
		}
		err = copyWithProgress(ctx, writer, in, 0, func(float64) {})
		in.Close()
		if err != nil {
			return err
		}
	}
	if err := archive.Close(); err != nil {
		return err
	}
	return file.Close()
}

func copyWithProgress(ctx context.Context, out io.Writer, in io.Reader, total int64, progress func(float64)) error {
	buffer := make([]byte, 4<<20)
	var done int64
	for {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		count, err := in.Read(buffer)
		if count > 0 {
			if _, werr := out.Write(buffer[:count]); werr != nil {
				return werr
			}
			done += int64(count)
			if total > 0 {
				progress(float64(done) / float64(total))
			}
		}
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

// ---- import ----

type labExportFile struct {
	Path    string    `json:"path"`
	Name    string    `json:"name"` // the machine's name in it
	SizeMB  int64     `json:"sizeMb"`
	ModTime time.Time `json:"modTime"`
}

// readExport opens an export and reads its settings.
func readExport(path string) (*zip.ReadCloser, labExport, *zip.File, error) {
	var manifest labExport
	archive, err := zip.OpenReader(path)
	if err != nil {
		return nil, manifest, nil, errors.New("that file is not a machine exported by the lab")
	}
	var disk *zip.File
	for _, file := range archive.File {
		switch file.Name {
		case "machine.json":
			in, err := file.Open()
			if err == nil {
				err = json.NewDecoder(io.LimitReader(in, 1<<20)).Decode(&manifest)
				in.Close()
			}
			if err != nil {
				archive.Close()
				return nil, manifest, nil, errors.New("the machine's settings in the file are damaged")
			}
		case "disk.qcow2":
			disk = file
		}
	}
	if manifest.Format != 1 || disk == nil {
		archive.Close()
		return nil, manifest, nil, errors.New("that file is not a machine exported by the lab")
	}
	return archive, manifest, disk, nil
}

// exportFiles are the lab's exports in Downloads and on the desktop.
func (l *Lab) exportFiles() []labExportFile {
	var out []labExportFile
	home, err := os.UserHomeDir()
	if err != nil {
		return out
	}
	for _, dir := range []string{filepath.Join(home, "Downloads"), filepath.Join(home, "Desktop")} {
		matches, _ := filepath.Glob(filepath.Join(dir, labExportPrefix+"*.zip"))
		for _, path := range matches {
			archive, manifest, _, err := readExport(path)
			if err != nil {
				continue
			}
			archive.Close()
			info, _ := os.Stat(path)
			out = append(out, labExportFile{Path: path, Name: manifest.Machine.Name, SizeMB: info.Size() >> 20, ModTime: info.ModTime()})
		}
	}
	sort.Slice(out, func(a, b int) bool { return out[a].ModTime.After(out[b].ModTime) })
	return out
}

// checkImportedDisk refuses a disk that would read another file of this
// computer: a backing file or an external data file.
func checkImportedDisk(ctx context.Context, qemuImg, path string) error {
	command := exec.CommandContext(ctx, qemuImg, "info", "--output=json", path)
	command.SysProcAttr = hiddenProcess()
	output, err := command.Output()
	if err != nil {
		return errors.New("that file is not a disk image, or its download did not finish")
	}
	var info struct {
		Format         string `json:"format"`
		BackingFile    string `json:"backing-filename"`
		FormatSpecific struct {
			Data struct {
				DataFile string `json:"data-file"`
			} `json:"data"`
		} `json:"format-specific"`
	}
	if err := json.Unmarshal(output, &info); err != nil || info.Format != "qcow2" {
		return errors.New("that file is not a disk image, or its download did not finish")
	}
	if info.BackingFile != "" || info.FormatSpecific.Data.DataFile != "" {
		return errors.New("the disk in the file refers to other files and is not accepted")
	}
	return nil
}

func (l *Lab) importMachine(request labImportRequest) (*labJob, labVM, error) {
	path := filepath.Clean(strings.Trim(strings.TrimSpace(request.Path), `"`))
	if !filepath.IsAbs(path) {
		return nil, labVM{}, errors.New("enter the full path of the file or its folder, like D:\\Downloads")
	}
	engine := l.refreshEngine(false)
	if !engine.Found {
		return nil, labVM{}, errors.New("install QEMU first")
	}
	if isForeignDisk(path) {
		return l.importDisk(request, path, engine)
	}
	archive, manifest, disk, err := readExport(path)
	if err != nil {
		return nil, labVM{}, err
	}
	archive.Close()
	vm := portable(manifest.Machine)
	if strings.TrimSpace(request.Name) != "" {
		vm.Name = strings.TrimSpace(request.Name)
	}
	if err := l.checkNewName(vm.Name); err != nil {
		return nil, labVM{}, err
	}
	if _, ok := labImageByID(vm.ImageID); !ok {
		return nil, labVM{}, errors.New("the machine's system is not one this lab supports")
	}
	if !labUserPattern.MatchString(vm.Username) || vm.Username == "root" || vm.CPUs < 1 || vm.MemoryMB < 512 || vm.DiskGB < 1 || vm.DiskGB > 2048 {
		return nil, labVM{}, errors.New("the machine's settings in the file are damaged")
	}
	if err := checkDataDisks(vm.DataDisks); err != nil {
		return nil, labVM{}, err
	}
	if !request.NewIdentity {
		request.AgentCommand = "" // the same host, moved: its Agent stays as it was
	}
	if !validAgentCommand(request.AgentCommand) {
		return nil, labVM{}, errors.New("the Agent install command is not the panel's own")
	}
	if need := int64(disk.UncompressedSize64>>20) + 1024; engine.DiskFree > 0 && engine.DiskFree < need {
		return nil, labVM{}, fmt.Errorf("the disk holding the lab has only %d MB free; free some space first", engine.DiskFree)
	}
	vm.CPUs = min(vm.CPUs, engine.CPUs)
	// Forwards whose ports another machine here uses are left out.
	used := map[int]bool{}
	for _, other := range l.machines() {
		for _, forward := range other.Forwards {
			used[forward.HostPort] = true
		}
	}
	var forwards []labForward
	for _, forward := range vm.Forwards {
		if !used[forward.HostPort] {
			forwards = append(forwards, forward)
		}
	}
	vm.Forwards = forwards
	vm.ID, vm.MAC, vm.CreatedAt, vm.Standalone = shortID(), newMAC(), time.Now(), true
	if vm.LabIP != "" {
		if vm.LabIP, err = l.nextLabIP(""); err != nil {
			return nil, labVM{}, err
		}
	}
	if request.NewIdentity {
		vm.Agent = false
	}
	job, err := l.startJob("import", vm.ID, "Importing "+vm.Name, func(ctx context.Context, job *labJob) error {
		if err := os.MkdirAll(l.vmDir(vm.ID), 0o700); err != nil {
			return err
		}
		target := filepath.Join(l.vmDir(vm.ID), "disk.qcow2")
		if err := extractDisk(ctx, path, target, func(done float64) {
			l.report(job, 0.02+0.48*done, fmt.Sprintf("Copying %s's disk (%.0f%%)", vm.Name, done*100))
		}); err != nil {
			os.RemoveAll(l.vmDir(vm.ID))
			return err
		}
		if err := checkImportedDisk(ctx, qemuImgFor(engine.Path), target); err != nil {
			os.RemoveAll(l.vmDir(vm.ID))
			return err
		}
		for _, disk := range vm.DataDisks {
			target := l.dataDiskPath(vm, disk.ID)
			if err := extractEntry(ctx, path, dataDiskFile(disk.ID), target, func(float64) {}); err != nil {
				os.RemoveAll(l.vmDir(vm.ID))
				return fmt.Errorf("could not copy %s: %w", dataDiskSerial(disk.ID), err)
			}
			if err := checkImportedDisk(ctx, qemuImgFor(engine.Path), target); err != nil {
				os.RemoveAll(l.vmDir(vm.ID))
				return err
			}
		}
		return l.firstStart(ctx, job, vm, request.NewIdentity, request.AgentCommand, request.Start)
	})
	return job, vm, err
}

// extractEntry copies one data disk out of an export.
func extractEntry(ctx context.Context, path, name, target string, progress func(float64)) error {
	archive, err := zip.OpenReader(path)
	if err != nil {
		return err
	}
	defer archive.Close()
	for _, file := range archive.File {
		if file.Name != name {
			continue
		}
		in, err := file.Open()
		if err != nil {
			return err
		}
		defer in.Close()
		out, err := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err != nil {
			return err
		}
		if err := copyWithProgress(ctx, out, in, int64(file.UncompressedSize64), progress); err != nil {
			out.Close()
			return err
		}
		return out.Close()
	}
	return errors.New("the file lacks " + name)
}

func extractDisk(ctx context.Context, path, target string, progress func(float64)) error {
	archive, _, disk, err := readExport(path)
	if err != nil {
		return err
	}
	defer archive.Close()
	in, err := disk.Open()
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	if err := copyWithProgress(ctx, out, in, int64(disk.UncompressedSize64), progress); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}
