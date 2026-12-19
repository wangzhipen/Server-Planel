package guac

import (
	"context"
	"net"
	"strings"
	"testing"
)

func TestEncodeCountsCodePoints(t *testing.T) {
	if got := Encode("name", "远程桌面"); got != "4.name,4.远程桌面;" {
		t.Fatalf("got %q", got)
	}
	if got := Encode("", "ping", "1"); got != "0.,4.ping,1.1;" {
		t.Fatalf("internal got %q", got)
	}
}

func TestScanStopsAtIncompleteInstruction(t *testing.T) {
	whole := Encode("sync", "123") + Encode("name", "桌面")
	partial := whole + "4.size,1.0,"
	if end, err := Scan([]byte(partial)); err != nil || end != len(whole) {
		t.Fatalf("end=%d want %d err=%v", end, len(whole), err)
	}
	// A multibyte value split mid-rune is incomplete, not malformed.
	cut := []byte(Encode("name", "桌面"))
	if end, err := Scan(cut[:len(cut)-3]); err != nil || end != 0 {
		t.Fatalf("split rune end=%d err=%v", end, err)
	}
	if _, err := Scan([]byte("x.sync;")); err == nil {
		t.Fatal("garbage length must be rejected")
	}
	items, err := Parse(whole)
	if err != nil || len(items) != 2 || items[1].Args[0] != "桌面" || items[0].Raw != "4.sync,3.123;" {
		t.Fatalf("parse %+v %v", items, err)
	}
}

func TestHandshakeFillsArgsInGuacdOrder(t *testing.T) {
	server, client := net.Pipe()
	defer client.Close()
	received := make(chan []Instruction, 1)
	go func() {
		defer server.Close()
		reader := NewReader(server)
		first, _ := reader.ReadInstruction()
		if first.Opcode != "select" || first.Args[0] != "rdp" {
			return
		}
		server.Write([]byte(Encode("args", "VERSION_1_5_0", "hostname", "port", "username", "password", "security", "enable-drive", "unknown-arg")))
		var got []Instruction
		for {
			item, err := reader.ReadInstruction()
			if err != nil {
				return
			}
			got = append(got, item)
			if item.Opcode == "connect" {
				break
			}
		}
		received <- got
		server.Write([]byte(Encode("ready", "$abc")))
	}()
	id, err := Handshake(client, NewReader(client), RDPSettings{Hostname: "127.0.0.1", Port: "40000", Username: "alice", Password: "p,w;", Width: 1600, Height: 900})
	if err != nil || id != "$abc" {
		t.Fatalf("id=%q err=%v", id, err)
	}
	got := <-received
	if got[0].Opcode != "size" || strings.Join(got[0].Args, "x") != "1600x900x96" {
		t.Fatalf("size %+v", got[0])
	}
	connect := got[len(got)-1].Args
	want := []string{"VERSION_1_5_0", "127.0.0.1", "40000", "alice", "p,w;", "any", "false", ""}
	if strings.Join(connect, "|") != strings.Join(want, "|") {
		t.Fatalf("connect args %q", connect)
	}
}

func TestProbeWithoutGuacd(t *testing.T) {
	listener, _ := net.Listen("tcp", "127.0.0.1:0")
	address := listener.Addr().String()
	listener.Close()
	if (&Probe{Address: address}).Available(context.Background()) {
		t.Fatal("closed port must not be reported available")
	}
}

func TestRDPSettingsUltraEnablesLossless32Bit(t *testing.T) {
	values := (RDPSettings{Width: 3840, Height: 2160, DPI: 192, Quality: "ultra"}).values()
	if values["color-depth"] != "32" || values["force-lossless"] != "true" || values["enable-font-smoothing"] != "true" {
		t.Fatalf("ultra preset missing expected lossless 32-bit settings: %+v", values)
	}
}

func TestHandshakeAdvertisesAudioL16WhenEnabled(t *testing.T) {
	server, client := net.Pipe()
	defer client.Close()
	received := make(chan []Instruction, 1)
	go func() {
		defer server.Close()
		reader := NewReader(server)
		_, _ = reader.ReadInstruction()
		_, _ = server.Write([]byte(Encode("args", "VERSION_1_5_0", "hostname", "port", "disable-audio")))
		var got []Instruction
		for {
			item, err := reader.ReadInstruction()
			if err != nil {
				return
			}
			got = append(got, item)
			if item.Opcode == "connect" {
				break
			}
		}
		received <- got
		_, _ = server.Write([]byte(Encode("ready", "$audio")))
	}()
	id, err := Handshake(client, NewReader(client), RDPSettings{Hostname: "127.0.0.1", Port: "3389", EnableAudio: true})
	if err != nil || id != "$audio" {
		t.Fatalf("id=%q err=%v", id, err)
	}
	got := <-received
	if len(got) < 2 || got[1].Opcode != "audio" || len(got[1].Args) == 0 || !strings.HasPrefix(got[1].Args[0], "audio/L16") {
		t.Fatalf("expected audio/L16 advertisement, got %+v", got)
	}
	connect := got[len(got)-1].Args
	if connect[len(connect)-1] != "false" {
		t.Fatalf("expected disable-audio=false when EnableAudio=true, got %+v", connect)
	}
}
