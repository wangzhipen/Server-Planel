//go:build windows

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// A template is a machine's system disk kept to make new machines from:
// software installed, settings made. Machines made from it read its disk and
// keep only their own changes, so each one takes seconds and little space.
//
// The template is sealed once, when it is made: a temporary copy starts
// without a network, forgets the panel Agent's enrollment, empties its
// machine-id and has cloud-init cleaned. Machines made from it then boot as
// new machines, with their network: cloud-init names them, sets up their
// user and key, makes new SSH host keys and runs their first-boot script;
// systemd gives them a machine-id of their own.
//
//	templates\<id>\template.json, disk.qcow2

type labTemplate struct {
	ID         string    `json:"id"`
	Name       string    `json:"name"`
	Note       string    `json:"note,omitempty"`
	ImageID    string    `json:"imageId"`
	Username   string    `json:"username"`
	CPUs       int       `json:"cpus"`
	MemoryMB   int       `json:"memoryMb"`
	DiskGB     int       `json:"diskGb"`
	Standalone bool      `json:"standalone,omitempty"`
	Source     string    `json:"source"` // the machine it was made from
	CreatedAt  time.Time `json:"createdAt"`
}

type labTemplateState struct {
	labTemplate
	Image  string   `json:"image"`
	SizeMB int64    `json:"sizeMb"`
	Users  []string `json:"users"` // machines (and those in the recycle bin) made from it
}

type labTemplateRequest struct {
	Name string `json:"name"`
	Note string `json:"note"`
}

// labTemplateSeal runs inside the temporary copy.
const labTemplateSeal = "sudo sh -c 'systemctl disable --now server-panel-agent-v8.service server-panel-software-broker.service server-panel-docker-broker.service >/dev/null 2>&1; " +
	"rm -rf /etc/server-panel-agent-v8 /etc/server-panel-agent; " +
	"rm -f /etc/netplan/60-server-panel-lab.yaml; nmcli connection delete server-panel-lab >/dev/null 2>&1; " +
	"rm -f " + labScriptDir + "/init.*; : > /var/log/server-panel-lab.log; rm -f " + labScriptLog + "; " +
	"cloud-init clean --logs >/dev/null 2>&1; " +
	"truncate -s 0 /etc/machine-id; if [ -d /var/lib/dbus ]; then ln -sf /etc/machine-id /var/lib/dbus/machine-id; fi; " +
	"sync; echo sealed'"

func (l *Lab) templatesDir() string          { return filepath.Join(l.storage(), "templates") }
func (l *Lab) templateDir(id string) string  { return filepath.Join(l.templatesDir(), id) }
func (l *Lab) templateDisk(id string) string { return filepath.Join(l.templateDir(id), "disk.qcow2") }

func (l *Lab) template(id string) (labTemplate, error) {
	var template labTemplate
	if !labIDPattern.MatchString(id) {
		return template, errors.New("unknown template")
	}
	data, err := os.ReadFile(filepath.Join(l.templateDir(id), "template.json"))
	if err != nil {
		return template, errors.New("unknown template")
	}
	if err := json.Unmarshal(data, &template); err != nil || template.ID != id {
		return template, errors.New("the template's settings are damaged")
	}
	if _, err := os.Stat(l.templateDisk(id)); err != nil {
		return template, errors.New("the template's disk is missing")
	}
	return template, nil
}

func (l *Lab) templates() []labTemplate {
	entries, _ := os.ReadDir(l.templatesDir())
	out := []labTemplate{}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		if template, err := l.template(entry.Name()); err == nil {
			out = append(out, template)
		}
	}
	sort.Slice(out, func(a, b int) bool { return out[a].CreatedAt.Before(out[b].CreatedAt) })
	return out
}

// templateUsers are the machines, in the lab and in its recycle bin, whose
// disks read the template.
func (l *Lab) templateUsers(id string) []string {
	var users []string
	for _, vm := range append(l.machines(), l.trashed()...) {
		if vm.Template == id {
			users = append(users, vm.Name)
		}
	}
	return users
}

