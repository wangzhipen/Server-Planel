//go:build windows

package main

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"time"
)

// The client that looks after the lab reports its machines to every panel
// it is signed in to, every labReportEvery, so the panel's pages list them
// and can start, shut down or restart them; the actions asked for there
// come back with the answer to the next report, and their results go with
// the one after.

const labReportEvery = 10 * time.Second

type labReportMachine struct {
	ID         string  `json:"id"`
	Name       string  `json:"name"`
	Status     string  `json:"status"`
	Image      string  `json:"image"`
	CPUs       int     `json:"cpus"`
	MemoryMB   int     `json:"memoryMb"`
	DiskGB     int     `json:"diskGb"`
	LabIP      string  `json:"labIp"`
	Agent      bool    `json:"agent"`
	Busy       bool    `json:"busy"`
	CPU        float64 `json:"cpu"`
	MemUsedMB  int64   `json:"memUsedMb"`
	MemTotalMB int64   `json:"memTotalMb"`
	Group      string  `json:"group,omitempty"`
	Drill      string  `json:"drill,omitempty"`
}

type labPanelAction struct {
	ID        string            `json:"id"`
	MachineID string            `json:"machineId"`
	Action    string            `json:"action"`
	Params    map[string]string `json:"params,omitempty"`
}

type labActionResult struct {
	ID        string `json:"id"`
	OK        bool   `json:"ok"`
	Error     string `json:"error"`
	MachineID string `json:"machineId,omitempty"`
}

// computerID names this computer to the panels; made once and kept.
func (l *Lab) computerID() string {
	l.mu.Lock()
	id := l.settings.ComputerID
	l.mu.Unlock()
	if id != "" {
		return id
	}
	random := make([]byte, 16)
	_, _ = rand.Read(random)
	id = hex.EncodeToString(random)
	l.mu.Lock()
	l.settings.ComputerID = id
	l.mu.Unlock()
	_ = l.saveSettings()
	return id
}

func (l *Lab) reportMachines() []labReportMachine {
	out := []labReportMachine{}
	for _, vm := range l.machines() {
		if vm.Building {
			continue
		}
		machine := labReportMachine{ID: vm.ID, Name: vm.Name, Status: l.status(vm), CPUs: vm.CPUs, MemoryMB: vm.MemoryMB, DiskGB: vm.DiskGB, LabIP: vm.LabIP, Agent: vm.Agent, Busy: l.isBusy(vm.ID), Group: vm.Group, Drill: vm.Drill}
		if image, ok := labImageByID(vm.ImageID); ok {
			machine.Image = image.Name + " " + image.Version
		}
		if stats := labStats.latest(vm.ID); stats != nil {
			machine.CPU, machine.MemUsedMB, machine.MemTotalMB = stats.CPU, stats.MemUsedMB, stats.MemTotalMB
		}
		out = append(out, machine)
	}
	return out
}

// runPanelAction does what a panel asked: the four power actions, or a snapshot.
func (l *Lab) runPanelAction(gateway *Gateway, action labPanelAction) labActionResult {
	switch action.Action {
	case "drill.create":
		return l.drillCreate(gateway, action)
	case "drill.delete":
		return l.drillDelete(gateway, action)
	}
	result := labActionResult{ID: action.ID, OK: true}
	var err error
	switch action.Action {
	case "start", "shutdown", "reboot", "poweroff":
		err = l.power(action.MachineID, action.Action)
	case "snapshot":
		err = l.takeSnapshot(action.MachineID, "panel-"+time.Now().Format("20060102-150405"))
	default:
		result.OK, result.Error = false, "unknown action"
		return result
	}
	if err != nil {
		result.OK, result.Error = false, err.Error()
	}
	logf("vmlab: the panel asked %s for %s: %v", action.Action, action.MachineID, err)
	return result
}

// reportLoop runs for the life of the client; gateways lists the panels
// signed in to now (asked on the UI thread).
func (l *Lab) reportLoop(gateways func() []*Gateway) {
	defer func() {
		if failure := recover(); failure != nil {
			logf("vmlab: reporting to the panels stopped: %v", failure)
		}
	}()
	name, _ := os.Hostname()
	results := map[*Gateway][]labActionResult{}
	for {
		time.Sleep(labReportEvery)
		if !l.watching.Load() || l.ending.Load() {
			continue
		}
		// Nothing to report before the lab is used here.
		ready := l.refreshEngine(false).Found
		if len(l.machines()) == 0 && !ready {
			continue
		}
		battery := onBattery()
		machines := l.reportMachines()
		for _, gateway := range gateways() {
			if !gateway.hasSession() {
				continue
			}
			status := labStatus{Ready: ready, OnBattery: battery, Drill: labGranted(gateway.panel.ID, "drill")}
			actions, err := reportTo(gateway, l.computerID(), name, machines, results[gateway], status)
			if err != nil {
				continue
			}
			results[gateway] = nil
			for _, action := range actions {
				results[gateway] = append(results[gateway], l.runPanelAction(gateway, action))
			}
		}
	}
}

// labStatus tells the panel whether this lab can take a restore drill.
type labStatus struct {
	Ready     bool `json:"labReady"`
	OnBattery bool `json:"onBattery"`
	Drill     bool `json:"drillAllowed"`
}

func reportTo(gateway *Gateway, computerID, name string, machines []labReportMachine, results []labActionResult, status labStatus) ([]labPanelAction, error) {
	if results == nil {
		results = []labActionResult{}
	}
	body, _ := json.Marshal(map[string]any{"name": name, "client": Version, "machines": machines, "results": results, "labReady": status.Ready, "onBattery": status.OnBattery, "drillAllowed": status.Drill})
	request, err := http.NewRequest(http.MethodPost, gateway.origin+"/api/v8/vmlab/desktops/"+computerID+"/report", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	request.Header.Set("Content-Type", "application/json")
	request.AddCookie(&http.Cookie{Name: gateway.cookieName, Value: gateway.secret})
	client := http.Client{Timeout: 12 * time.Second}
	response, err := client.Do(request)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 1<<16))
		return nil, &labHTTPError{response.StatusCode}
	}
	var answer struct {
		Actions []labPanelAction `json:"actions"`
	}
	if err := json.NewDecoder(io.LimitReader(response.Body, 1<<20)).Decode(&answer); err != nil {
		return nil, err
	}
	return answer.Actions, nil
}

type labHTTPError struct{ code int }

func (e *labHTTPError) Error() string { return "HTTP " + http.StatusText(e.code) }
