// Package guac speaks the Guacamole protocol to guacd so the browser can
// render RDP sessions. guacd only ever connects to a one-shot loopback port
// that the Panel bridges to the host's RDP service over the Agent tunnel; it
// is never pointed at an address supplied by the browser.
package guac

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

var (
	ErrProtocol    = errors.New("malformed Guacamole instruction")
	ErrUnavailable = errors.New("guacd is unavailable")
)

// maxInstruction bounds a single instruction; image blobs are streamed in
// chunks far below this.
const maxInstruction = 4 << 20

// Encode formats one instruction. Lengths count Unicode code points.
func Encode(opcode string, args ...string) string {
	var b strings.Builder
	write := func(value string) {
		b.WriteString(strconv.Itoa(utf8.RuneCountInString(value)))
		b.WriteByte('.')
		b.WriteString(value)
	}
	write(opcode)
	for _, arg := range args {
		b.WriteByte(',')
		write(arg)
	}
	b.WriteByte(';')
	return b.String()
}

// Instruction is a decoded instruction plus its exact wire form.
type Instruction struct {
	Opcode string
	Args   []string
	Raw    string
}

// Scan returns the length of the complete instructions at the start of data
// (0 when the first one is still incomplete).
func Scan(data []byte) (int, error) {
	end := 0
	position := 0
	for position < len(data) {
		next, done, err := scanElement(data, position)
		if err != nil {
			return 0, err
		}
		if next < 0 {
			return end, nil
		}
		position = next
		if done {
			end = position
		}
	}
	return end, nil
}

// scanElement reads "<len>.<value>" and its terminator starting at position.
// It returns -1 when more data is needed, and whether the terminator was ';'.
func scanElement(data []byte, position int) (int, bool, error) {
	dot := position
	for dot < len(data) && data[dot] >= '0' && data[dot] <= '9' {
		dot++
		if dot-position > 9 {
			return 0, false, ErrProtocol
		}
	}
	if dot == len(data) {
		return -1, false, nil
	}
	if dot == position || data[dot] != '.' {
		return 0, false, ErrProtocol
	}
	length, _ := strconv.Atoi(string(data[position:dot]))
	cursor := dot + 1
	for i := 0; i < length; i++ {
		if cursor >= len(data) {
			return -1, false, nil
		}
		if !utf8.FullRune(data[cursor:]) {
			return -1, false, nil
		}
		_, size := utf8.DecodeRune(data[cursor:])
		cursor += size
	}
	if cursor >= len(data) {
		return -1, false, nil
	}
	switch data[cursor] {
	case ',':
		return cursor + 1, false, nil
	case ';':
		return cursor + 1, true, nil
	}
	return 0, false, ErrProtocol
}

// Parse decodes every instruction in text, which must hold only whole ones.
func Parse(text string) ([]Instruction, error) {
	var out []Instruction
	data := []byte(text)
	for len(data) > 0 {
		one, length, err := parseOne(data)
		if err != nil {
			return nil, err
		}
		out = append(out, one)
		data = data[length:]
	}
	return out, nil
}

func parseOne(data []byte) (Instruction, int, error) {
	var elements []string
	position := 0
	for {
		dot := bytes.IndexByte(data[position:], '.')
		if dot < 0 {
			return Instruction{}, 0, ErrProtocol
		}
		length, err := strconv.Atoi(string(data[position : position+dot]))
		if err != nil || length < 0 || length > 16<<20 {
			return Instruction{}, 0, ErrProtocol
		}
		cursor := position + dot + 1
		start := cursor
		for i := 0; i < length; i++ {
			if cursor >= len(data) {
				return Instruction{}, 0, ErrProtocol
			}
			_, size := utf8.DecodeRune(data[cursor:])
			cursor += size
		}
		if cursor >= len(data) {
			return Instruction{}, 0, ErrProtocol
		}
		elements = append(elements, string(data[start:cursor]))
		position = cursor + 1
		if data[cursor] == ';' {
			return Instruction{Opcode: elements[0], Args: elements[1:], Raw: string(data[:position])}, position, nil
		}
		if data[cursor] != ',' {
			return Instruction{}, 0, ErrProtocol
		}
	}
}

