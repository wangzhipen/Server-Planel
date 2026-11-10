//go:build windows

package main

import (
	"bufio"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"
)

// The lab network joins machines to each other: each member has a second
// network card on a switch inside the client, and a fixed address in
// 10.88.0.0/24 that stays with it. It reaches nothing else; the internet
// and port forwards stay on the first card.
//
// QEMU connects the card to the switch's port on this computer's loopback
// (a "stream" netdev: each frame is its length, 4 bytes big-endian, then
// the frame) and connects again when the switch was away, so a client
// update interrupts the network for a moment only. The client that looks
// after the machines runs the switch; a test or a second client that finds
// the port taken leaves it to the one that has it.

const (
	labNetPrefix  = "10.88.0."
	labNetFirst   = 11
	labNetLast    = 250
	labFrameLimit = 65550
)

// labNetMAC is the machine's card on the lab network: its first card's
// address under another prefix.
func labNetMAC(vm labVM) string {
	return "52:54:01" + vm.MAC[8:]
}

func labNetArgs(vm labVM, port int) []string {
	if vm.LabIP == "" || port == 0 {
		return nil
	}
	return []string{
		"-netdev", "stream,id=n1,server=off,addr.type=inet,addr.host=127.0.0.1,addr.port=" + strconv.Itoa(port) + ",reconnect-ms=2000",
		"-device", "virtio-net-pci,netdev=n1,mac=" + labNetMAC(vm),
	}
}

// nextLabIP is the lowest address no other machine has.
func (l *Lab) nextLabIP(except string) (string, error) {
	taken := l.reservedLabIPs()
	for _, vm := range l.machines() {
		if vm.ID != except {
			taken[vm.LabIP] = true
		}
	}
	for host := labNetFirst; host <= labNetLast; host++ {
		if address := labNetPrefix + strconv.Itoa(host); !taken[address] {
			return address, nil
		}
	}
	return "", errors.New("the lab network is full")
}

// labNetScript configures the card inside the machine: netplan on Ubuntu,
// NetworkManager on Rocky. Running it again replaces what it wrote.
func labNetScript(vm labVM) string {
	mac, address := labNetMAC(vm), vm.LabIP
	return "mac=" + mac + "; ip=" + address + "; dev=''; " +
		"for i in 1 2 3 4 5 6 7 8 9 10; do for d in /sys/class/net/*; do [ \"$(cat $d/address 2>/dev/null)\" = \"$mac\" ] && dev=${d##*/}; done; [ -n \"$dev\" ] && break; sleep 1; done; " +
		"if [ -z \"$dev\" ]; then echo 'lab network: no card'; " +
		"elif command -v netplan >/dev/null 2>&1; then " +
		"printf 'network:\\n  version: 2\\n  ethernets:\\n    splab:\\n      match:\\n        macaddress: \"%s\"\\n      addresses: [%s/24]\\n      dhcp4: false\\n      dhcp6: false\\n      link-local: []\\n' \"$mac\" \"$ip\" > /etc/netplan/60-server-panel-lab.yaml; " +
		"chmod 600 /etc/netplan/60-server-panel-lab.yaml; netplan apply; " +
		"else nmcli connection delete server-panel-lab >/dev/null 2>&1; " +
		"nmcli connection add type ethernet con-name server-panel-lab ifname \"$dev\" ipv4.method manual ipv4.addresses \"$ip/24\" ipv6.method disabled connection.autoconnect yes >/dev/null && nmcli connection up server-panel-lab >/dev/null; fi; " +
		"echo \"lab network: $dev $ip\""
}

// labNetRemoveScript undoes labNetScript.
const labNetRemoveScript = "rm -f /etc/netplan/60-server-panel-lab.yaml; nmcli connection delete server-panel-lab >/dev/null 2>&1; true"

// switchPort is the switch's port, chosen once and kept.
func (l *Lab) switchPort() (int, error) {
	l.mu.Lock()
	port := l.settings.SwitchPort
	l.mu.Unlock()
	if port != 0 {
		return port, nil
	}
	port, err := freePort()
	if err != nil {
		return 0, err
	}
	l.mu.Lock()
	l.settings.SwitchPort = port
	l.mu.Unlock()
	return port, l.saveSettings()
}

