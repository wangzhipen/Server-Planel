//go:build windows

package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/scrypt"
)

func testBundle(t *testing.T, dump []byte, spoil bool) []byte {
	t.Helper()
	var out bytes.Buffer
	compressed := gzip.NewWriter(&out)
	archive := tar.NewWriter(compressed)
	files := []struct {
		name string
		data []byte
	}{{"database.dump", dump}, {"etc/server-panel.env", []byte("A=1\nPANEL_CREDENTIAL_ENCRYPTION_KEY=k\n")}}
	sums := ""
	for _, file := range files {
		sum := sha256.Sum256(file.data)
		sums += fmt.Sprintf("%x  ./%s\n", sum, file.name)
	}
	if spoil {
		sums = strings.Replace(sums, "0", "1", 1) + strings.Repeat("0", 64) + "  ./missing\n"
	}
	files = append(files, struct {
		name string
		data []byte
	}{"SHA256SUMS", []byte(sums)})
	for _, file := range files {
		_ = archive.WriteHeader(&tar.Header{Name: "./" + file.name, Mode: 0o600, Size: int64(len(file.data))})
		_, _ = archive.Write(file.data)
	}
	_ = archive.Close()
	_ = compressed.Close()
	return out.Bytes()
}

// sealCopy encrypts as internal/panelbackup/crypt.go does.
func sealCopy(t *testing.T, plain []byte, code string) []byte {
	t.Helper()
	header := make([]byte, 24)
	_, _ = rand.Read(header)
	key, err := scrypt.Key([]byte(code), header[:16], 1<<15, 8, 1, 32)
	if err != nil {
		t.Fatal(err)
	}
	block, _ := aes.NewCipher(key)
	aead, _ := cipher.NewGCM(block)
	out := append(append([]byte{}, copyMagic...), header...)
	for counter := uint32(0); ; counter++ {
		n := min(len(plain), copyChunk)
		value := counter
		if n == len(plain) {
			value |= copyLastFlag
		}
		nonce := append([]byte{}, header[16:]...)
		nonce = binary.BigEndian.AppendUint32(nonce, value)
		sealed := aead.Seal(nil, nonce, plain[:n], nil)
		out = append(binary.BigEndian.AppendUint32(out, uint32(len(sealed))), sealed...)
		if plain = plain[n:]; len(plain) == 0 {
			return out
		}
	}
}

