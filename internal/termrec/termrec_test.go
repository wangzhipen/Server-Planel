package termrec

import (
	"bufio"
	"encoding/binary"
	"encoding/json"
	"os"
	"strings"
	"testing"
)

func frame(opcode byte, fin bool, payload []byte) []byte {
	head := []byte{opcode}
	if fin {
		head[0] |= 0x80
	}
	switch {
	case len(payload) < 126:
		head = append(head, byte(len(payload)))
	case len(payload) < 65536:
		head = append(head, 126, 0, 0)
		binary.BigEndian.PutUint16(head[2:], uint16(len(payload)))
	default:
		head = append(head, 127, 0, 0, 0, 0, 0, 0, 0, 0)
		binary.BigEndian.PutUint64(head[2:], uint64(len(payload)))
	}
	return append(head, payload...)
}

func TestRecorderKeepsTerminalOutput(t *testing.T) {
	store := &Store{Dir: t.TempDir()}
	recorder := store.Start(Meta{UserID: "u1", Username: "alice", HostID: "h1", HostName: "web01"})
	if recorder == nil {
		t.Fatal("recording did not start")
	}
	stream := []byte("HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\n\r\n")
	stream = append(stream, frame(0x1, true, []byte(`{"type":"opened","transport":"Agent"}`))...)
	stream = append(stream, frame(0x1, true, []byte(`{"type":"output","data":"$ ls\r\n"}`))...)
	stream = append(stream, frame(0x9, true, nil)...)
	large := `{"type":"data","payload":"` + strings.Repeat("x", 70000) + `"}`
	stream = append(stream, frame(0x1, false, []byte(large[:100]))...)
	stream = append(stream, frame(0x0, true, []byte(large[100:]))...)
	// Delivered in awkward pieces.
	for len(stream) > 0 {
		n := 7
		if n > len(stream) {
			n = len(stream)
		}
		recorder.ServerBytes(stream[:n])
		stream = stream[n:]
	}
	recorder.Close()
	items := store.List("h1", 10)
	if len(items) != 1 || items[0].Bytes != int64(len("$ ls\r\n")+70000) || items[0].EndedAt.IsZero() {
		t.Fatalf("items %+v", items)
	}
	_, path, err := store.Get(items[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	file, _ := os.Open(path)
	defer file.Close()
	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 1<<20), 1<<20)
	lines := []string{}
	for scanner.Scan() {
		lines = append(lines, scanner.Text())
	}
	if len(lines) != 3 || !strings.Contains(lines[0], `"version":2`) {
		t.Fatalf("lines %d %q", len(lines), lines[0])
	}
	var event []any
	if json.Unmarshal([]byte(lines[1]), &event) != nil || event[1] != "o" || event[2] != "$ ls\r\n" {
		t.Fatalf("event %v", event)
	}
}

func TestEmptySessionLeavesNothing(t *testing.T) {
	store := &Store{Dir: t.TempDir()}
	store.Start(Meta{HostID: "h1"}).Close()
	if items := store.List("", 0); len(items) != 0 {
		t.Fatalf("items %+v", items)
	}
	off := &Store{Dir: t.TempDir(), Enabled: func() bool { return false }}
	if off.Start(Meta{}) != nil {
		t.Fatal("recorded while disabled")
	}
}

func masked(payload []byte) []byte {
	key := []byte{1, 2, 3, 4}
	head := []byte{0x81, 0x80 | byte(len(payload))}
	head = append(head, key...)
	for index, value := range payload {
		head = append(head, value^key[index%4])
	}
	return head
}

func TestRecorderKeepsTerminalSize(t *testing.T) {
	store := &Store{Dir: t.TempDir()}
	recorder := store.Start(Meta{HostID: "h1"})
	recorder.ClientBytes(masked([]byte(`{"type":"resize","cols":200,"rows":50}`)))
	recorder.ServerBytes(append([]byte("HTTP/1.1 101 Switching Protocols\r\n\r\n"), frame(0x1, true, []byte(`{"type":"output","data":"a"}`))...))
	recorder.ClientBytes(masked([]byte(`{"type":"input","data":"secret"}`)))
	recorder.ClientBytes(masked([]byte(`{"type":"resize","cols":80,"rows":24}`)))
	recorder.ServerBytes(frame(0x1, true, []byte(`{"type":"output","data":"b"}`)))
	recorder.Close()
	_, path, err := store.Get(store.List("h1", 1)[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(path)
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	if len(lines) != 4 || !strings.Contains(lines[0], `"width":200`) || !strings.Contains(lines[0], `"height":50`) || !strings.Contains(lines[2], `"r","80x24"`) || strings.Contains(string(raw), "secret") {
		t.Fatalf("cast:\n%s", raw)
	}
}
