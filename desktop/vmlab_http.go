//go:build windows

package main

import (
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/gorilla/websocket"
)

// The lab's page talks to it through its gateway, under /__local/vmlab/. The
// gateway has already checked the client's cookie and the page's origin.

const labPrefix = "/__local/vmlab/"

type labMachineState struct {
	labVM
	Status string `json:"status"`
	Busy   bool   `json:"busy"`
	Image  string `json:"image"`
	DiskMB int64  `json:"diskMb"` // what the disk file takes now
	// Stats is the latest measurement while it runs.
	Stats *labSample `json:"stats,omitempty"`
	// Disks are its data disks with what they take now.
	Disks []labDataDiskState `json:"disks"`
	// Hides labVM's hash from the page (the outer field wins and is empty).
	PasswordHash string `json:"passwordHash,omitempty"`
}

func writeLabJSON(writer http.ResponseWriter, status int, value any) {
	writer.Header().Set("Content-Type", "application/json")
	writer.Header().Set("Cache-Control", "no-store")
	writer.WriteHeader(status)
	_ = json.NewEncoder(writer).Encode(value)
}

func labError(writer http.ResponseWriter, err error) {
	writeLabJSON(writer, http.StatusBadRequest, map[string]any{"error": err.Error()})
}

// labDone answers an action that returns nothing but whether it worked.
func labDone(writer http.ResponseWriter, err error) {
	if err != nil {
		labError(writer, err)
		return
	}
	writeLabJSON(writer, http.StatusOK, map[string]any{"ok": true})
}

func (l *Lab) state() map[string]any {
	engine := l.refreshEngine(false)
	machines := []labMachineState{}
	for _, vm := range l.machines() {
		if vm.Building {
			continue
		}
		state := labMachineState{labVM: vm, Status: l.status(vm), Busy: l.isBusy(vm.ID), Disks: l.dataDiskStates(vm)}
		if image, ok := labImageByID(vm.ImageID); ok {
			state.Image = image.Name + " " + image.Version
		}
		if info, err := statFile(l.vmDir(vm.ID), "disk.qcow2"); err == nil {
			state.DiskMB = info >> 20
		}
		state.Stats = labStats.latest(vm.ID)
		machines = append(machines, state)
	}
	return map[string]any{
		"engine":       engine,
		"images":       l.images(),
		"machines":     machines,
		"jobs":         l.jobList(),
		"root":         l.storage(),
		"lanAddresses": lanAddresses(),
		"dataRoot":     l.root,
		"keyPath":      l.keyPath(),
		// Machines come back after Windows restarts only if the client starts with it.
		"clientAutostart": autostartEnabled(),
		"drives":          fixedDrives(),
		"warnings":        l.warnings(engine.DiskFree, engine.FreeMB),
		"templates":       l.templateStates(),
		"trash":           l.trashStates(),
		"autostartDelay":  l.autostartDelaySec(),
		"scenarios":       labScenarios,
		"scenarioRuns":    l.scenarioRuns(),
		"readiness":       l.readiness(),
		"qemu":            map[string]any{"version": qemuPackVersion, "sizeMb": qemuPackSizeMB, "local": localQEMUPackPresent(), "installerVersion": qemuInstallerVersion, "installerUrl": qemuInstallerURL, "installerMb": qemuInstallerSizeMB},
	}
}

