package main

import (
	"archive/tar"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Disks made by other software that a machine can be built from.
var labForeignDisk = map[string]bool{".vmdk": true, ".vhd": true, ".vhdx": true, ".vdi": true, ".qcow2": true, ".img": true, ".raw": true, ".ova": true}

// Formats qemu-img reports for those disks.
var labForeignFormat = map[string]bool{"vmdk": true, "vpc": true, "vhdx": true, "vdi": true, "qcow2": true, "raw": true}

func isForeignDisk(path string) bool {
	return labForeignDisk[strings.ToLower(filepath.Ext(path))]
}

type labDiskInfo struct {
	Format      string `json:"format"`
	VirtualSize int64  `json:"virtual-size"`
	Backing     string `json:"backing-filename"`
	Specific    struct {
		Data struct {
			DataFile string `json:"data-file"`
			Extents  []struct {
				Filename string `json:"filename"`
			} `json:"extents"`
		} `json:"data"`
	} `json:"format-specific"`
}

// probeForeignDisk says what the disk is, and refuses one that reads other
// files: a backing file, an external data file or a vmdk split into extents.
func probeForeignDisk(ctx context.Context, qemuImg, path string) (labDiskInfo, error) {
	var info labDiskInfo
	command := exec.CommandContext(ctx, qemuImg, "info", "--output=json", path)
	command.SysProcAttr = hiddenProcess()
	output, err := command.Output()
	if err != nil || json.Unmarshal(output, &info) != nil {
		return info, errors.New("qemu-img cannot read that file as a disk")
	}
	switch {
	case !labForeignFormat[info.Format]:
		return info, fmt.Errorf("disks in %s format are not supported; use vmdk, vhd, vhdx, vdi, qcow2 or raw", info.Format)
	case info.Backing != "" || info.Specific.Data.DataFile != "":
		return info, errors.New("the disk refers to other files (a snapshot chain); consolidate it into one disk first")
	case info.Format == "vmdk" && len(info.Specific.Data.Extents) > 1:
		return info, errors.New("the vmdk is split into several files; consolidate it into one file in VMware first")
	case info.VirtualSize <= 0:
		return info, errors.New("the disk is empty")
	}
	return info, nil
}

// extractOVA copies the first disk out of an OVA (a tar of an OVF and its disks).
func extractOVA(ctx context.Context, path, target string, progress func(float64)) error {
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()
	reader := tar.NewReader(file)
	for {
		header, err := reader.Next()
		if err == io.EOF {
			return errors.New("the OVA holds no vmdk disk")
		}
		if err != nil {
			return errors.New("the file is not a valid OVA")
		}
		if header.Typeflag != tar.TypeReg || !strings.EqualFold(filepath.Ext(header.Name), ".vmdk") {
			continue
		}
		out, err := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err != nil {
			return err
		}
		if err := copyWithProgress(ctx, out, reader, header.Size, progress); err != nil {
			out.Close()
			return err
		}
		return out.Close()
	}
}

// importDisk builds a machine around a disk made by other software. The lab's
// first-boot settings (name, user, login key, Agent) reach the system inside
// only when it runs cloud-init, as cloud images do; otherwise the serial
// console and the system's own accounts still work.
func (l *Lab) importDisk(request labImportRequest, path string, engine labEngine) (*labJob, labVM, error) {
	name := strings.TrimSpace(request.Name)
	if name == "" {
		name = strings.ToLower(strings.TrimSuffix(filepath.Base(path), filepath.Ext(path)))
	}
	if err := l.checkNewName(name); err != nil {
		return nil, labVM{}, err
	}
	if request.ImageID == "" {
		request.ImageID = labCatalog()[0].ID
	}
	if _, ok := labImageByID(request.ImageID); !ok {
		return nil, labVM{}, errors.New("choose which kind of system is on the disk")
	}
	username := strings.TrimSpace(request.Username)
	if username == "" {
		username = "lab"
	}
	cpus, memory := request.CPUs, request.MemoryMB
	if cpus == 0 {
		cpus = min(2, engine.CPUs)
	}
	if memory == 0 {
		memory = 2048
	}
	switch {
	case !labUserPattern.MatchString(username) || username == "root":
		return nil, labVM{}, errors.New("the user name must be lowercase letters, digits, - or _, and not root")
	case cpus < 1 || cpus > engine.CPUs:
		return nil, labVM{}, fmt.Errorf("CPUs must be between 1 and %d", engine.CPUs)
	case memory < 512 || (engine.MemoryMB > 0 && int64(memory) > engine.MemoryMB-1024):
		return nil, labVM{}, errors.New("memory must be at least 512 MB and leave 1 GB to Windows")
	case !validAgentCommand(request.AgentCommand):
		return nil, labVM{}, errors.New("the Agent install command is not the panel's own")
	}
	info, err := os.Stat(path)
	if err != nil || info.IsDir() {
		return nil, labVM{}, errors.New("that file does not exist")
	}
	ova := strings.EqualFold(filepath.Ext(path), ".ova")
	var disk labDiskInfo
	if !ova {
		if disk, err = probeForeignDisk(context.Background(), qemuImgFor(engine.Path), path); err != nil {
			return nil, labVM{}, err
		}
	}
	if need := info.Size()>>20*2 + 1024; engine.DiskFree > 0 && engine.DiskFree < need {
		return nil, labVM{}, fmt.Errorf("the disk holding the lab has only %d MB free; the import needs about %d MB", engine.DiskFree, need)
	}
	vm := labVM{
		ID: shortID(), Name: name, ImageID: request.ImageID, CPUs: cpus, MemoryMB: memory,
		Username: username, MAC: newMAC(), Autostart: request.Autostart, CreatedAt: time.Now(), Standalone: true,
	}
	if request.LabNetwork {
		if vm.LabIP, err = l.nextLabIP(""); err != nil {
			return nil, labVM{}, err
		}
	}
	job, err := l.startJob("import", vm.ID, "Importing "+vm.Name, func(ctx context.Context, job *labJob) error {
		dir := l.vmDir(vm.ID)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return err
		}
		fail := func(err error) error {
			os.RemoveAll(dir)
			return err
		}
		source := path
		if ova {
			source = filepath.Join(dir, "source.vmdk")
			if err := extractOVA(ctx, path, source, func(done float64) {
				l.report(job, 0.02+0.2*done, fmt.Sprintf("Unpacking the OVA (%.0f%%)", done*100))
			}); err != nil {
				return fail(err)
			}
			probed, err := probeForeignDisk(ctx, qemuImgFor(engine.Path), source)
			if err != nil {
				return fail(err)
			}
			disk = probed
		}
		target := filepath.Join(dir, "disk.qcow2")
		if err := qemuImgProgress(ctx, qemuImgFor(engine.Path), []string{"convert", "-p", "-f", disk.Format, "-O", "qcow2", source, target}, func(done float64) {
			l.report(job, 0.22+0.5*done, fmt.Sprintf("Converting the disk (%.0f%%)", done*100))
		}); err != nil {
			return fail(err)
		}
		if ova {
			os.Remove(source)
		}
		vm.DiskGB = int((disk.VirtualSize + 1<<30 - 1) >> 30)
		if request.DiskGB > vm.DiskGB && request.DiskGB <= 2048 {
			command := exec.CommandContext(ctx, qemuImgFor(engine.Path), "resize", target, strconv.Itoa(request.DiskGB)+"G")
			command.SysProcAttr = hiddenProcess()
			if output, err := command.CombinedOutput(); err != nil {
				return fail(fmt.Errorf("qemu-img: %s", strings.TrimSpace(string(output))))
			}
			vm.DiskGB = request.DiskGB
		}
		if err := l.firstStart(ctx, job, vm, false, request.AgentCommand, request.Start); err != nil {
			if strings.Contains(err.Error(), "not ready") {
				return fmt.Errorf("%w. A system without cloud-init does not take the lab's login key: sign in on the serial console with the disk's own account", err)
			}
			return err
		}
		return nil
	})
	return job, vm, err
}
