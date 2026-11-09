//go:build windows

package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net"
	"strconv"
	"time"
)

// qemu-guest-agent runs inside each machine (installed on first boot) and
// answers on a virtio channel QEMU exposes on this computer's loopback. The
// lab uses it to shut machines down cleanly and as a heartbeat: a machine
// whose agent answered and then stays silent for minutes has hung, and is
// reset, the way a hardware watchdog would.

const (
	labHungAfter     = 3 * time.Minute
	labHungAfterSlow = 6 * time.Minute // software emulation
	labEventHung     = "hung-reset"
)

// guestAgent runs one guest-agent command. guest-sync first clears anything
// a previous, interrupted conversation left on the channel.
func guestAgent(port int, command string, arguments map[string]any, timeout time.Duration) (json.RawMessage, error) {
	if port == 0 {
		return nil, errors.New("no guest agent channel")
	}
	connection, err := net.DialTimeout("tcp", "127.0.0.1:"+strconv.Itoa(port), 2*time.Second)
	if err != nil {
		return nil, err
	}
	defer connection.Close()
	_ = connection.SetDeadline(time.Now().Add(timeout))
	reader := bufio.NewReader(connection)
	send := func(name string, args map[string]any) error {
		request := map[string]any{"execute": name}
		if args != nil {
			request["arguments"] = args
		}
		data, _ := json.Marshal(request)
		_, err := connection.Write(append(data, '\n'))
		return err
	}
	id := rand.Int64N(1 << 40)
	if err := send("guest-sync", map[string]any{"id": id}); err != nil {
		return nil, err
	}
	for {
		line, err := reader.ReadBytes('\n')
		if err != nil {
			return nil, err
		}
		var answer struct {
			Return json.Number `json:"return"`
		}
		if json.Unmarshal(line, &answer) == nil && answer.Return.String() == strconv.FormatInt(id, 10) {
			break
		}
	}
	if err := send(command, arguments); err != nil {
		return nil, err
	}
	line, err := reader.ReadBytes('\n')
	if err != nil {
		return nil, err
	}
	var answer struct {
		Return json.RawMessage `json:"return"`
		Error  *struct {
			Desc string `json:"desc"`
		} `json:"error"`
	}
	if err := json.Unmarshal(line, &answer); err != nil {
		return nil, err
	}
	if answer.Error != nil {
		return nil, errors.New(answer.Error.Desc)
	}
	return answer.Return, nil
}

// askShutdown asks the system inside to power off: through the guest agent
// when it answers (it does not depend on the guest's ACPI handling), else
// with the ACPI power button.
func askShutdown(vm labVM) error {
	if _, err := guestAgent(vm.AgentPort, "guest-ping", nil, 3*time.Second); err == nil {
		// guest-shutdown does not answer when it works: the guest goes away.
		_, err := guestAgent(vm.AgentPort, "guest-shutdown", map[string]any{"mode": "powerdown"}, 5*time.Second)
		var netErr net.Error
		if err == nil || errors.As(err, &netErr) || errors.Is(err, io.EOF) {
			return nil
		}
	}
	_, err := qmp(vm.QMPPort, "system_powerdown", nil)
	return err
}

type labBeat struct {
	pid    int
	seen   bool      // the agent has answered since QEMU started or was reset
	lastOK time.Time // when it last answered
}

// heartbeat pings a running machine's guest agent and resets the machine
// when an agent that was answering has been silent too long. Machines
// without the agent (or still booting) are never reset by this.
func (l *Lab) heartbeat(vm labVM) {
	if l.beats == nil {
		l.beats = map[string]*labBeat{}
	}
	beat := l.beats[vm.ID]
	if beat == nil || beat.pid != vm.PID {
		beat = &labBeat{pid: vm.PID}
		l.beats[vm.ID] = beat
	}
	if l.status(vm) != "running" || vm.Want == "stopped" || l.isBusy(vm.ID) {
		// Paused, shutting down or being worked on: silence is expected.
		beat.lastOK = time.Now()
		return
	}
	if _, err := guestAgent(vm.AgentPort, "guest-ping", nil, 3*time.Second); err == nil {
		beat.seen, beat.lastOK = true, time.Now()
		return
	}
	limit := labHungAfter
	if vm.Accel != "whpx" {
		limit = labHungAfterSlow
	}
	if !beat.seen || time.Since(beat.lastOK) < limit {
		return
	}
	silent := time.Since(beat.lastOK).Round(time.Second)
	beat.seen, beat.lastOK = false, time.Now()
	var recent []time.Time
	for _, at := range vm.Restarts {
		if time.Since(at) < labRestartWindow {
			recent = append(recent, at)
		}
	}
	if len(recent) >= labRestartsAllowed {
		// Resetting again would only loop; leave it for a person to look at.
		if vm.Event != labEventCrashLoop {
			l.recordEvent(vm.ID, labEventCrashLoop, fmt.Sprintf("the system inside stopped answering for %s again", silent), nil)
		}
		return
	}
	if err := l.reboot(vm.ID, false); err != nil {
		return
	}
	l.recordEvent(vm.ID, labEventHung, fmt.Sprintf("the system inside did not answer for %s and was reset", silent), func(vm *labVM) {
		vm.Restarts = append(recent, time.Now())
	})
}
