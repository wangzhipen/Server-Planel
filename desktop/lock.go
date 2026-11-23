//go:build windows

package main

import (
	"net/http"
	"sync/atomic"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var appLocked atomic.Bool

// The client's own lock: while the person is away it covers every window, and
// Windows Hello (face, fingerprint or the Windows PIN) lets them back in. The
// panel's login is untouched, so nothing has to be typed again. Someone who can't
// get past Hello can still sign out of every panel, which unlocks a client that
// no longer has anything to show.

var (
	combase                    = windows.NewLazySystemDLL("combase.dll")
	procRoGetActivationFactory = combase.NewProc("RoGetActivationFactory")
	procWindowsCreateString    = combase.NewProc("WindowsCreateString")
	procWindowsDeleteString    = combase.NewProc("WindowsDeleteString")
	procGetLastInputInfo       = user32.NewProc("GetLastInputInfo")
	procGetTickCount           = kernel32.NewProc("GetTickCount")
	procWTSRegisterSession     = windows.NewLazySystemDLL("wtsapi32.dll").NewProc("WTSRegisterSessionNotification")

	iidConsentInterop = windows.GUID{Data1: 0x39e050c3, Data2: 0x4e74, Data3: 0x441a, Data4: [8]byte{0x8d, 0xc0, 0xb8, 0x11, 0x04, 0xdf, 0x94, 0x9c}}
	// IAsyncOperation<UserConsentVerificationResult>
	iidConsentOperation = windows.GUID{Data1: 0xfd596ffd, Data2: 0x2318, Data3: 0x558f, Data4: [8]byte{0x9d, 0xbe, 0xd2, 0x1d, 0xf4, 0x37, 0x64, 0xa5}}
	iidAsyncInfo        = windows.GUID{Data1: 0x00000036, Data4: [8]byte{0xc0, 0, 0, 0, 0, 0, 0, 0x46}}
)

const (
	wmWTSSessionChange = 0x02B1
	wtsSessionLock     = 0x7
	lockCheckEvery     = 20 * time.Second
)

// Hello's answers, as UserConsentVerificationResult numbers them.
var helloResults = map[uintptr]string{0: "verified", 1: "noDevice", 2: "notSetUp", 3: "disabled", 4: "busy", 5: "tooManyTries", 6: "cancelled"}

type lastInputInfo struct {
	Size uint32
	Time uint32
}

// idleFor is how long nobody has touched the keyboard or mouse, anywhere.
func idleFor() time.Duration {
	info := lastInputInfo{}
	info.Size = uint32(unsafe.Sizeof(info))
	if r, _, _ := procGetLastInputInfo.Call(uintptr(unsafe.Pointer(&info))); r == 0 {
		return 0
	}
	now, _, _ := procGetTickCount.Call()
	return time.Duration(uint32(now)-info.Time) * time.Millisecond
}

// watchAway locks after the idle time and when Windows locks.
func (a *App) watchAway() {
	procWTSRegisterSession.Call(a.agent, 0)
	var check func()
	check = func() {
		if !a.quitting {
			lock := a.config.Lock
			if lock.Enabled && lock.IdleMinutes > 0 && !a.locked && idleFor() >= time.Duration(lock.IdleMinutes)*time.Minute {
				a.lock("away for a while")
			}
			time.AfterFunc(lockCheckEvery, func() { ui(check) })
		}
	}
	time.AfterFunc(lockCheckEvery, func() { ui(check) })
}

func (a *App) onSessionChange(event uintptr) {
	if event == wtsSessionLock && a.config.Lock.Enabled && a.config.Lock.WithWindows {
		a.lock("windows locked")
	}
}

// lock covers every window. Asked for by hand it works without the setting;
// the idle and Windows triggers check the setting first. It holds across a
// restart, so quitting is no way around it.
func (a *App) lock(reason string) {
	if a.locked {
		return
	}
	logf("locked: %s", reason)
	a.locked = true
	appLocked.Store(true)
	a.config.Lock.Locked = true
	a.config.save()
	a.broadcastState()
}

func (a *App) unlocked() {
	logf("unlocked")
	a.locked = false
	appLocked.Store(false)
	a.config.Lock.Locked = false
	a.config.save()
	a.broadcastState()
}

// verifyHello asks Windows Hello who is there, over w's window, and reports
// "verified" or why not. done runs on the UI thread.
func verifyHello(owner uintptr, message string, done func(result string)) {
	className := "Windows.Security.Credentials.UI.UserConsentVerifier"
	var name uintptr
	encoded, _ := windows.UTF16FromString(className)
	if hr, _, _ := procWindowsCreateString.Call(uintptr(unsafe.Pointer(&encoded[0])), uintptr(len(encoded)-1), uintptr(unsafe.Pointer(&name))); hr != 0 {
		done("unavailable")
		return
	}
	defer procWindowsDeleteString.Call(name)
	var interop uintptr
	if hr, _, _ := procRoGetActivationFactory.Call(name, uintptr(unsafe.Pointer(&iidConsentInterop)), uintptr(unsafe.Pointer(&interop))); hr != 0 || interop == 0 {
		logf("hello: no factory %x", hr)
		done("unavailable")
		return
	}
	text, _ := windows.UTF16FromString(message)
	var prompt uintptr
	procWindowsCreateString.Call(uintptr(unsafe.Pointer(&text[0])), uintptr(len(text)-1), uintptr(unsafe.Pointer(&prompt)))
	var operation uintptr
	hr := comCall(interop, 6, owner, prompt, uintptr(unsafe.Pointer(&iidConsentOperation)), uintptr(unsafe.Pointer(&operation))) // RequestVerificationForWindowAsync
	procWindowsDeleteString.Call(prompt)
	comRelease(interop)
	if hr != 0 || operation == 0 {
		logf("hello: request refused %x", hr)
		done("unavailable")
		return
	}
	var info uintptr
	if comCall(operation, 0, uintptr(unsafe.Pointer(&iidAsyncInfo)), uintptr(unsafe.Pointer(&info))) != 0 || info == 0 {
		comRelease(operation)
		done("unavailable")
		return
	}
	// The dialog runs by itself; its answer is looked for between messages.
	var poll func()
	started := time.Now()
	poll = func() {
		var status uint32
		comCall(info, 7, uintptr(unsafe.Pointer(&status))) // get_Status
		switch {
		case status == 0 && time.Since(started) < 5*time.Minute:
			time.AfterFunc(150*time.Millisecond, func() { ui(poll) })
			return
		case status == 1:
			var result uint32
			comCall(operation, 8, uintptr(unsafe.Pointer(&result))) // GetResults
			answer, ok := helloResults[uintptr(result)]
			if !ok {
				answer = "unavailable"
			}
			comRelease(info)
			comRelease(operation)
			done(answer)
		default:
			comCall(info, 9) // Cancel
			comRelease(info)
			comRelease(operation)
			done("cancelled")
		}
	}
	ui(poll)
}

// signOutEverywhere ends every panel's login here: the way out of the lock for
// someone Hello doesn't know.
func (a *App) signOutEverywhere() {
	gateways := []*Gateway{}
	for index := range a.config.Panels {
		if gateway, err := a.gatewayFor(&a.config.Panels[index]); err == nil {
			gateways = append(gateways, gateway)
		}
	}
	// The panels are told away from the UI thread; a slow one must not freeze the windows.
	go func() {
		for _, gateway := range gateways {
			if gateway.hasSession() {
				request, _ := http.NewRequest(http.MethodPost, gateway.origin+"/logout", nil)
				request.AddCookie(&http.Cookie{Name: gateway.cookieName, Value: gateway.secret})
				client := http.Client{Timeout: 5 * time.Second}
				if response, err := client.Do(request); err == nil {
					response.Body.Close()
				}
			}
		}
		ui(func() {
			for _, gateway := range gateways {
				gateway.forgetSession()
			}
			logf("signed out of every panel to unlock")
			a.unlocked()
			for _, window := range a.order {
				window.load("")
			}
		})
	}()
}