// Reader yields guacd output as whole instructions.
type Reader struct {
	r       *bufio.Reader
	buffer  []byte
	scratch []byte
}

func NewReader(r io.Reader) *Reader {
	return &Reader{r: bufio.NewReaderSize(r, 64<<10), scratch: make([]byte, 64<<10)}
}

// ReadChunk returns one or more complete instructions, never a partial one.
func (r *Reader) ReadChunk() (string, error) {
	if len(r.scratch) == 0 {
		r.scratch = make([]byte, 64<<10)
	}
	for {
		if end, err := Scan(r.buffer); err != nil {
			return "", err
		} else if end > 0 {
			chunk := string(r.buffer[:end])
			r.buffer = append(r.buffer[:0], r.buffer[end:]...)
			return chunk, nil
		}
		if len(r.buffer) > maxInstruction {
			return "", ErrProtocol
		}
		n, err := r.r.Read(r.scratch)
		r.buffer = append(r.buffer, r.scratch[:n]...)
		if err != nil {
			if n > 0 {
				continue
			}
			return "", err
		}
	}
}

// ReadInstruction returns the next single instruction.
func (r *Reader) ReadInstruction() (Instruction, error) {
	for {
		if len(r.buffer) > 0 {
			if end, err := Scan(r.buffer); err != nil {
				return Instruction{}, err
			} else if end > 0 {
				one, length, err := parseOne(r.buffer)
				if err != nil {
					return Instruction{}, err
				}
				r.buffer = append(r.buffer[:0], r.buffer[length:]...)
				return one, nil
			}
		}
		if len(r.buffer) > maxInstruction {
			return Instruction{}, ErrProtocol
		}
		scratch := make([]byte, 16<<10)
		n, err := r.r.Read(scratch)
		r.buffer = append(r.buffer, scratch[:n]...)
		if err != nil && n == 0 {
			return Instruction{}, err
		}
	}
}

// RDPSettings are the connection parameters for one RDP session.
type RDPSettings struct {
	Hostname, Port                string
	Username, Password, Domain    string
	Security                      string // any, nla, tls, rdp
	Width, Height, DPI            int
	Timezone                      string
	DisableWallpaper, EnableAudio bool
	// Quality: "fast" (16-bit colour, no visual effects), "balanced"
	// (24-bit, no visual effects; the default), "best" (32-bit with effects),
	// or "ultra" (32-bit, lossless frames, full visual quality for 2K/4K).
	Quality string
}

func (s RDPSettings) values() map[string]string {
	security := s.Security
	switch security {
	case "nla", "tls", "rdp", "vmconnect", "nla-ext":
	default:
		security = "any"
	}
	values := map[string]string{
		"hostname": s.Hostname, "port": s.Port,
		"username": s.Username, "password": s.Password, "domain": s.Domain,
		"security": security, "ignore-cert": "true",
		"width": strconv.Itoa(s.Width), "height": strconv.Itoa(s.Height), "dpi": strconv.Itoa(s.DPI),
		"resize-method": "display-update", "color-depth": "24",
		"enable-font-smoothing": "true", "disable-glyph-caching": "false",
		"enable-wallpaper": strconv.FormatBool(!s.DisableWallpaper),
		"disable-audio":    strconv.FormatBool(!s.EnableAudio),
		// The bridge never exposes the Panel's filesystem or printers.
		"enable-drive": "false", "enable-printing": "false", "create-drive-path": "false",
	}
	if s.Timezone != "" {
		values["timezone"] = s.Timezone
	}
	// Window animations, themes, full-window drag and composition make the
	// host repaint large areas for every move; turning them off is what
	// makes a remote desktop feel immediate over an Agent tunnel.
	effects := s.Quality == "best" || s.Quality == "ultra"
	for _, key := range []string{"enable-theming", "enable-full-window-drag", "enable-desktop-composition", "enable-menu-animations"} {
		values[key] = strconv.FormatBool(effects)
	}
	switch s.Quality {
	case "fast":
		values["color-depth"] = "16"
		values["enable-font-smoothing"] = "false"
	case "best":
		values["color-depth"] = "32"
	case "ultra":
		values["color-depth"] = "32"
		values["force-lossless"] = "true"
	}
	return values
}

