//go:build windows

package main

import (
	"errors"
	"net/http"
	"strconv"
)

// serveMore answers the lab's routes for templates, the recycle bin, data
// disks, snapshot plans and notes, the start order and files. It says
// whether it answered.
func (l *Lab) serveMore(writer http.ResponseWriter, request *http.Request, parts []string, read func(any) error, answerJob func(*labJob, error)) bool {
	method := request.Method
	bad := func() { labError(writer, errors.New("the request is not valid JSON")) }
	is := func(want string, values ...string) bool {
		if method != want || len(parts) != len(values) {
			return false
		}
		for index, value := range values {
			if value != "*" && parts[index] != value {
				return false
			}
		}
		return true
	}
	switch {
	// ---- templates ----
	case is(http.MethodPost, "vms", "*", "template"):
		var body labTemplateRequest
		if err := read(&body); err != nil {
			bad()
			return true
		}
		answerJob(l.makeTemplate(parts[1], body))
	case is(http.MethodPost, "templates", "*"):
		var body labTemplateRequest
		if err := read(&body); err != nil {
			bad()
			return true
		}
		labDone(writer, l.updateTemplate(parts[1], body))
	case is(http.MethodDelete, "templates", "*"):
		labDone(writer, l.removeTemplate(parts[1]))

	// ---- idle power saving ----
	case is(http.MethodPost, "vms", "*", "idle"):
		var body struct {
			Minutes int    `json:"minutes"`
			Action  string `json:"action"`
		}
		if err := read(&body); err != nil {
			bad()
			return true
		}
		labDone(writer, l.setIdle(parts[1], body.Minutes, body.Action))

	// ---- recycle bin ----
	case is(http.MethodPost, "trash", "*", "restore"):
		name, err := l.restore(parts[1])
		if err != nil {
			labError(writer, err)
			return true
		}
		writeLabJSON(writer, http.StatusOK, map[string]any{"ok": true, "name": name, "id": parts[1]})
	case is(http.MethodDelete, "trash", "*"):
		labDone(writer, l.purge(parts[1]))
	case is(http.MethodDelete, "trash"):
		labDone(writer, l.emptyTrash())

	// ---- data disks ----
	case is(http.MethodPost, "vms", "*", "disks"):
		var body struct {
			SizeGB int `json:"sizeGb"`
		}
		if err := read(&body); err != nil {
			bad()
			return true
		}
		disk, err := l.addDataDisk(parts[1], body.SizeGB)
		if err != nil {
			labError(writer, err)
			return true
		}
		writeLabJSON(writer, http.StatusOK, map[string]any{"ok": true, "disk": disk})
	case is(http.MethodDelete, "vms", "*", "disks", "*"):
		n, _ := strconv.Atoi(parts[3])
		labDone(writer, l.removeDataDisk(parts[1], n))
	case is(http.MethodPost, "vms", "*", "disks", "*", "grow"):
		var body struct {
			SizeGB int `json:"sizeGb"`
		}
		if err := read(&body); err != nil {
			bad()
			return true
		}
		n, _ := strconv.Atoi(parts[3])
		labDone(writer, l.growDataDisk(parts[1], n, body.SizeGB))
	case is(http.MethodPost, "vms", "*", "disks", "*", "mount"):
		var body struct {
			Mount string `json:"mount"`
		}
		if err := read(&body); err != nil {
			bad()
			return true
		}
		n, _ := strconv.Atoi(parts[3])
		labDone(writer, l.mountDataDisk(parts[1], n, body.Mount))

	// ---- snapshots ----
	case is(http.MethodPost, "vms", "*", "snapshot-plan"):
		var body struct {
			Every string `json:"every"`
			Keep  int    `json:"keep"`
		}
		if err := read(&body); err != nil {
			bad()
			return true
		}
		labDone(writer, l.setSnapshotPlan(parts[1], body.Every, body.Keep))
	case is(http.MethodPost, "vms", "*", "snapshots", "*", "note"):
		var body struct {
			Note string `json:"note"`
		}
		if err := read(&body); err != nil {
			bad()
			return true
		}
		labDone(writer, l.setSnapshotNote(parts[1], parts[3], body.Note))

	// ---- start order ----
	case is(http.MethodPost, "autostart-order"):
		var body struct {
			IDs      []string `json:"ids"`
			DelaySec int      `json:"delaySec"`
		}
		if err := read(&body); err != nil {
			bad()
			return true
		}
		labDone(writer, l.setAutostartOrder(body.IDs, body.DelaySec))

	// ---- files ----
	case is(http.MethodGet, "vms", "*", "files"):
		dir, entries, err := l.listFiles(parts[1], request.URL.Query().Get("path"))
		if err != nil {
			labError(writer, err)
			return true
		}
		writeLabJSON(writer, http.StatusOK, map[string]any{"path": dir, "entries": entries})
	case is(http.MethodPost, "vms", "*", "files"):
		query := request.URL.Query()
		labDone(writer, l.uploadFile(request.Context(), parts[1], query.Get("dir"), query.Get("name"), request.Body))
	case is(http.MethodPost, "vms", "*", "files", "download"):
		var body struct {
			Path string `json:"path"`
		}
		if err := read(&body); err != nil {
			bad()
			return true
		}
		job, path, err := l.downloadFile(parts[1], body.Path)
		if err != nil {
			labError(writer, err)
			return true
		}
		writeLabJSON(writer, http.StatusAccepted, map[string]any{"job": job, "path": path})
	case is(http.MethodPost, "vms", "*", "files", "folder"):
		var body struct {
			Path string `json:"path"`
		}
		if err := read(&body); err != nil {
			bad()
			return true
		}
		labDone(writer, l.makeFolder(parts[1], body.Path))
	case is(http.MethodPost, "vms", "*", "files", "remove"):
		var body struct {
			Path string `json:"path"`
		}
		if err := read(&body); err != nil {
			bad()
			return true
		}
		labDone(writer, l.removeEntry(parts[1], body.Path))
	default:
		return false
	}
	return true
}