// ensureSwitch runs the switch in this client unless another has it.
func (l *Lab) ensureSwitch() {
	port, err := l.switchPort()
	if err != nil {
		logf("vmlab: lab network port: %v", err)
		return
	}
	labSwitchOnce.Lock()
	defer labSwitchOnce.Unlock()
	if labSwitchRunning == port {
		return
	}
	listener, err := net.Listen("tcp", "127.0.0.1:"+strconv.Itoa(port))
	if err != nil {
		return // another client runs it
	}
	labSwitchRunning = port
	go func() {
		newLabSwitch().serve(listener)
		// Let the next machine start or watchdog pass run it again.
		labSwitchOnce.Lock()
		if labSwitchRunning == port {
			labSwitchRunning = 0
		}
		labSwitchOnce.Unlock()
	}()
}

var (
	labSwitchOnce    sync.Mutex
	labSwitchRunning int
)

type labSwitchPort struct {
	conn net.Conn
	out  chan []byte
}

type labSwitch struct {
	mu    sync.Mutex
	ports map[*labSwitchPort]bool
	macs  map[[6]byte]*labSwitchPort
}

func newLabSwitch() *labSwitch {
	return &labSwitch{ports: map[*labSwitchPort]bool{}, macs: map[[6]byte]*labSwitchPort{}}
}

func (s *labSwitch) serve(listener net.Listener) {
	for {
		conn, err := listener.Accept()
		if err != nil {
			logf("vmlab: lab network switch stopped: %v", err)
			return
		}
		go s.attach(conn)
	}
}

func (s *labSwitch) attach(conn net.Conn) {
	port := &labSwitchPort{conn: conn, out: make(chan []byte, 256)}
	s.mu.Lock()
	s.ports[port] = true
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.ports, port)
		for mac, owner := range s.macs {
			if owner == port {
				delete(s.macs, mac)
			}
		}
		s.mu.Unlock()
		close(port.out)
		conn.Close()
	}()
	go func() {
		writer := bufio.NewWriterSize(conn, 64<<10)
		for frame := range port.out {
			if writeFrame(writer, frame) != nil {
				conn.Close()
				for range port.out {
				}
				return
			}
			if len(port.out) == 0 && writer.Flush() != nil {
				conn.Close()
			}
		}
	}()
	reader := bufio.NewReaderSize(conn, 64<<10)
	for {
		frame, err := readFrame(reader)
		if err != nil {
			return
		}
		s.forward(port, frame)
	}
}

func readFrame(reader io.Reader) ([]byte, error) {
	var header [4]byte
	if _, err := io.ReadFull(reader, header[:]); err != nil {
		return nil, err
	}
	size := binary.BigEndian.Uint32(header[:])
	if size < 14 || size > labFrameLimit {
		return nil, fmt.Errorf("frame of %d bytes", size)
	}
	frame := make([]byte, size)
	_, err := io.ReadFull(reader, frame)
	return frame, err
}

func writeFrame(writer io.Writer, frame []byte) error {
	var header [4]byte
	binary.BigEndian.PutUint32(header[:], uint32(len(frame)))
	if _, err := writer.Write(header[:]); err != nil {
		return err
	}
	_, err := writer.Write(frame)
	return err
}

// forward learns where the sender is and passes the frame on: to the port
// that has its destination, or to every other port for broadcasts and
// addresses not seen yet. A port that cannot keep up loses frames, as a
// real switch would; it never holds the others up.
func (s *labSwitch) forward(from *labSwitchPort, frame []byte) {
	var destination, source [6]byte
	copy(destination[:], frame[0:6])
	copy(source[:], frame[6:12])
	s.mu.Lock()
	if source[0]&1 == 0 {
		s.macs[source] = from
	}
	var targets []*labSwitchPort
	if to, known := s.macs[destination]; known && destination[0]&1 == 0 {
		if to != from {
			targets = []*labSwitchPort{to}
		}
	} else {
		for port := range s.ports {
			if port != from {
				targets = append(targets, port)
			}
		}
	}
	for _, port := range targets {
		select {
		case port.out <- frame:
		default:
		}
	}
	s.mu.Unlock()
}

// ---- turning it on and off ----

