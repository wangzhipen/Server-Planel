package main

import (
	"log"
	"net"
	"net/http"
	"os"
	"strings"
	"sync/atomic"
	"time"
)

// systemd restarts the panel when these beats stop (WatchdogSec in the unit).
const (
	watchdogBeat       = 45 * time.Second
	watchdogProbeLimit = 30 * time.Second
)

// panelWatchdog tells systemd the panel is alive. Until the server is up it
// beats unconditionally, so a slow start is not mistaken for a hang; after that
// a beat needs the panel to have answered a real HTTP request.
type panelWatchdog struct {
	probe atomic.Pointer[string]
}

func startPanelWatchdog() *panelWatchdog {
	watchdog := &panelWatchdog{}
	socket := os.Getenv("NOTIFY_SOCKET")
	if socket == "" || os.Getenv("WATCHDOG_USEC") == "" {
		return watchdog
	}
	go func() {
		client := &http.Client{Timeout: watchdogProbeLimit, Transport: &http.Transport{Proxy: nil, DisableKeepAlives: true}}
		for {
			if url := watchdog.probe.Load(); url == nil || probeAnswers(client, *url) {
				if err := sendSystemdNotify(socket, "WATCHDOG=1"); err != nil {
					log.Printf("watchdog: notify systemd: %v", err)
				}
			} else {
				log.Printf("watchdog: the panel did not answer %s within %s", *url, watchdogProbeLimit)
			}
			time.Sleep(watchdogBeat)
		}
	}()
	return watchdog
}

// Serving starts the HTTP check against the address the server listens on.
func (w *panelWatchdog) Serving(address string) {
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return
	}
	if host == "" || host == "0.0.0.0" || host == "::" {
		host = "127.0.0.1"
	}
	url := "http://" + net.JoinHostPort(host, port) + "/health"
	w.probe.Store(&url)
}

func probeAnswers(client *http.Client, url string) bool {
	response, err := client.Get(url)
	if err != nil {
		return false
	}
	defer response.Body.Close()
	return response.StatusCode < 500
}

func sendSystemdNotify(socket, state string) error {
	if strings.HasPrefix(socket, "@") { // abstract namespace
		socket = "\x00" + socket[1:]
	}
	connection, err := net.DialUnix("unixgram", nil, &net.UnixAddr{Name: socket, Net: "unixgram"})
	if err != nil {
		return err
	}
	defer connection.Close()
	_, err = connection.Write([]byte(state))
	return err
}