func (g *Gateway) serveLab(writer http.ResponseWriter, request *http.Request) {
	lab := theLab()
	rest := strings.Trim(strings.TrimPrefix(request.URL.Path, labPrefix), "/")
	parts := strings.Split(rest, "/")
	method := request.Method
	read := func(target any) error {
		return json.NewDecoder(io.LimitReader(request.Body, 64<<10)).Decode(target)
	}
	answerJob := func(job *labJob, err error) {
		if err != nil {
			labError(writer, err)
			return
		}
		writeLabJSON(writer, http.StatusAccepted, map[string]any{"job": job})
	}
	switch {
	case rest == "scenarios" && method == http.MethodPost:
		var body labScenarioRequest
		if err := read(&body); err != nil {
			labError(writer, errors.New("the request is not valid JSON"))
			return
		}
		answerJob(lab.startScenario(body, g))
		return
	case len(parts) == 3 && parts[0] == "scenarios" && parts[2] == "retry" && method == http.MethodPost:
		answerJob(lab.retryScenario(parts[1], g))
		return
	case len(parts) == 2 && parts[0] == "scenarios" && method == http.MethodDelete:
		labDone(writer, lab.removeScenario(parts[1], request.URL.Query().Get("machines") == "1"))
		return
	}
	if lab.serveMore(writer, request, parts, read, answerJob) {
		return
	}
	switch {
	case rest == "state" && method == http.MethodGet:
		writeLabJSON(writer, http.StatusOK, lab.state())
	case rest == "engine/install" && method == http.MethodPost:
		answerJob(lab.installEngine(g))
	case rest == "storage" && method == http.MethodPost:
		var body struct {
			Path string `json:"path"`
		}
		if err := read(&body); err != nil {
			labError(writer, errors.New("the request is not valid JSON"))
			return
		}
		answerJob(lab.moveStorage(body.Path))
	case rest == "setup/platform" && method == http.MethodPost:
		answerJob(lab.enablePlatform())
	case rest == "setup/defender" && method == http.MethodPost:
		answerJob(lab.excludeFromDefender())
	case rest == "diagnostics" && method == http.MethodPost:
		path, err := lab.exportDiagnostics()
		if err != nil {
			labError(writer, err)
			return
		}
		revealFile(path)
		writeLabJSON(writer, http.StatusOK, map[string]any{"path": path})
	case rest == "imports" && method == http.MethodGet:
		writeLabJSON(writer, http.StatusOK, map[string]any{"files": lab.exportFiles()})
	case rest == "imports" && method == http.MethodPost:
		var body labImportRequest
		if err := read(&body); err != nil {
			labError(writer, errors.New("the request is not valid JSON"))
			return
		}
		job, vm, err := lab.importMachine(body)
		if err != nil {
			labError(writer, err)
			return
		}
		writeLabJSON(writer, http.StatusAccepted, map[string]any{"job": job, "machine": vm})
	case rest == "setup/lid" && method == http.MethodPost:
		labDone(writer, keepAwakeWithLidClosed())
	case rest == "setup/autostart" && method == http.MethodPost:
		var body struct {
			On bool `json:"on"`
		}
		if err := read(&body); err != nil {
			labError(writer, errors.New("the request is not valid JSON"))
			return
		}
		labDone(writer, lab.setClientAutostart(body.On))
	case rest == "engine/refresh" && method == http.MethodPost:
		writeLabJSON(writer, http.StatusOK, map[string]any{"engine": lab.refreshEngine(true)})
	case len(parts) == 3 && parts[0] == "jobs" && parts[2] == "cancel" && method == http.MethodPost:
		labDone(writer, lab.cancelJob(parts[1]))
	case len(parts) == 3 && parts[0] == "images" && parts[2] == "download" && method == http.MethodPost:
		answerJob(lab.downloadImage(parts[1]))
	case len(parts) == 3 && parts[0] == "images" && parts[2] == "import" && method == http.MethodPost:
		var body struct {
			Path string `json:"path"`
		}
		if err := read(&body); err != nil {
			labError(writer, errors.New("the request is not valid JSON"))
			return
		}
		answerJob(lab.importImage(parts[1], body.Path))
	case len(parts) == 2 && parts[0] == "images" && method == http.MethodDelete:
		if err := lab.removeImage(parts[1]); err != nil {
			labError(writer, err)
			return
		}
		writeLabJSON(writer, http.StatusOK, map[string]any{"ok": true})
	case rest == "vms" && method == http.MethodPost:
		var body labCreateRequest
		if err := read(&body); err != nil {
			labError(writer, errors.New("the request is not valid JSON"))
			return
		}
		job, vm, err := lab.create(body, g.panel)
		if err != nil {
			labError(writer, err)
			return
		}
		writeLabJSON(writer, http.StatusAccepted, map[string]any{"job": job, "machine": vm})
	case len(parts) == 2 && parts[0] == "vms" && method == http.MethodDelete:
		if err := lab.remove(parts[1]); err != nil {
			labError(writer, err)
			return
		}
		writeLabJSON(writer, http.StatusOK, map[string]any{"ok": true})
	case len(parts) == 3 && parts[0] == "vms" && parts[2] == "enroll" && method == http.MethodPost:
		var body struct {
			AgentCommand string `json:"agentCommand"`
		}
		if err := read(&body); err != nil {
			labError(writer, errors.New("the request is not valid JSON"))
			return
		}
		answerJob(lab.enroll(parts[1], body.AgentCommand))
	case len(parts) == 3 && parts[0] == "vms" && parts[2] == "forwards" && method == http.MethodPost:
		var body labForward
		if err := read(&body); err != nil {
			labError(writer, errors.New("the request is not valid JSON"))
			return
		}
		if err := lab.addForward(parts[1], body); err != nil {
			labError(writer, err)
			return
		}
		writeLabJSON(writer, http.StatusOK, map[string]any{"ok": true})
	case len(parts) == 5 && parts[0] == "vms" && parts[2] == "forwards" && method == http.MethodDelete:
		port, _ := strconv.Atoi(parts[4])
		if err := lab.removeForward(parts[1], parts[3], port); err != nil {
			labError(writer, err)
			return
		}
		writeLabJSON(writer, http.StatusOK, map[string]any{"ok": true})
	case len(parts) == 3 && parts[0] == "vms" && parts[2] == "log" && method == http.MethodGet:
		text, err := lab.machineLog(parts[1], request.URL.Query().Get("kind"))
		if err != nil {
			labError(writer, err)
			return
		}
		writeLabJSON(writer, http.StatusOK, map[string]any{"text": text})
	case len(parts) == 3 && parts[0] == "vms" && parts[2] == "snapshots" && method == http.MethodGet:
		snapshots, err := lab.snapshots(parts[1])
		if err != nil {
			labError(writer, err)
			return
		}
		writeLabJSON(writer, http.StatusOK, map[string]any{"snapshots": snapshots})
	case len(parts) == 3 && parts[0] == "vms" && parts[2] == "snapshots" && method == http.MethodPost:
		var body struct {
			Name string `json:"name"`
			Note string `json:"note"`
		}
		if err := read(&body); err != nil {
			labError(writer, errors.New("the request is not valid JSON"))
			return
		}
		err := lab.takeSnapshotNote(parts[1], body.Name, body.Note)
		lab.rememberAction(parts[1], "snapshot", err)
		labDone(writer, err)
	case len(parts) == 3 && parts[0] == "vms" && parts[2] == "autosnapshots" && method == http.MethodPost:
		var body struct {
			On bool `json:"on"`
		}
		if err := read(&body); err != nil {
			labError(writer, errors.New("the request is not valid JSON"))
			return
		}
		labDone(writer, lab.setAutoSnapshots(parts[1], body.On))
	case len(parts) == 5 && parts[0] == "vms" && parts[2] == "snapshots" && parts[4] == "revert" && method == http.MethodPost:
		err := lab.revertSnapshot(parts[1], parts[3])
		lab.rememberAction(parts[1], "revert", err)
		labDone(writer, err)
	case len(parts) == 4 && parts[0] == "vms" && parts[2] == "snapshots" && method == http.MethodDelete:
		labDone(writer, lab.deleteSnapshot(parts[1], parts[3]))
	case len(parts) == 3 && parts[0] == "vms" && parts[2] == "labnet" && method == http.MethodPost:
		var body struct {
			On bool `json:"on"`
		}
		if err := read(&body); err != nil {
			labError(writer, errors.New("the request is not valid JSON"))
			return
		}
		job, err := lab.setLabNetwork(parts[1], body.On)
		if err != nil {
			labError(writer, err)
			return
		}
		writeLabJSON(writer, http.StatusOK, map[string]any{"job": job})
	case len(parts) == 3 && parts[0] == "vms" && parts[2] == "stats" && method == http.MethodGet:
		writeLabJSON(writer, http.StatusOK, map[string]any{"samples": labStats.history(parts[1])})
	case len(parts) == 3 && parts[0] == "vms" && parts[2] == "clone" && method == http.MethodPost:
		var body labCloneRequest
		if err := read(&body); err != nil {
			labError(writer, errors.New("the request is not valid JSON"))
			return
		}
		job, vm, err := lab.clone(parts[1], body)
		if err != nil {
			labError(writer, err)
			return
		}
		writeLabJSON(writer, http.StatusAccepted, map[string]any{"job": job, "machine": vm})
	case len(parts) == 3 && parts[0] == "vms" && parts[2] == "export" && method == http.MethodPost:
		var body struct {
			Format string `json:"format"`
		}
		_ = read(&body) // no body: the lab package
		job, path, err := lab.exportMachine(parts[1], body.Format)
		if err != nil {
			labError(writer, err)
			return
		}
		writeLabJSON(writer, http.StatusAccepted, map[string]any{"job": job, "path": path})
	case len(parts) == 3 && parts[0] == "vms" && parts[2] == "config" && method == http.MethodPost:
		var body labConfigRequest
		if err := read(&body); err != nil {
			labError(writer, errors.New("the request is not valid JSON"))
			return
		}
		notes, err := lab.reconfigure(parts[1], body)
		if err != nil {
			labError(writer, err)
			return
		}
		lab.rememberAction(parts[1], "settings", nil)
		writeLabJSON(writer, http.StatusOK, map[string]any{"ok": true, "notes": notes})
	case len(parts) == 3 && parts[0] == "vms" && parts[2] == "password" && method == http.MethodPost:
		var body struct {
			Password string `json:"password"`
		}
		if err := read(&body); err != nil {
			labError(writer, errors.New("the request is not valid JSON"))
			return
		}
		labDone(writer, lab.setPassword(parts[1], body.Password))
	// Last of the vms/{id}/… posts: anything else there is a power action.
	case len(parts) == 3 && parts[0] == "vms" && method == http.MethodPost:
		err := lab.power(parts[1], parts[2])
		lab.rememberAction(parts[1], parts[2], err)
		labDone(writer, err)
	case rest == "console" && method == http.MethodGet:
		lab.serveConsole(writer, request)
	default:
		writeLabJSON(writer, http.StatusNotFound, map[string]any{"error": "not found"})
	}
}

