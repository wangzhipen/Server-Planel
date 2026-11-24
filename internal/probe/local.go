package probe

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"math"
	"net"
	"os"
	"os/exec"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"golang.org/x/net/icmp"
	"golang.org/x/net/ipv4"
	"golang.org/x/net/ipv6"
)

// RunLocal probes from this machine. The panel runs it for its own node and
// the Agent runs it on hosts ("server-panel-agent probe-run"), so every node
// answers the same way without depending on the host's tools.
func RunLocal(ctx context.Context, spec Spec) Result {
	result := Result{At: time.Now().UTC()}
	ctx, cancel := context.WithTimeout(ctx, Budget(spec))
	defer cancel()
	switch spec.Kind {
	case KindHTTP:
		panelHTTP(ctx, spec, &result)
	case KindWebSocket:
		panelWebSocket(ctx, spec, &result)
	case KindTCP:
		panelTCP(ctx, spec, &result)
	case KindUDP:
		panelUDP(ctx, spec, &result)
	case KindGRPC:
		panelGRPC(ctx, spec, &result)
	case KindDNS:
		panelDNS(ctx, spec, &result)
	case KindSSL:
		panelSSL(ctx, spec, &result)
	case KindDomain:
		panelDomainRDAP(ctx, spec, &result)
	case KindPing:
		localPing(ctx, spec, &result)
	case KindTrace:
		localTrace(ctx, spec, &result)
	case KindPollution:
		checkPollution(ctx, spec, &result)
	case KindICP:
		checkICP(ctx, spec, &result)
	case KindIP:
		checkIP(ctx, spec, &result)
	default:
		result.Error, result.Skipped = "不支持的检测类型", true
	}
	return result
}

// Budget is how long one node may take for a spec.
func Budget(spec Spec) time.Duration {
	budget := time.Duration(spec.Timeout+2) * time.Second
	switch spec.Kind {
	case KindTrace:
		budget = 75 * time.Second // tracepath buffers its output; a killed run returns nothing
	case KindPing:
		budget += time.Duration(spec.Count) * 2200 * time.Millisecond
	case KindPollution:
		budget = 12 * time.Second
	case KindICP:
		budget = time.Duration(spec.Timeout*2+2) * time.Second // https, then http
	}
	return budget
}

func privileged() bool { return os.Geteuid() == 0 }

func firstIP(ctx context.Context, host string) (net.IP, error) {
	ips, err := net.DefaultResolver.LookupIP(ctx, "ip", host)
	if err != nil || len(ips) == 0 {
		return nil, fmt.Errorf("域名无法解析")
	}
	for _, candidate := range ips {
		if candidate.To4() != nil {
			return candidate, nil
		}
	}
	return ips[0], nil
}

// localPing uses unprivileged ICMP sockets (net.ipv4.ping_group_range) and,
// as root, a raw socket.
func localPing(ctx context.Context, spec Spec, result *Result) {
	ip, err := firstIP(ctx, spec.Target)
	if err != nil {
		result.Error = err.Error()
		return
	}
	v4 := ip.To4() != nil
	network, proto := "udp4", 1
	if !v4 {
		network, proto = "udp6", 58
	}
	raw := false
	conn, err := icmp.ListenPacket(network, "")
	if err != nil && privileged() {
		if v4 {
			conn, err = icmp.ListenPacket("ip4:icmp", "0.0.0.0")
		} else {
			conn, err = icmp.ListenPacket("ip6:ipv6-icmp", "::")
		}
		raw = err == nil
	}
	if err != nil {
		result.Error, result.Skipped = "本机不允许发送 ICMP（需要 root，或 net.ipv4.ping_group_range 包含运行用户），请改用 TCP 检测或其他节点", true
		return
	}
	defer conn.Close()
	var destination net.Addr = &net.UDPAddr{IP: ip}
	if raw {
		destination = &net.IPAddr{IP: ip}
	}
	rtts := []float64{}
	id := (os.Getpid() ^ int(time.Now().UnixNano())) & 0xffff
	for seq := 1; seq <= spec.Count && ctx.Err() == nil; seq++ {
		var kind icmp.Type = ipv4.ICMPTypeEcho
		if !v4 {
			kind = ipv6.ICMPTypeEchoRequest
		}
		payload := []byte(fmt.Sprintf("server-panel-%d-%d", id, seq))
		message, _ := (&icmp.Message{Type: kind, Body: &icmp.Echo{ID: id, Seq: seq, Data: payload}}).Marshal(nil)
		start := time.Now()
		if _, err := conn.WriteTo(message, destination); err != nil {
			continue
		}
		deadline := start.Add(2 * time.Second)
		_ = conn.SetReadDeadline(deadline)
		buffer := make([]byte, 1500)
		for time.Now().Before(deadline) && ctx.Err() == nil {
			n, _, err := conn.ReadFrom(buffer)
			if err != nil {
				break
			}
			reply, err := icmp.ParseMessage(proto, buffer[:n])
			if err != nil {
				continue
			}
			if echo, ok := reply.Body.(*icmp.Echo); ok && echo.Seq == seq && bytes.Equal(echo.Data, payload) {
				rtts = append(rtts, ms(time.Since(start)))
				break
			}
		}
		if seq < spec.Count {
			time.Sleep(200 * time.Millisecond)
		}
	}
	minimum, average, maximum := stats(rtts)
	judgePing(spec, result, len(rtts), minimum, average, maximum, ip.String())
}

