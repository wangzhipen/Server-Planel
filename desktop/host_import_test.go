//go:build windows

package main

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"unicode/utf16"
)

func TestParseSSHConfigSkipsWildcardsAndKeepsPorts(t *testing.T) {
	hosts := parseSSHConfig(`
Host *
  User root
Host web1 web1.alias
  HostName 10.0.0.5
  Port 2222
  IdentityFile ~/.ssh/secret
Host db # comment
  Port=bad
Match host foo
  Port 9999
Host !nope *.lan
`)
	if len(hosts) != 2 {
		t.Fatalf("hosts %+v", hosts)
	}
	if hosts[0] != (importedHost{Name: "web1", Address: "10.0.0.5", Port: 2222}) {
		t.Fatalf("web1 %+v", hosts[0])
	}
	if hosts[1].Name != "db" || hosts[1].Address != "db" || hosts[1].Port != 0 {
		t.Fatalf("db %+v (an unreadable port is left empty; the dialog uses 22)", hosts[1])
	}
}

func TestPuttyHostKeepsOnlySSHSessions(t *testing.T) {
	if host, ok := puttyHost("My%20Server", "root@1.2.3.4", "ssh", 2200); !ok || host.Name != "My Server" || host.Address != "1.2.3.4" || host.Port != 2200 {
		t.Fatalf("ssh session: %+v %v", host, ok)
	}
	for _, item := range []struct{ name, address, protocol string }{
		{"Default%20Settings", "x", "ssh"},
		{"serial", "COM1", "serial"},
		{"empty", "", "ssh"},
	} {
		if host, ok := puttyHost(item.name, item.address, item.protocol, 22); ok {
			t.Errorf("%s imported as %+v", item.name, host)
		}
	}
	if host, _ := puttyHost("p", "h", "", 70000); host.Port != 22 {
		t.Fatalf("out-of-range port: %+v", host)
	}
}

func utf16File(text string) []byte {
	var buffer bytes.Buffer
	buffer.Write([]byte{0xFF, 0xFE})
	for _, unit := range utf16.Encode([]rune(text)) {
		_ = binary.Write(&buffer, binary.LittleEndian, unit)
	}
	return buffer.Bytes()
}

const sampleXsh = "[SessionInfo]\r\nVersion=7.0\r\n[CONNECTION]\r\nHost=192.168.1.20\r\nPort=2022\r\nProtocol=SSH\r\n[CONNECTION:AUTHENTICATION]\r\nUserName=root\r\nPassword=secret\r\n"

func TestParseXshReadsUTF16AndIgnoresCredentials(t *testing.T) {
	host, ok := parseXsh(utf16File(sampleXsh), "prod-db.xsh", "Prod")
	if !ok || host != (importedHost{Name: "prod-db", Address: "192.168.1.20", Port: 2022, Group: "Prod"}) {
		t.Fatalf("%+v %v", host, ok)
	}
	if encoded, _ := json.Marshal(host); strings.Contains(string(encoded), "secret") || strings.Contains(string(encoded), "root") {
		t.Fatalf("credentials leaked: %s", encoded)
	}
	if _, ok := parseXsh([]byte("[CONNECTION]\nHost=h\nProtocol=TELNET\n"), "t.xsh", ""); ok {
		t.Fatal("telnet session imported")
	}
	if _, ok := parseXsh([]byte("not an ini file"), "x.xsh", ""); ok {
		t.Fatal("file without a host imported")
	}
}

func xtsArchive(t *testing.T, files map[string][]byte) []byte {
	var buffer bytes.Buffer
	writer := zip.NewWriter(&buffer)
	for name, data := range files {
		entry, err := writer.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		entry.Write(data)
	}
	writer.Close()
	return buffer.Bytes()
}

func TestParseXtsKeepsFolders(t *testing.T) {
	hosts, err := parseXts(xtsArchive(t, map[string][]byte{
		"Xshell/Sessions/Prod/web.xsh": utf16File(sampleXsh),
		"readme.txt":                   []byte("ignored"),
	}))
	if err != nil || len(hosts) != 1 || hosts[0].Group != "Xshell/Sessions/Prod" || hosts[0].Name != "web" {
		t.Fatalf("%+v %v", hosts, err)
	}
	if _, err := parseXts([]byte("PK but not a zip")); err == nil {
		t.Fatal("a broken export was read")
	}
}

func TestHostImportRouteAsksEveryTimeAndRejectsBadInput(t *testing.T) {
	gateway, client, _ := gatewayFixture(t, http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	asked := 0
	gateway.allow = func(capability, detail string) bool { asked++; return capability == "import" && detail == "xts" }
	post := func(query string, body []byte) (int, map[string]any) {
		response, err := client.Post(gateway.origin+"/__local/import?"+query, "application/octet-stream", bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		var out map[string]any
		_ = json.NewDecoder(response.Body).Decode(&out)
		return response.StatusCode, out
	}
	if status, out := post("source=xts", xtsArchive(t, map[string][]byte{"a.xsh": utf16File(sampleXsh)})); status != 200 || len(out["hosts"].([]any)) != 1 {
		t.Fatalf("export: %d %v", status, out)
	}
	if status, out := post("source=xts", []byte("hello")); status != http.StatusUnprocessableEntity || out["error"] == nil {
		t.Fatalf("junk: %d %v", status, out)
	}
	if status, _ := post("source=xts", bytes.Repeat([]byte("x"), maxImportFile+10)); status != http.StatusUnprocessableEntity {
		t.Fatalf("oversized: %d", status)
	}
	if status, _ := post("source=other", nil); status != http.StatusForbidden {
		t.Fatalf("refused source: %d", status)
	}
	if asked != 4 {
		t.Fatalf("asked %d times, want every time", asked)
	}
	gateway.allow = func(string, string) bool { return true }
	if status, _ := post("source=other", nil); status != http.StatusBadRequest {
		t.Fatalf("unknown source: %d", status)
	}
}