func (l *Lab) templateStates() []labTemplateState {
	out := []labTemplateState{}
	for _, template := range l.templates() {
		state := labTemplateState{labTemplate: template, Users: l.templateUsers(template.ID)}
		if image, ok := labImageByID(template.ImageID); ok {
			state.Image = image.Name + " " + image.Version
		}
		if size, err := statFile(l.templateDir(template.ID), "disk.qcow2"); err == nil {
			state.SizeMB = size >> 20
		}
		if state.Users == nil {
			state.Users = []string{}
		}
		out = append(out, state)
	}
	return out
}

func checkTemplateText(name, note string) error {
	if name == "" || utf8.RuneCountInString(name) > 40 {
		return errors.New("name the template in 1 to 40 characters")
	}
	for _, r := range name {
		if unicode.IsControl(r) {
			return errors.New("the template's name is one line")
		}
	}
	if utf8.RuneCountInString(note) > 500 || strings.ContainsRune(note, 0) {
		return errors.New("a note is at most 500 characters")
	}
	return nil
}

// makeTemplate makes a template from a stopped machine; the machine itself
// is only read.
func (l *Lab) makeTemplate(sourceID string, request labTemplateRequest) (*labJob, error) {
	engine := l.refreshEngine(false)
	if !engine.Found {
		return nil, errors.New("install QEMU first")
	}
	request.Name, request.Note = strings.TrimSpace(request.Name), strings.TrimSpace(request.Note)
	if err := checkTemplateText(request.Name, request.Note); err != nil {
		return nil, err
	}
	for _, other := range l.templates() {
		if other.Name == request.Name {
			return nil, errors.New("a template with this name exists")
		}
	}
	// The job holds the machine (it cannot start) until the template is made.
	source, err := l.machine(sourceID)
	if err != nil {
		return nil, err
	}
	if l.running(source) {
		return nil, errors.New("shut the machine down first: its disk is copied while it is off, so the copy is consistent")
	}
	sourceDisk := filepath.Join(l.vmDir(source.ID), "disk.qcow2")
	base := ""
	if !source.Standalone {
		image, ok := labImageByID(source.ImageID)
		if !ok {
			return nil, errors.New("unknown image")
		}
		base = l.imagePath(image)
	}
	if need := l.copyNeedsMB(sourceDisk); engine.DiskFree > 0 && engine.DiskFree < need {
		return nil, fmt.Errorf("the disk holding the lab has only %d MB free; free some space first", engine.DiskFree)
	}
	template := labTemplate{
		ID: shortID(), Name: request.Name, Note: request.Note, ImageID: source.ImageID, Username: source.Username,
		CPUs: source.CPUs, MemoryMB: source.MemoryMB, DiskGB: source.DiskGB, Standalone: source.Standalone,
		Source: source.Name, CreatedAt: time.Now(),
	}
	// The temporary copy: started without a network, never shown.
	temp := portable(source)
	temp.ID, temp.Name, temp.MAC, temp.CreatedAt = shortID(), "template-"+template.ID[:6], newMAC(), time.Now()
	temp.Forwards, temp.Agent, temp.Isolated, temp.Building = nil, false, true, true
	temp.LabIP, temp.DataDisks, temp.Group, temp.Note, temp.Autostart = "", nil, "", "", false
	job, err := l.startJob("template", source.ID, "Making the template "+template.Name, func(ctx context.Context, job *labJob) error {
		discard := func(err error) error {
			if current, e := l.machine(temp.ID); e == nil {
				_ = l.kill(current)
			}
			time.Sleep(time.Second)
			os.RemoveAll(l.vmDir(temp.ID))
			os.RemoveAll(l.templateDir(template.ID))
			return err
		}
		if err := os.MkdirAll(l.vmDir(temp.ID), 0o700); err != nil {
			return err
		}
		args := []string{"convert", "-p", "-f", "qcow2", "-O", "qcow2"}
		if base != "" {
			args = append(args, "-B", base, "-F", "qcow2")
		}
		args = append(args, sourceDisk, filepath.Join(l.vmDir(temp.ID), "disk.qcow2"))
		err := qemuImgProgress(ctx, qemuImgFor(engine.Path), args, func(done float64) {
			l.report(job, 0.02+0.85*done, fmt.Sprintf("Copying %s's disk (%.0f%%)", source.Name, done*100))
		})
		if err != nil {
			return discard(err)
		}
		if err := l.saveMachine(temp); err != nil {
			return discard(err)
		}
		if err := l.writeSeed(temp, ""); err != nil {
			return discard(err)
		}
		l.report(job, 0.9, "Starting the copy without a network to seal it")
		if err := l.boot(temp.ID); err != nil {
			return discard(err)
		}
		if err := l.waitReady(ctx, job, temp.ID, false); err != nil {
			return discard(err)
		}
		current, err := l.machine(temp.ID)
		if err != nil {
			return discard(err)
		}
		l.report(job, 0.98, "Sealing the template")
		output, err := l.runSSH(ctx, current, labTemplateSeal, 3*time.Minute)
		if err != nil || !strings.Contains(output, "sealed") {
			return discard(fmt.Errorf("could not seal the template: %s", clip(output, 300)))
		}
		if askShutdown(current) == nil {
			for wait := 0; wait < 120 && l.running(current); wait++ {
				time.Sleep(500 * time.Millisecond)
			}
		}
		_ = l.kill(current)
		time.Sleep(500 * time.Millisecond)
		l.report(job, 0.99, "Keeping the template")
		if err := os.MkdirAll(l.templateDir(template.ID), 0o700); err != nil {
			return discard(err)
		}
		if err := os.Rename(filepath.Join(l.vmDir(temp.ID), "disk.qcow2"), l.templateDisk(template.ID)); err != nil {
			return discard(err)
		}
		data, _ := json.MarshalIndent(template, "", "  ")
		if err := writeFileAtomic(filepath.Join(l.templateDir(template.ID), "template.json"), data); err != nil {
			return discard(err)
		}
		os.RemoveAll(l.vmDir(temp.ID))
		l.remember(source.ID, labHistory{Kind: "template", Detail: template.Name})
		l.report(job, 1, "Template "+template.Name+" is ready")
		return nil
	})
	return job, err
}