func stats(values []float64) (float64, float64, float64) {
	if len(values) == 0 {
		return 0, 0, 0
	}
	sorted := append([]float64(nil), values...)
	sort.Float64s(sorted)
	sum := 0.0
	for _, value := range sorted {
		sum += value
	}
	return sorted[0], math.Round(sum/float64(len(sorted))*100) / 100, sorted[len(sorted)-1]
}

// Hop is one router on the path.
type Hop struct {
	Hop      int     `json:"hop"`
	Address  string  `json:"address"` // "*" when nothing answered
	Sent     int     `json:"sent"`
	Received int     `json:"received"`
	Loss     int     `json:"lossPercent"`
	MinMs    float64 `json:"minMs,omitempty"`
	AvgMs    float64 `json:"avgMs,omitempty"`
	MaxMs    float64 `json:"maxMs,omitempty"`
	Ms       float64 `json:"ms,omitempty"` // = AvgMs; kept for older pages
	Location string  `json:"location,omitempty"`
	Network  string  `json:"network,omitempty"`
}

func newHop(number int, address string, rtts []float64, sent int) Hop {
	hop := Hop{Hop: number, Address: address, Sent: sent, Received: len(rtts)}
	if hop.Address == "" || len(rtts) == 0 && address == "" {
		hop.Address = "*"
	}
	if sent > 0 {
		hop.Loss = 100 - len(rtts)*100/sent
	}
	hop.MinMs, hop.AvgMs, hop.MaxMs = stats(rtts)
	hop.Ms = hop.AvgMs
	return hop
}

// localTrace sends ICMP echoes with rising TTLs from a raw socket when it
// can (root, IPv4): three probes per hop like mtr, so every hop gets loss and
// min/avg/max. Without privileges it runs traceroute (three probes) or
// tracepath (one).
func localTrace(ctx context.Context, spec Spec, result *Result) {
	ctx, cancel := context.WithTimeout(ctx, 72*time.Second)
	defer cancel()
	ip, err := firstIP(ctx, spec.Target)
	if err != nil {
		result.Error = err.Error()
		return
	}
	var hops []Hop
	reached := false
	method := ""
	if privileged() && ip.To4() != nil {
		hops, reached, err = icmpTrace(ctx, ip, 30, 3)
		method = "icmp"
	}
	if method == "" || err != nil {
		var output []byte
		if path, lookErr := exec.LookPath("traceroute"); lookErr == nil {
			output, err = exec.CommandContext(ctx, path, "-n", "-q", "3", "-w", "2", "-m", "30", ip.String()).CombinedOutput()
			hops, method = parseTraceroute(string(output)), "traceroute"
		} else if path, lookErr := exec.LookPath("tracepath"); lookErr == nil {
			output, err = exec.CommandContext(ctx, path, "-n", "-m", "18", ip.String()).CombinedOutput()
			hops, method = parseHops(string(output)), "tracepath"
		} else {
			result.Error, result.Skipped = "本机没有 traceroute / tracepath，且没有发送 ICMP 的权限", true
			return
		}
		if len(hops) == 0 {
			result.Error = "路由追踪没有结果：" + clip(strings.TrimSpace(string(output)), 200)
			return
		}
		last := hops[len(hops)-1]
		reached = last.Address == ip.String()
	}
	if len(hops) == 0 {
		result.Error = "路由追踪没有结果"
		return
	}
	result.Detail = map[string]any{"hops": hops, "address": ip.String(), "reached": reached, "method": method}
	result.OK = true
	result.Latency = float64(len(hops))
	if !reached {
		result.Detail["note"] = "最后几跳没有响应（目标或中间路由可能禁止 ICMP/UDP 探测），不代表目标不可访问"
	}
}

