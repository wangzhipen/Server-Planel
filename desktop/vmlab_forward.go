//go:build windows

package main

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// Port forwards make a service inside a machine reachable from Windows: a
// port on this computer goes to a port in the machine. They are part of the
// machine's settings, applied when it starts and added or removed at once
// while it runs. By default only this computer can use them; a forward may
// be opened to the local network, which Windows' firewall asks about once.

type labForward struct {
	Proto     string `json:"proto"` // tcp or udp
	HostPort  int    `json:"hostPort"`
	GuestPort int    `json:"guestPort"`
	LAN       bool   `json:"lan,omitempty"` // listen on every address, not just loopback
	Note      string `json:"note,omitempty"`
}

func (f labForward) bind() string {
	if f.LAN {
		return "0.0.0.0"
	}
	return "127.0.0.1"
}

// rule is the forward in QEMU's hostfwd syntax.
func (f labForward) rule() string {
	return fmt.Sprintf("%s:%s:%d-:%d", f.Proto, f.bind(), f.HostPort, f.GuestPort)
}

func (l *Lab) checkForward(vm labVM, forward labForward) error {
	switch {
	case forward.Proto != "tcp" && forward.Proto != "udp":
		return errors.New("choose TCP or UDP")
	case forward.HostPort < 1024 || forward.HostPort > 65535:
		return errors.New("the port on this computer must be between 1024 and 65535")
	case forward.GuestPort < 1 || forward.GuestPort > 65535:
		return errors.New("the port in the machine must be between 1 and 65535")
	case len(forward.Note) > 60 || strings.ContainsAny(forward.Note, "\r\n"):
		return errors.New("the note must be one short line")
	}
	for _, other := range l.machines() {
		if forward.Proto == "tcp" && (other.SSHPort == forward.HostPort || other.SerialPort == forward.HostPort || other.QMPPort == forward.HostPort || other.AgentPort == forward.HostPort) {
			return fmt.Errorf("port %d is used by the lab for %s", forward.HostPort, other.Name)
		}
		for _, existing := range other.Forwards {
			if existing.Proto == forward.Proto && existing.HostPort == forward.HostPort {
				return fmt.Errorf("%s %d already goes to %s", strings.ToUpper(forward.Proto), forward.HostPort, other.Name)
			}
		}
	}
	if forward.Proto == "tcp" && !portFree(forward.HostPort) {
		return fmt.Errorf("another program on this computer already uses port %d", forward.HostPort)
	}
	return nil
}

func (l *Lab) addForward(id string, forward labForward) error {
	forward.Proto = strings.ToLower(strings.TrimSpace(forward.Proto))
	if forward.Proto == "" {
		forward.Proto = "tcp"
	}
	if !l.claim(id, "changing port forwards") {
		return errors.New("the machine is busy")
	}
	defer l.release(id)
	vm, err := l.machine(id)
	if err != nil {
		return err
	}
	if err := l.checkForward(vm, forward); err != nil {
		return err
	}
	if l.running(vm) {
		if _, err := qmp(vm.QMPPort, "human-monitor-command", map[string]any{"command-line": "hostfwd_add n0 " + forward.rule()}); err != nil {
			return fmt.Errorf("QEMU did not add the forward: %w", err)
		}
	}
	return l.updateMachine(id, func(vm *labVM) { vm.Forwards = append(vm.Forwards, forward) })
}

func (l *Lab) removeForward(id, proto string, hostPort int) error {
	if !l.claim(id, "changing port forwards") {
		return errors.New("the machine is busy")
	}
	defer l.release(id)
	vm, err := l.machine(id)
	if err != nil {
		return err
	}
	index := -1
	for position, forward := range vm.Forwards {
		if forward.Proto == proto && forward.HostPort == hostPort {
			index = position
		}
	}
	if index < 0 {
		return errors.New("no such forward")
	}
	forward := vm.Forwards[index]
	if l.running(vm) {
		_, _ = qmp(vm.QMPPort, "human-monitor-command", map[string]any{"command-line": "hostfwd_remove n0 " + forward.Proto + ":" + forward.bind() + ":" + strconv.Itoa(forward.HostPort)})
	}
	return l.updateMachine(id, func(vm *labVM) {
		kept := vm.Forwards[:0]
		for _, existing := range vm.Forwards {
			if existing.Proto != proto || existing.HostPort != hostPort {
				kept = append(kept, existing)
			}
		}
		vm.Forwards = kept
	})
}

// forwardArgs is the netdev's hostfwd list: SSH, then the machine's forwards.
func forwardArgs(vm labVM) string {
	out := ",hostfwd=tcp:127.0.0.1:" + strconv.Itoa(vm.SSHPort) + "-:22"
	for _, forward := range vm.Forwards {
		out += ",hostfwd=" + forward.rule()
	}
	return out
}

// restrictArg keeps a machine off every network but its own forwards.
func restrictArg(vm labVM) string {
	if vm.Isolated {
		return ",restrict=on"
	}
	return ""
}
