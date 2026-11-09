//go:build windows

package main

import (
	"time"

	"golang.org/x/sys/windows"
)

// After a sleep, or when the computer moves to another network (Wi-Fi to a
// phone's hotspot, a VPN coming up), the connections held open to the panels
// lead nowhere. Waiting for them to time out is what makes a client feel stuck,
// so they are dropped at once and everything that can reconnect does.

var procNotifyAddrChange = windows.NewLazySystemDLL("iphlpapi.dll").NewProc("NotifyAddrChange")

// watchNetwork reports address changes, a couple of seconds after the last one:
// a network coming up changes several addresses in a row.
func (a *App) watchNetwork() {
	changes := make(chan struct{}, 1)
	go func() {
		for {
			// With no handle and no overlapped structure the call waits for the next change.
			if r, _, _ := procNotifyAddrChange.Call(0, 0); r != 0 {
				logf("network watch stopped: %d", r)
				return
			}
			select {
			case changes <- struct{}{}:
			default:
			}
		}
	}()
	go func() {
		for range changes {
			time.Sleep(2 * time.Second)
			// What piled up while waiting is the same change.
			select {
			case <-changes:
			default:
			}
			ui(func() { a.reconnectAll("the network changed") })
		}
	}()
}

// reconnectAll drops the connections that may be dead and tells every page to reconnect now.
func (a *App) reconnectAll(reason string) {
	if a.quitting {
		return
	}
	logf("reconnecting: %s", reason)
	for _, gateway := range a.gateways {
		gateway.forgetConnections()
	}
	for _, window := range a.order {
		window.emit(map[string]any{"t": "resume"})
	}
	a.updater.checkSoon()
}

// forgetConnections closes the idle ones and starts the failure count over:
// misses before the change say nothing about the network after it.
func (g *Gateway) forgetConnections() {
	g.missed.Store(0)
	if route := g.route.Load(); route != nil {
		route.transport.CloseIdleConnections()
	}
}
