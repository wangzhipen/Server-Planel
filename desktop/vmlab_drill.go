//go:build windows

package main

import (
	"context"
	"net/http"
	"regexp"
	"strconv"
	"time"
	"unsafe"
)

// Restore drills (the panel's design V): a panel may ask this computer's
// lab for a throwaway machine to restore a backup into and check, and to
// delete it afterwards. Both are sensitive (labActionTiers): the first use
// asks natively, once per panel ("drill" in capabilities), revocable under
// the panel's name, picture and addresses; drill.delete only removes
// machines a drill made. See docs/desktop-threat-model.md.

// labActionTiers classifies the actions a panel can send with a report
// answer, like bridgeTiers does for page messages.
var labActionTiers = map[string]string{
	"start": tierBounded, "shutdown": tierBounded, "reboot": tierBounded, "poweroff": tierBounded, "snapshot": tierBounded,
	"drill.create": tierSensitive, "drill.delete": tierSensitive,
}

// labConsent asks for a sensitive ability (set from main to the app's
// consentWait); labGranted says whether a panel already holds it.
var (
	labConsent = func(panelID, capability, detail string) bool { return false }
	labGranted = func(panelID, capability string) bool { return false }
)

var drillIDPattern = regexp.MustCompile(`^drill-[0-9a-z]{6,32}$`)

// drillImages are the images a drill machine is made from, by family.
var drillImages = map[string]string{"debian": "ubuntu-22.04", "rhel": "rocky-9"}

// onBattery says whether a laptop is running on its battery now.
func onBattery() bool {
	var status systemPowerStatus
	if ok, _, _ := procGetSystemPowerStatus.Call(uintptr(unsafe.Pointer(&status))); ok == 0 {
		return false
	}
	return hasBattery() && status.ACLineStatus == 0
}

func intParam(params map[string]string, name string, low, high, fallback int) int {
	value, err := strconv.Atoi(params[name])
	if err != nil || value < low || value > high {
		return fallback
	}
	return value
}

// drillCreate makes the drill's machine: the image of the asked family, the
// panel's Agent enrolled, no lab network (it reaches nothing of this lab).
func (l *Lab) drillCreate(gateway *Gateway, action labPanelAction) labActionResult {
	result := labActionResult{ID: action.ID}
	drillID := action.Params["drill"]
	if !drillIDPattern.MatchString(drillID) {
		result.Error = "invalid drill"
		return result
	}
	if onBattery() {
		result.Error = "battery"
		return result
	}
	if !labConsent(gateway.panel.ID, "drill", "") {
		result.Error = "denied"
		return result
	}
	imageID, ok := drillImages[action.Params["family"]]
	if !ok {
		result.Error = "no_template"
		return result
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	var enrollment struct {
		Command string `json:"linuxInstallCommand"`
	}
	if err := panelCall(ctx, gateway, http.MethodPost, "/api/v8/agent/enrollment-token", map[string]any{"ttlMinutes": 120}, &enrollment); err != nil || enrollment.Command == "" {
		result.Error = "the panel did not issue an Agent install command"
		return result
	}
	request := labCreateRequest{
		Name: drillID, ImageID: imageID, Username: "drill", AgentCommand: enrollment.Command, Start: true,
		CPUs: intParam(action.Params, "cpus", 1, 4, 2), MemoryMB: intParam(action.Params, "memoryMb", 1024, 8192, 2048),
		DiskGB: intParam(action.Params, "diskGb", 10, 200, 20), drill: drillID,
	}
	job, vm, err := l.create(request, gateway.panel)
	if err != nil {
		result.Error = err.Error()
		return result
	}
	l.mu.Lock()
	job.quiet = true
	l.mu.Unlock()
	result.OK, result.MachineID = true, vm.ID
	logf("vmlab: made drill machine %s for %s", vm.ID, gateway.panel.ID)
	return result
}

// drillDelete removes a drill's machine for good (not to the recycle bin).
// Machines a drill did not make are refused.
func (l *Lab) drillDelete(gateway *Gateway, action labPanelAction) labActionResult {
	result := labActionResult{ID: action.ID}
	vm, err := l.machine(action.MachineID)
	if err != nil {
		result.OK = true // already gone
		return result
	}
	if vm.Drill == "" || vm.Drill != action.Params["drill"] {
		result.Error = "not a drill machine"
		return result
	}
	if !labGranted(gateway.panel.ID, "drill") && !labConsent(gateway.panel.ID, "drill", "") {
		result.Error = "denied"
		return result
	}
	if err := l.removeDrill(vm.ID); err != nil {
		result.Error = err.Error()
		return result
	}
	result.OK = true
	return result
}

func (l *Lab) removeDrill(id string) error {
	// A machine still being made is busy; wait a little for it.
	var err error
	for attempt := 0; attempt < 30; attempt++ {
		if err = l.remove(id); err == nil || err.Error() != "the machine is busy" {
			break
		}
		time.Sleep(2 * time.Second)
	}
	if err != nil {
		return err
	}
	if _, inTrash := l.trashedMachine(id); inTrash == nil {
		return l.purge(id)
	}
	return nil
}
