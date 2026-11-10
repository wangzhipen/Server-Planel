//go:build windows

package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

// A deleted machine goes to the recycle bin (trash\<id>, its folder as it
// was) for a week, then is removed for good. Until then it can be put back
// as it was, or removed at once.

const labTrashKeep = 7 * 24 * time.Hour

type labTrashState struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Image     string    `json:"image"`
	Group     string    `json:"group,omitempty"`
	Note      string    `json:"note,omitempty"`
	SizeMB    int64     `json:"sizeMb"`
	DeletedAt time.Time `json:"deletedAt"`
	PurgeAt   time.Time `json:"purgeAt"`
}

func (l *Lab) trashDir() string           { return filepath.Join(l.storage(), "trash") }
func (l *Lab) trashPath(id string) string { return filepath.Join(l.trashDir(), id) }

func (l *Lab) trashedMachine(id string) (labVM, error) {
	var vm labVM
	if !labIDPattern.MatchString(id) {
		return vm, errors.New("not in the recycle bin")
	}
	data, err := os.ReadFile(filepath.Join(l.trashPath(id), "vm.json"))
	if err != nil {
		return vm, errors.New("not in the recycle bin")
	}
	if err := json.Unmarshal(data, &vm); err != nil || vm.ID != id {
		return vm, errors.New("the machine's settings are damaged")
	}
	return vm, nil
}

// trashed are the machines in the recycle bin, newest first.
func (l *Lab) trashed() []labVM {
	entries, _ := os.ReadDir(l.trashDir())
	var out []labVM
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		if vm, err := l.trashedMachine(entry.Name()); err == nil {
			out = append(out, vm)
		}
	}
	sort.Slice(out, func(a, b int) bool { return out[a].DeletedAt.After(out[b].DeletedAt) })
	return out
}

func (l *Lab) trashStates() []labTrashState {
	out := []labTrashState{}
	for _, vm := range l.trashed() {
		state := labTrashState{ID: vm.ID, Name: vm.Name, Group: vm.Group, Note: vm.Note, DeletedAt: vm.DeletedAt, PurgeAt: vm.DeletedAt.Add(labTrashKeep)}
		if image, ok := labImageByID(vm.ImageID); ok {
			state.Image = image.Name + " " + image.Version
		}
		state.SizeMB = treeSize(l.trashPath(vm.ID)) >> 20
		out = append(out, state)
	}
	return out
}

// toTrash moves a machine that is off into the recycle bin.
func (l *Lab) toTrash(vm labVM) error {
	vm.DeletedAt, vm.Want, vm.PID = time.Now(), "stopped", 0
	if err := l.saveMachine(vm); err != nil {
		return err
	}
	if err := os.MkdirAll(l.trashDir(), 0o700); err != nil {
		return err
	}
	_ = os.RemoveAll(l.trashPath(vm.ID)) // a leftover of the same machine
	// QEMU may hold the files a moment after it ended.
	var err error
	for attempt := 0; attempt < 10; attempt++ {
		if err = os.Rename(l.vmDir(vm.ID), l.trashPath(vm.ID)); err == nil {
			return nil
		}
		time.Sleep(500 * time.Millisecond)
	}
	return fmt.Errorf("could not move it to the recycle bin: %w", err)
}

// restore puts a machine from the recycle bin back, under its name or, when
// another machine took it, the name with a number. It says the name it got.
func (l *Lab) restore(id string) (string, error) {
	if l.isBusy(labStorageTarget) {
		return "", errors.New("the lab is moving to another folder; wait until it finishes")
	}
	vm, err := l.trashedMachine(id)
	if err != nil {
		return "", err
	}
	if _, err := os.Stat(l.vmDir(id)); err == nil {
		return "", errors.New("a machine with the same id is in the lab")
	}
	if vm.Template != "" {
		if _, err := l.template(vm.Template); err != nil {
			return "", errors.New("the template it was made from is gone")
		}
	}
	names := map[string]bool{}
	ports := map[int]bool{}
	addresses := map[string]bool{}
	for _, other := range l.machines() {
		names[other.Name] = true
		addresses[other.LabIP] = true
		for _, forward := range other.Forwards {
			ports[forward.HostPort] = true
		}
	}
	if names[vm.Name] {
		base := vm.Name
		if len(base) > 27 {
			base = base[:27]
		}
		for number := 2; names[vm.Name]; number++ {
			vm.Name = strings.TrimRight(base, "-") + "-" + strconv.Itoa(number)
		}
	}
	var forwards []labForward
	for _, forward := range vm.Forwards {
		if !ports[forward.HostPort] {
			forwards = append(forwards, forward)
		}
	}
	vm.Forwards = forwards
	newAddress := false
	if vm.LabIP != "" && addresses[vm.LabIP] {
		if vm.LabIP, err = l.nextLabIP(""); err != nil {
			return "", err
		}
		vm.LabNetPending, newAddress = true, true
	}
	vm.DeletedAt = time.Time{}
	data, _ := json.MarshalIndent(vm, "", "  ")
	if err := writeFileAtomic(filepath.Join(l.trashPath(id), "vm.json"), data); err != nil {
		return "", err
	}
	if err := os.Rename(l.trashPath(id), l.vmDir(id)); err != nil {
		return "", fmt.Errorf("could not put it back: %w", err)
	}
	if newAddress {
		_ = l.writeSeedFor(id)
	}
	l.remember(id, labHistory{Kind: "trash:restore"})
	return vm.Name, nil
}

// purge removes a machine from the recycle bin for good.
func (l *Lab) purge(id string) error {
	if _, err := l.trashedMachine(id); err != nil {
		return err
	}
	return os.RemoveAll(l.trashPath(id))
}

func (l *Lab) emptyTrash() error {
	var failed []string
	for _, vm := range l.trashed() {
		if err := os.RemoveAll(l.trashPath(vm.ID)); err != nil {
			failed = append(failed, vm.Name)
		}
	}
	if len(failed) > 0 {
		return fmt.Errorf("could not remove %s", strings.Join(failed, ", "))
	}
	return nil
}

// expireTrash removes what has been in the recycle bin for a week.
func (l *Lab) expireTrash(now time.Time) {
	for _, vm := range l.trashed() {
		if !vm.DeletedAt.IsZero() && now.Sub(vm.DeletedAt) > labTrashKeep {
			if err := os.RemoveAll(l.trashPath(vm.ID)); err != nil {
				logf("vmlab: emptying %s from the recycle bin: %v", vm.Name, err)
			} else {
				logf("vmlab: %s left the recycle bin after a week", vm.Name)
			}
		}
	}
}