// serveConsole joins the page to a machine: kind "serial" is its serial
// console (boot messages, a login prompt even with no network), kind "ssh"
// logs in with the lab key.
func (l *Lab) serveConsole(writer http.ResponseWriter, request *http.Request) {
	query := request.URL.Query()
	vm, err := l.machine(query.Get("id"))
	page, upgradeErr := relayUpgrader.Upgrade(writer, request, nil)
	if upgradeErr != nil {
		return
	}
	defer page.Close()
	if err == nil {
		labConsoles.enter(vm.ID)
		defer labConsoles.leave(vm.ID)
	}
	if err == nil && !l.running(vm) {
		err = errors.New("the machine is not running")
	}
	if query.Get("kind") == "ssh" {
		program, programErr := sshProgram()
		if err == nil {
			err = programErr
		}
		relayConPTY(page, commandLine(program, l.sshArgs(vm, "")), err, "SSH")
		return
	}
	send := pageSender(page)
	if err != nil {
		_ = send(map[string]any{"type": "error", "error": err.Error()})
		return
	}
	serial, err := net.DialTimeout("tcp", "127.0.0.1:"+strconv.Itoa(vm.SerialPort), 3*time.Second)
	if err != nil {
		_ = send(map[string]any{"type": "error", "error": "the serial console is in use or not ready: " + err.Error()})
		return
	}
	defer serial.Close()
	_ = send(map[string]any{"type": "opened", "transport": "Serial"})
	go func() {
		buffer := make([]byte, 16*1024)
		var pending []byte
		for {
			count, err := serial.Read(buffer)
			if count > 0 {
				data, rest := utf8Split(append(pending, buffer[:count]...))
				pending = append([]byte(nil), rest...)
				if len(data) > 0 && send(map[string]any{"type": "output", "data": string(data)}) != nil {
					return
				}
			}
			if err != nil {
				_ = send(map[string]any{"type": "exit", "exitCode": 0})
				_ = page.Close()
				return
			}
		}
	}()
	for {
		kind, data, err := page.ReadMessage()
		if err != nil || kind != websocket.TextMessage {
			if err != nil {
				return
			}
			continue
		}
		var frame struct {
			Type string `json:"type"`
			Data string `json:"data"`
		}
		if json.Unmarshal(data, &frame) != nil {
			continue
		}
		switch frame.Type {
		case "input":
			if _, err := serial.Write([]byte(frame.Data)); err != nil {
				return
			}
		case "ping":
			_ = send(map[string]any{"type": "pong"})
		case "close", "relay-close":
			return
		}
	}
}

func statFile(dir, name string) (int64, error) {
	info, err := os.Stat(filepath.Join(dir, name))
	if err != nil {
		return 0, err
	}
	return info.Size(), nil
}