// Handshake selects RDP on a fresh guacd connection and connects it. It
// returns the guacd connection id from the "ready" instruction.
func Handshake(conn net.Conn, reader *Reader, settings RDPSettings) (string, error) {
	if settings.Width <= 0 {
		settings.Width = 1280
	}
	if settings.Height <= 0 {
		settings.Height = 720
	}
	if settings.DPI <= 0 {
		settings.DPI = 96
	}
	_ = conn.SetDeadline(time.Now().Add(20 * time.Second))
	defer conn.SetDeadline(time.Time{})
	if _, err := io.WriteString(conn, Encode("select", "rdp")); err != nil {
		return "", err
	}
	args, err := reader.ReadInstruction()
	if err != nil {
		return "", err
	}
	if args.Opcode == "error" {
		return "", fmt.Errorf("%w: %s", ErrUnavailable, strings.Join(args.Args, " "))
	}
	if args.Opcode != "args" {
		return "", fmt.Errorf("%w: expected args, got %q", ErrProtocol, args.Opcode)
	}
	audio := Encode("audio")
	if settings.EnableAudio {
		audio = Encode("audio", "audio/L16;rate=44100,channels=2", "audio/L16")
	}
	handshake := Encode("size", strconv.Itoa(settings.Width), strconv.Itoa(settings.Height), strconv.Itoa(settings.DPI)) +
		audio + Encode("video") + Encode("image", "image/png", "image/jpeg", "image/webp")
	if settings.Timezone != "" {
		handshake += Encode("timezone", settings.Timezone)
	}
	values := settings.values()
	connect := make([]string, len(args.Args))
	for i, name := range args.Args {
		if strings.HasPrefix(name, "VERSION_") {
			// Echo the protocol version guacd offered; this client speaks it.
			connect[i] = name
			continue
		}
		connect[i] = values[name]
	}
	handshake += Encode("connect", connect...)
	if _, err := io.WriteString(conn, handshake); err != nil {
		return "", err
	}
	for {
		next, err := reader.ReadInstruction()
		if err != nil {
			return "", err
		}
		switch next.Opcode {
		case "ready":
			if len(next.Args) > 0 {
				return next.Args[0], nil
			}
			return "", nil
		case "error":
			return "", fmt.Errorf("RDP connection refused: %s", strings.Join(next.Args, " "))
		}
	}
}

// Probe reports whether guacd at address answers with RDP support. Results
// are cached briefly so status polling stays cheap.
type Probe struct {
	Address string
	mu      sync.Mutex
	at      time.Time
	ok      bool
}

func (p *Probe) Available(ctx context.Context) bool {
	if p == nil || p.Address == "" {
		return false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if time.Since(p.at) < 30*time.Second {
		return p.ok
	}
	p.ok = p.check(ctx)
	p.at = time.Now()
	return p.ok
}

func (p *Probe) check(ctx context.Context) bool {
	dialer := net.Dialer{Timeout: 2 * time.Second}
	conn, err := dialer.DialContext(ctx, "tcp", p.Address)
	if err != nil {
		return false
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(3 * time.Second))
	if _, err = io.WriteString(conn, Encode("select", "rdp")); err != nil {
		return false
	}
	reply, err := NewReader(conn).ReadInstruction()
	return err == nil && reply.Opcode == "args"
}