// icmpTrace probes every TTL in rounds and matches the Time Exceeded and
// Echo Reply messages back to their probe by ID and sequence.
func icmpTrace(ctx context.Context, ip net.IP, maxHops, rounds int) ([]Hop, bool, error) {
	conn, err := icmp.ListenPacket("ip4:icmp", "0.0.0.0")
	if err != nil {
		return nil, false, err
	}
	defer conn.Close()
	packets := conn.IPv4PacketConn()
	id := (os.Getpid() ^ int(time.Now().UnixNano())) & 0xffff
	type reply struct {
		seq   int
		from  string
		at    time.Time
		final bool
	}
	replies := make(chan reply, 1024)
	stop := make(chan struct{})
	go func() {
		buffer := make([]byte, 1500)
		for {
			select {
			case <-stop:
				return
			default:
			}
			_ = conn.SetReadDeadline(time.Now().Add(200 * time.Millisecond))
			n, peer, err := conn.ReadFrom(buffer)
			if err != nil {
				continue
			}
			at := time.Now()
			message, err := icmp.ParseMessage(1, buffer[:n])
			if err != nil {
				continue
			}
			from := peer.String()
			switch body := message.Body.(type) {
			case *icmp.Echo:
				if message.Type == ipv4.ICMPTypeEchoReply && body.ID == id {
					replies <- reply{seq: body.Seq, from: from, at: at, final: true}
				}
			case *icmp.TimeExceeded:
				if seq, ok := innerEcho(body.Data, id); ok {
					replies <- reply{seq: seq, from: from, at: at}
				}
			case *icmp.DstUnreach:
				if seq, ok := innerEcho(body.Data, id); ok {
					replies <- reply{seq: seq, from: from, at: at, final: true}
				}
			}
		}
	}()
	defer close(stop)
	sent := map[int]time.Time{}
	for round := 0; round < rounds && ctx.Err() == nil; round++ {
		for ttl := 1; ttl <= maxHops; ttl++ {
			seq := ttl*16 + round
			message, _ := (&icmp.Message{Type: ipv4.ICMPTypeEcho, Body: &icmp.Echo{ID: id, Seq: seq, Data: []byte("server-panel-trace")}}).Marshal(nil)
			if err := packets.SetTTL(ttl); err != nil {
				return nil, false, err
			}
			sent[seq] = time.Now()
			_, _ = conn.WriteTo(message, &net.IPAddr{IP: ip})
			time.Sleep(3 * time.Millisecond)
		}
		time.Sleep(400 * time.Millisecond)
	}
	wait := time.NewTimer(2500 * time.Millisecond)
	defer wait.Stop()
	type hopData struct {
		rtts  []float64
		froms map[string]int
		final bool
	}
	data := map[int]*hopData{}
collect:
	for {
		select {
		case item := <-replies:
			start, ok := sent[item.seq]
			if !ok {
				continue
			}
			delete(sent, item.seq) // one answer per probe
			ttl := item.seq / 16
			entry := data[ttl]
			if entry == nil {
				entry = &hopData{froms: map[string]int{}}
				data[ttl] = entry
			}
			entry.rtts = append(entry.rtts, ms(item.at.Sub(start)))
			entry.froms[item.from]++
			entry.final = entry.final || item.final
		case <-wait.C:
			break collect
		case <-ctx.Done():
			break collect
		}
	}
	last, reached := 0, false
	for ttl := 1; ttl <= maxHops; ttl++ {
		if entry := data[ttl]; entry != nil {
			last = ttl
			if entry.final {
				reached = true
				break
			}
		}
	}
	hops := []Hop{}
	for ttl := 1; ttl <= last; ttl++ {
		entry := data[ttl]
		if entry == nil {
			hops = append(hops, newHop(ttl, "*", nil, rounds))
			continue
		}
		address, best := "", 0
		for from, count := range entry.froms {
			if count > best || count == best && from < address {
				address, best = from, count
			}
		}
		hops = append(hops, newHop(ttl, address, entry.rtts, rounds))
	}
	return hops, reached, nil
}

// innerEcho reads our echo's sequence out of the original datagram an ICMP
// error quotes (IPv4 header + the first 8 bytes of the echo).
func innerEcho(data []byte, id int) (int, bool) {
	if len(data) < 20 {
		return 0, false
	}
	headerLength := int(data[0]&0x0f) * 4
	if len(data) < headerLength+8 || data[headerLength] != 8 {
		return 0, false
	}
	if int(binary.BigEndian.Uint16(data[headerLength+4:])) != id {
		return 0, false
	}
	return int(binary.BigEndian.Uint16(data[headerLength+6:])), true
}

var traceRTT = regexp.MustCompile(`^[\d.]+$`)

// parseTraceroute reads `traceroute -n -q 3` output: a hop number, then
// addresses, times followed by "ms", and "*" for lost probes.
func parseTraceroute(output string) []Hop {
	hops := []Hop{}
	for _, line := range strings.Split(output, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		number, err := strconv.Atoi(fields[0])
		if err != nil {
			continue
		}
		address := ""
		rtts := []float64{}
		sent := 0
		for index := 1; index < len(fields); index++ {
			field := fields[index]
			switch {
			case field == "*":
				sent++
			case net.ParseIP(field) != nil:
				if address == "" {
					address = field
				}
			case traceRTT.MatchString(field) && index+1 < len(fields) && fields[index+1] == "ms":
				value, _ := strconv.ParseFloat(field, 64)
				rtts = append(rtts, value)
				sent++
				index++
			}
		}
		if sent == 0 {
			continue
		}
		if address == "" {
			address = "*"
		}
		hops = append(hops, newHop(number, address, rtts, sent))
	}
	return hops
}