// setLabNetwork joins a machine to the lab network or takes it off. The
// card is added when QEMU starts: a running machine is restarted, a stopped
// one is configured inside when it next starts.
func (l *Lab) setLabNetwork(id string, on bool) (*labJob, error) {
	vm, err := l.machine(id)
	if err != nil {
		return nil, err
	}
	if (vm.LabIP != "") == on {
		return nil, nil
	}
	address := ""
	if on {
		if address, err = l.nextLabIP(id); err != nil {
			return nil, err
		}
	}
	running := l.running(vm)
	return l.startJob("network", id, "Changing the lab network of "+vm.Name, func(ctx context.Context, job *labJob) error {
		if running && !on {
			_, _ = l.runSSH(ctx, vm, "sudo sh -c "+shellQuote(labNetRemoveScript), time.Minute)
		}
		if err := l.updateMachine(id, func(vm *labVM) { vm.LabIP, vm.LabNetPending = address, on }); err != nil {
			return err
		}
		if err := l.writeSeedFor(id); err != nil {
			logf("vmlab: seed for %s: %v", id, err)
		}
		if !running {
			l.report(job, 1, "Applies when "+vm.Name+" next starts")
			return nil
		}
		l.report(job, 0.2, "Restarting "+vm.Name+" with its new network card")
		if err := l.restartForJob(id); err != nil {
			return err
		}
		if on {
			return l.applyLabNetwork(ctx, job, id)
		}
		return nil
	})
}

// writeSeedFor rewrites a machine's seed from its saved settings.
func (l *Lab) writeSeedFor(id string) error {
	vm, err := l.machine(id)
	if err != nil {
		return err
	}
	return l.writeSeed(vm, "")
}

// restartForJob restarts a machine held by a job (reboot claims it itself).
func (l *Lab) restartForJob(id string) error {
	vm, err := l.machine(id)
	if err != nil {
		return err
	}
	if askShutdown(vm) == nil {
		for wait := 0; wait < 120 && l.running(vm); wait++ {
			time.Sleep(500 * time.Millisecond)
		}
	}
	if err := l.kill(vm); err != nil {
		return err
	}
	return l.boot(id)
}

// applyLabNetwork waits for SSH and configures the card inside.
func (l *Lab) applyLabNetwork(ctx context.Context, job *labJob, id string) error {
	deadline := time.Now().Add(10 * time.Minute)
	for {
		vm, err := l.machine(id)
		if err != nil {
			return err
		}
		if !l.running(vm) {
			return errors.New(vm.Name + " stopped before its lab network was set up")
		}
		if _, err := l.runSSH(ctx, vm, "true", 20*time.Second); err == nil {
			if job != nil {
				l.report(job, 0.9, "Setting up the lab network inside "+vm.Name)
			}
			output, err := l.runSSH(ctx, vm, "sudo sh -c "+shellQuote(labNetScript(vm)), 2*time.Minute)
			if err != nil || !strings.Contains(output, "lab network: ") || strings.Contains(output, "no card") {
				return fmt.Errorf("the lab network was not set up inside %s: %s", vm.Name, clip(output, 300))
			}
			return l.updateMachine(id, func(vm *labVM) { vm.LabNetPending = false })
		}
		if time.Now().After(deadline) || ctx.Err() != nil {
			return errors.New("SSH did not answer; the lab network is set up when it next starts")
		}
		time.Sleep(5 * time.Second)
	}
}

// lanAddresses are this computer's IPv4 addresses others on the local
// network can reach a forward opened to it by: private addresses of
// interfaces that are up, without link-local ones and the 198.18.0.0/15
// range proxies use for their virtual adapters.
func lanAddresses() []string {
	out := []string{}
	interfaces, _ := net.Interfaces()
	for _, item := range interfaces {
		if item.Flags&net.FlagUp == 0 || item.Flags&net.FlagLoopback != 0 {
			continue
		}
		addresses, _ := item.Addrs()
		for _, address := range addresses {
			network, ok := address.(*net.IPNet)
			if !ok {
				continue
			}
			ip := network.IP.To4()
			if ip == nil || !ip.IsPrivate() || ip.IsLinkLocalUnicast() || (ip[0] == 198 && ip[1]&0xfe == 18) {
				continue
			}
			out = append(out, ip.String())
		}
	}
	return out
}