func (l *Lab) updateTemplate(id string, request labTemplateRequest) error {
	template, err := l.template(id)
	if err != nil {
		return err
	}
	request.Name, request.Note = strings.TrimSpace(request.Name), strings.TrimSpace(request.Note)
	if err := checkTemplateText(request.Name, request.Note); err != nil {
		return err
	}
	for _, other := range l.templates() {
		if other.ID != id && other.Name == request.Name {
			return errors.New("a template with this name exists")
		}
	}
	template.Name, template.Note = request.Name, request.Note
	data, _ := json.MarshalIndent(template, "", "  ")
	return writeFileAtomic(filepath.Join(l.templateDir(id), "template.json"), data)
}

// removeTemplate deletes a template no machine reads.
func (l *Lab) removeTemplate(id string) error {
	if _, err := l.template(id); err != nil {
		return err
	}
	if users := l.templateUsers(id); len(users) > 0 {
		return fmt.Errorf("machines made from it read its disk: %s; delete them (and empty them from the recycle bin) first", strings.Join(users, ", "))
	}
	return os.RemoveAll(l.templateDir(id))
}

// cleanBuilds removes temporary template copies a client that ended left
// behind; it runs when the watchdog starts, before any job.
func (l *Lab) cleanBuilds() {
	for _, vm := range l.machines() {
		if vm.Building {
			if l.running(vm) {
				_ = l.kill(vm)
				time.Sleep(time.Second)
			}
			if err := os.RemoveAll(l.vmDir(vm.ID)); err == nil {
				logf("vmlab: removed the unfinished template copy %s", vm.ID)
			}
		}
	}
}
