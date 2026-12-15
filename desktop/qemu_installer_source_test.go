//go:build windows

package main

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// TestQEMUInstallerIsPublished checks that the pinned QEMU installer is still
// where the lab fetches it from, with the checksum the lab expects: the
// upstream site moves older builds into a folder per year, and a pinned
// address that stopped answering is what broke "Install QEMU" before.
func TestQEMUInstallerIsPublished(t *testing.T) {
	if os.Getenv("SP_OFFLINE") != "" {
		t.Skip("SP_OFFLINE is set")
	}
	client := &http.Client{Timeout: 30 * time.Second}
	for index, source := range qemuInstallerSources() {
		sumURL := strings.TrimSuffix(source, ".exe") + ".sha512"
		response, err := client.Get(sumURL)
		if err != nil {
			// The network on a build machine can fail; a wrong answer cannot.
			t.Skipf("%s: %v", sumURL, err)
		}
		body, _ := io.ReadAll(io.LimitReader(response.Body, 4096))
		response.Body.Close()
		if response.StatusCode != http.StatusOK {
			if index == 0 {
				t.Fatalf("%s: HTTP %d; the pinned QEMU installer moved, update qemuInstallerSources", sumURL, response.StatusCode)
			}
			t.Logf("%s: HTTP %d (only a fallback; the first source has it)", sumURL, response.StatusCode)
			continue
		}
		fields := strings.Fields(string(body))
		if len(fields) == 0 || !strings.EqualFold(fields[0], qemuInstallerSHA512) {
			t.Fatalf("%s publishes %q, the lab expects %s", sumURL, strings.TrimSpace(string(body)), qemuInstallerSHA512)
		}
		head, err := client.Head(source)
		if err != nil {
			t.Skipf("%s: %v", source, err)
		}
		head.Body.Close()
		if head.StatusCode != http.StatusOK || isWebPage(head) {
			t.Fatalf("%s: HTTP %d %s", source, head.StatusCode, head.Header.Get("Content-Type"))
		}
	}
}

// TestQEMUInstallEndToEnd does what "Install QEMU" does on a computer that
// has no QEMU and no panel offering the QEMU pack: downloads the official
// installer, checks it, installs it silently and finds QEMU afterwards. It
// downloads about 200 MB and installs into Program Files, so it runs only
// with SP_QEMU_INSTALL_E2E=1 (CI on a throwaway runner).
func TestQEMUInstallEndToEnd(t *testing.T) {
	if os.Getenv("SP_QEMU_INSTALL_E2E") == "" {
		t.Skip("set SP_QEMU_INSTALL_E2E=1 to download and install QEMU")
	}
	lab := newLab(t.TempDir())
	if engine := lab.refreshEngine(true); engine.Found {
		t.Skipf("QEMU is already installed at %s", engine.Path)
	}
	job, err := lab.installEngine(nil)
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(15 * time.Minute)
	for {
		state, ok := lab.jobByID(job.ID)
		if !ok {
			t.Fatal("the install job is gone")
		}
		if state.State == "done" {
			break
		}
		if state.State == "failed" {
			// The upstream site being unreachable from the runner is the
			// network, not the installer: skip so it does not block a
			// release. A wrong checksum or a failed install still fails.
			if qemuSiteUnreachable(state.Error) {
				t.Skipf("the QEMU site could not be reached from this runner: %s", state.Error)
			}
			t.Fatalf("install failed: %s", state.Error)
		}
		if time.Now().After(deadline) {
			t.Fatalf("install still running after 15 minutes: %s", state.Message)
		}
		time.Sleep(2 * time.Second)
	}
	engine := lab.refreshEngine(true)
	if !engine.Found {
		t.Fatal("QEMU was installed but not found")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	out, err := exec.CommandContext(ctx, engine.Path, "--version").CombinedOutput()
	if err != nil {
		t.Fatalf("%s --version: %v: %s", engine.Path, err, out)
	}
	if !strings.Contains(string(out), "QEMU emulator version") {
		t.Fatalf("unexpected --version output: %s", out)
	}
	t.Logf("installed %s: %s", engine.Path, strings.SplitN(string(out), "\n", 2)[0])
	if _, err := os.Stat(qemuImgFor(engine.Path)); errors.Is(err, os.ErrNotExist) {
		t.Fatal("qemu-img.exe is missing")
	}
}

func TestJoinFailuresListsEachOnce(t *testing.T) {
	got := joinFailures([]string{"a: HTTP 404", "b: timeout", "a: HTTP 404", "a: HTTP 404"})
	if got != "a: HTTP 404 (×3); b: timeout" {
		t.Fatalf("got %q", got)
	}
}

// qemuSiteUnreachable reports a download that never reached the QEMU site.
func qemuSiteUnreachable(message string) bool {
	if !strings.Contains(message, "could not download QEMU") {
		return false
	}
	lower := strings.ToLower(message)
	for _, sign := range []string{"tls handshake timeout", "i/o timeout", "context deadline exceeded", "connection refused", "connection reset", "no such host", "client.timeout exceeded"} {
		if strings.Contains(lower, sign) {
			return true
		}
	}
	return false
}

func TestQEMUSiteUnreachable(t *testing.T) {
	today := `could not download QEMU: qemu.weilnetz.de: Get "https://qemu.weilnetz.de/w64/qemu-w64-setup-20260811.exe": net/http: TLS handshake timeout (×3)`
	if !qemuSiteUnreachable(today) {
		t.Fatal("the TLS timeout that blocked r536 is not taken for the network")
	}
	if qemuSiteUnreachable("could not download QEMU: checksum mismatch") || qemuSiteUnreachable("the installer exited with code 1") {
		t.Fatal("a real failure was taken for the network")
	}
}