func TestCopiesAreOpenedAndChecked(t *testing.T) {
	dump := make([]byte, 3*copyChunk)
	_, _ = rand.Read(dump)
	code := newRecoveryCode()
	bundle := testBundle(t, dump, false)
	sealed := sealCopy(t, bundle, code)
	file := filepath.Join(t.TempDir(), "x.enc")
	try := func(data []byte, code string) (string, error) {
		if err := os.WriteFile(file, data, 0o600); err != nil {
			t.Fatal(err)
		}
		return verifyCopy(file, code)
	}
	want := sha256.Sum256(bundle)
	if sum, err := try(sealed, code); err != nil || sum != hex.EncodeToString(want[:]) {
		t.Fatal(sum, err)
	}
	flipped := append([]byte{}, sealed...)
	flipped[len(flipped)/2] ^= 1
	for name, bad := range map[string][]byte{"cut": sealed[:len(sealed)-5], "cut at a chunk": sealed[:30+4+copyChunk+16], "flipped": flipped, "longer": append(append([]byte{}, sealed...), 1), "empty": nil, "checksums": sealCopy(t, testBundle(t, dump, true), code), "no dump": sealCopy(t, []byte("hello"), code)} {
		if _, err := try(bad, code); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
	if _, err := try(sealed, newRecoveryCode()); err == nil {
		t.Error("another code opened it")
	}
}

func TestRecoveryCodesMatchThePanelsFormat(t *testing.T) {
	seen := map[string]bool{}
	for range 200 {
		code := newRecoveryCode()
		if len(code) != 29 || strings.ContainsAny(code, "ILOU") || strings.Count(code, "-") != 4 || seen[code] {
			t.Fatal(code)
		}
		seen[code] = true
	}
}

// fakeCopyPanel is a panel with bundles and one enrolled computer.
type fakeCopyPanel struct {
	t       *testing.T
	names   []string
	bundles map[string][]byte
	enrol   string // code hash
	signed  bool
	reports []map[string]any
	serve   []byte // what a download answers instead
}

func (p *fakeCopyPanel) ServeHTTP(writer http.ResponseWriter, request *http.Request) {
	if !p.signed {
		writer.WriteHeader(http.StatusUnauthorized)
		return
	}
	var in map[string]any
	_ = json.NewDecoder(request.Body).Decode(&in)
	switch request.Method + " " + request.URL.Path {
	case "GET " + copiesAPI:
		list := []copyBundle{}
		for _, name := range p.names {
			sum := sha256.Sum256(p.bundles[name])
			list = append(list, copyBundle{Name: name, Size: int64(len(p.bundles[name])), SHA256: hex.EncodeToString(sum[:])})
		}
		_ = json.NewEncoder(writer).Encode(map[string]any{"bundles": list})
	case "POST " + copiesAPI + "/copies/download":
		code, _ := in["code"].(string)
		if copyCodeHash(code) != p.enrol {
			writer.WriteHeader(http.StatusNotFound)
			return
		}
		if p.serve != nil {
			_, _ = writer.Write(p.serve)
			return
		}
		_, _ = writer.Write(sealCopy(p.t, p.bundles[in["name"].(string)], code))
	case "POST " + copiesAPI + "/copies":
		if p.enrol == "" {
			writer.WriteHeader(http.StatusNotFound)
			return
		}
		p.reports = append(p.reports, in)
		_, _ = io.WriteString(writer, `{"success":true}`)
	default:
		p.t.Errorf("%s %s", request.Method, request.URL.Path)
	}
}

func TestCopiesAreFetchedKeptAndReported(t *testing.T) {
	panel := &fakeCopyPanel{t: t, bundles: map[string][]byte{}, signed: true}
	add := func(stamp string) string {
		name := "panel-backup-" + stamp + "T030000Z.tar.gz"
		panel.names = append(panel.names, name)
		panel.bundles[name] = testBundle(t, []byte("dump "+stamp), false)
		return name
	}
	gateway, client, _ := gatewayFixture(t, panel)
	previous := thePanelCopies
	t.Cleanup(func() { thePanelCopies = previous })
	copies := newPanelCopies()
	thePanelCopies = copies
	now := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	copies.now = func() time.Time { return now }
	folder := t.TempDir()
	copies.pick = func(string) string { return folder }
	allow := map[string]bool{}
	gateway.allow = func(capability, detail string) bool { return allow[capability] }
	post := func(body string) (int, map[string]any) {
		response, err := client.Post(gateway.origin+"/__local/panel-copies", "application/json", strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		out := map[string]any{}
		_ = json.NewDecoder(response.Body).Decode(&out)
		return response.StatusCode, out
	}

	// Nothing happens without the native answer, nor with silly settings.
	if code, _ := post(`{"action":"prepare"}`); code != http.StatusForbidden {
		t.Fatal(code)
	}
	for _, body := range []string{`{"action":"prepare","keep":1,"maxGb":5}`, `{"action":"settings","keep":500,"maxGb":5}`, `{"action":"nothing"}`} {
		if code, _ := post(body); code != http.StatusBadRequest {
			t.Fatal(body, code)
		}
	}
	if code, _ := post(`{"action":"start"}`); code != http.StatusConflict {
		t.Fatal(code)
	}
	allow["panelCopy"] = true
	_, prepared := post(`{"action":"prepare","keep":3,"maxGb":1}`)
	panel.enrol, _ = prepared["codeHash"].(string)
	if copies.read("p-test").Enabled || copyCodeHash(prepared["code"].(string)) != panel.enrol {
		t.Fatalf("%+v", prepared)
	}
	raw, _ := os.ReadFile(copyStatePath("p-test"))
	if strings.Contains(string(raw), prepared["code"].(string)) {
		t.Fatal("the code is on the disk in the clear")
	}
	first := add("20261201")
	if code, _ := post(`{"action":"start"}`); code != http.StatusOK {
		t.Fatal(code)
	}
	copies.tend(gateway)
	state := copies.read("p-test")
	dir := state.folder("p-test")
	if state.Name != first || state.Problem != "" || len(panel.reports) != 1 || panel.reports[0]["kept"] != 1.0 || panel.reports[0]["sha256"] != state.SHA256 {
		t.Fatalf("%+v %+v", state, panel.reports)
	}

	// The same day nothing is fetched; the code is shown only when allowed.
	copies.drill = func(context.Context, Panel, string, string) (copyDrill, error) {
		return copyDrill{OK: true, Tables: 3}, nil
	}
	if got := state.due(now.Add(time.Hour), false); got != "drill" && got != "check" {
		t.Fatal(got)
	}
	if code, _ := post(`{"action":"reveal"}`); code != http.StatusForbidden {
		t.Fatal(code)
	}
	copies.runDrill(context.Background(), gateway.panel)
	_ = copies.report(context.Background(), gateway)
	_ = copies.report(context.Background(), gateway)
	if panel.reports[1]["drill"] == nil || panel.reports[2]["drill"] != nil {
		t.Fatalf("a drill is told once: %+v", panel.reports)
	}

	// The last three stay.
	for _, stamp := range []string{"20261202", "20261203", "20261204"} {
		add(stamp)
		now = now.Add(24 * time.Hour)
		copies.run(context.Background(), gateway)
	}
	if files := copyFiles(dir); len(files) != 3 || files[2].Name() != "panel-backup-20261202T030000Z.tar.gz.enc" {
		t.Fatalf("%d kept", len(files))
	}

	// A wrong or cut answer is not stored and the old copies stay.
	add("20261205")
	for _, bad := range [][]byte{[]byte("<html>"), sealCopy(t, testBundle(t, []byte("other"), false), prepared["code"].(string))} {
		panel.serve = bad
		copies.run(context.Background(), gateway)
		if state := copies.read("p-test"); state.Problem == "" || state.Name != "panel-backup-20261204T030000Z.tar.gz" || len(copyFiles(dir)) != 3 {
			t.Fatalf("%+v", state)
		}
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 3 {
		t.Fatal("a partial file was left")
	}
	panel.serve = nil
	if state := copies.read("p-test"); state.due(now.Add(10*time.Minute), false) != "" || state.due(now.Add(40*time.Minute), false) != "download" {
		t.Fatal("a failure is tried again after half an hour")
	}
	panel.signed = false
	copies.run(context.Background(), gateway)
	if state := copies.read("p-test"); state.Problem != "signed-out" || !state.Enabled {
		t.Fatalf("%+v", state)
	}
	panel.signed = true

	// A damaged newest copy is noticed and fetched again.
	copies.run(context.Background(), gateway)
	newest := filepath.Join(dir, copies.read("p-test").Name+".enc")
	if err := os.WriteFile(newest, []byte("damaged"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := copies.check("p-test"); err != nil {
		t.Fatal(err)
	}
	if state := copies.read("p-test"); len(state.Damaged) != 1 || state.Name != "" {
		t.Fatalf("%+v", state)
	}
	copies.run(context.Background(), gateway)
	if state := copies.read("p-test"); len(state.Damaged) != 0 || state.Name == "" {
		t.Fatalf("%+v", state)
	}

	// Locked: the page may not ask, the daily copy still goes on.
	appLocked.Store(true)
	add("20261206")
	copies.run(context.Background(), gateway)
	code, _ := post(`{"action":"run"}`)
	appLocked.Store(false)
	if code != http.StatusLocked || copies.read("p-test").Name != "panel-backup-20261206T030000Z.tar.gz" {
		t.Fatal(code, copies.read("p-test"))
	}

	// Removed on the panel: it stops by itself, the files stay.
	panel.enrol = ""
	add("20261207")
	copies.run(context.Background(), gateway)
	if state := copies.read("p-test"); state.Enabled || state.Problem != "removed" || len(copyFiles(dir)) != 3 {
		t.Fatalf("%+v", state)
	}
	// Turned on again it keeps its code, so the old files can be opened.
	if _, again := post(`{"action":"prepare"}`); again["code"] != prepared["code"] || again["id"] != prepared["id"] {
		t.Fatalf("%+v", again)
	}
}

func TestDrillResult(t *testing.T) {
	if tables, ok := readDrillResult("x\nDRILL tables=120 users=2\n"); !ok || tables != 120 {
		t.Fatal(tables, ok)
	}
	for _, bad := range []string{"", "DRILL tables= users=", "DRILL tables=0 users=0", "pg_restore: error: DRILL"} {
		if _, ok := readDrillResult(bad); ok {
			t.Errorf("%q passed", bad)
		}
	}
	if strings.Contains(copyDrillPrepare, "\t") || strings.Contains(copyDrillRestore, "\t") {
		t.Error("tabs in a script run over SSH")
	}
}
