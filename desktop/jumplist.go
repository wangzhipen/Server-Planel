//go:build windows

package main

import (
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// The taskbar's jump list: right-click the client's button and the pages opened
// lately are there, with a few things to do. Each entry starts the program with
// a serverpanel:// link, which a running client takes over from it.

const recentLimit = 8

var (
	clsidDestinationList  = windows.GUID{Data1: 0x77f10cf0, Data2: 0x3db5, Data3: 0x4966, Data4: [8]byte{0xb5, 0x20, 0xb7, 0xc5, 0x4f, 0xd3, 0x5e, 0xd6}}
	iidCustomDestination  = windows.GUID{Data1: 0x6332debf, Data2: 0x87b5, Data3: 0x4670, Data4: [8]byte{0x90, 0xc0, 0x5e, 0x57, 0xb4, 0x08, 0xa4, 0x9e}}
	clsidObjectCollection = windows.GUID{Data1: 0x2d3468c1, Data2: 0x36a7, Data3: 0x43b6, Data4: [8]byte{0xac, 0x24, 0xd3, 0xf0, 0x2f, 0xd9, 0x60, 0x7a}}
	iidObjectCollection   = windows.GUID{Data1: 0x5632b1a4, Data2: 0xe38a, Data3: 0x400a, Data4: [8]byte{0x92, 0x8a, 0xd4, 0xcd, 0x63, 0x23, 0x02, 0x95}}
	iidObjectArray        = windows.GUID{Data1: 0x92ca9dcd, Data2: 0x5622, Data3: 0x4bba, Data4: [8]byte{0xa8, 0x05, 0x5e, 0x9f, 0x54, 0x1b, 0xd8, 0xc9}}
	clsidShellLink        = windows.GUID{Data1: 0x00021401, Data4: [8]byte{0xc0, 0, 0, 0, 0, 0, 0, 0x46}}
	iidShellLinkW         = windows.GUID{Data1: 0x000214f9, Data4: [8]byte{0xc0, 0, 0, 0, 0, 0, 0, 0x46}}
	iidPropertyStore      = windows.GUID{Data1: 0x886d8eeb, Data2: 0x8cf2, Data3: 0x4446, Data4: [8]byte{0x8d, 0x02, 0xcd, 0xba, 0x1d, 0xbd, 0xcf, 0x99}}
	pkeyTitle             = propertyKey{fmtid: windows.GUID{Data1: 0xf29f85e0, Data2: 0x4ff9, Data3: 0x1068, Data4: [8]byte{0xab, 0x91, 0x08, 0x00, 0x2b, 0x27, 0xb3, 0xd9}}, pid: 2}
	jumpListRebuild       *time.Timer
	jumpListPending       bool
)

type propertyKey struct {
	fmtid windows.GUID
	pid   uint32
}

// propVariant holds one string, which is all a jump list entry's title needs.
type propVariant struct {
	vt       uint16
	reserved [3]uint16
	value    uintptr
	padding  uintptr
}

const (
	vtLPWStr           = 31
	clsctxInprocServer = 1
)

func coCreate(clsid, iid *windows.GUID) uintptr {
	var object uintptr
	hr, _, _ := procCoCreateInstance.Call(uintptr(unsafe.Pointer(clsid)), 0, clsctxInprocServer, uintptr(unsafe.Pointer(iid)), uintptr(unsafe.Pointer(&object)))
	if hr != 0 {
		return 0
	}
	return object
}

func comRelease(object uintptr) {
	if object != 0 {
		comCall(object, 2)
	}
}

// launchArgs are what the entry starts the program with: the link, and the
// data folder when this copy keeps its own.
func launchArgs(link string) string {
	args := []string{}
	if dataDirVal != "" {
		args = append(args, `"--data-dir=`+dataDirVal+`"`)
	}
	if debugPortVal > 0 {
		args = append(args, "--debug-port="+strconv.Itoa(debugPortVal))
	}
	args = append(args, "--portable", `"`+link+`"`)
	return strings.Join(args, " ")
}

// shellLink is one entry: a shortcut to the program with a link and a title.
func shellLink(exe, link, title string) uintptr {
	item := coCreate(&clsidShellLink, &iidShellLinkW)
	if item == 0 {
		return 0
	}
	comCall(item, 20, up(exe))              // SetPath
	comCall(item, 11, up(launchArgs(link))) // SetArguments
	comCall(item, 7, up(title))             // SetDescription, the tooltip
	comCall(item, 17, up(exe), 0)           // SetIconLocation
	var store uintptr
	if comCall(item, 0, uintptr(unsafe.Pointer(&iidPropertyStore)), uintptr(unsafe.Pointer(&store))) == 0 && store != 0 {
		value := propVariant{vt: vtLPWStr, value: up(title)}
		comCall(store, 6, uintptr(unsafe.Pointer(&pkeyTitle)), uintptr(unsafe.Pointer(&value))) // SetValue
		comCall(store, 7)                                                                       // Commit
		comRelease(store)
	}
	return item
}

func collectionOf(exe string, entries [][2]string) uintptr {
	collection := coCreate(&clsidObjectCollection, &iidObjectCollection)
	if collection == 0 {
		return 0
	}
	for _, entry := range entries {
		if item := shellLink(exe, entry[0], entry[1]); item != 0 {
			comCall(collection, 5, item) // AddObject
			comRelease(item)
		}
	}
	return collection
}

// rememberPage puts a page at the front of the recent list.
func (a *App) rememberPage(w *Window, path, title string) {
	if w.panel == nil || w.small() || !validPanelPath(path) || path == "/" || title == "" {
		return
	}
	entry := RecentPage{Panel: w.panel.ID, Path: path, Title: title}
	kept := []RecentPage{entry}
	for _, page := range a.config.Recent {
		if (page.Panel != entry.Panel || page.Path != entry.Path) && len(kept) < recentLimit {
			kept = append(kept, page)
		}
	}
	if len(a.config.Recent) > 0 && a.config.Recent[0] == entry {
		return
	}
	a.config.Recent = kept
	a.config.save()
	a.scheduleJumpList()
}

// scheduleJumpList rebuilds the list once things settle: pages change often.
func (a *App) scheduleJumpList() {
	if jumpListPending {
		return
	}
	jumpListPending = true
	jumpListRebuild = time.AfterFunc(3*time.Second, func() {
		ui(func() {
			jumpListPending = false
			a.buildJumpList()
		})
	})
}

func (a *App) buildJumpList() {
	exe, err := os.Executable()
	if err != nil {
		return
	}
	list := coCreate(&clsidDestinationList, &iidCustomDestination)
	if list == 0 {
		logf("jump list: unavailable")
		return
	}
	defer comRelease(list)
	var slots uint32
	var removed uintptr
	if comCall(list, 4, uintptr(unsafe.Pointer(&slots)), uintptr(unsafe.Pointer(&iidObjectArray)), uintptr(unsafe.Pointer(&removed))) != 0 { // BeginList
		return
	}
	comRelease(removed)
	recent := [][2]string{}
	several := len(a.config.Panels) > 1
	for _, page := range a.config.Recent {
		panel := a.config.panel(page.Panel)
		if panel == nil {
			continue
		}
		title := page.Title
		if several {
			title += " · " + panel.label()
		}
		link := "serverpanel://open?panel=" + url.QueryEscape(panel.URL) + "&path=" + url.QueryEscape(page.Path)
		recent = append(recent, [2]string{link, title})
	}
	if len(recent) > 0 {
		if collection := collectionOf(exe, recent); collection != 0 {
			// A refusal here means the person removed one of these; the rest of the list still stands.
			comCall(list, 5, up(a.t("最近打开", "Recent")), collection) // AppendCategory
			comRelease(collection)
		}
	}
	tasks := [][2]string{
		{"serverpanel://palette", a.t("快速搜索", "Quick search")},
		{"serverpanel://mini", a.t("迷你监控", "Mini monitor")},
		{"serverpanel://overview", a.t("所有面板", "All panels")},
		{"serverpanel://lock", a.t("锁定客户端", "Lock the client")},
	}
	if collection := collectionOf(exe, tasks); collection != 0 {
		comCall(list, 7, collection) // AddUserTasks
		comRelease(collection)
	}
	if hr := comCall(list, 8); hr != 0 { // CommitList
		logf("jump list: commit %x", hr)
	}
}

// handleAction runs a serverpanel://<action> link from the jump list.
func (a *App) handleAction(link string) bool {
	parsed, err := url.Parse(link)
	if err != nil || !strings.EqualFold(parsed.Scheme, "serverpanel") {
		return false
	}
	switch parsed.Host {
	case "palette":
		a.showMain()
		a.quickPalette()
	case "mini":
		a.openMini(a.config.currentPanel())
	case "overview":
		a.showMain()
		if window := a.primary(); window != nil {
			window.emit(map[string]any{"t": "openOverview"})
		}
	case "lock":
		a.lock("jump list")
	default:
		return false
	}
	return true
}
