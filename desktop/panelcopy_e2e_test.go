//go:build windows

package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestCopyDrillEndToEnd restores a real PostgreSQL dump in a real throwaway
// machine, and a spoilt one, and checks that no machine is left. Runs with
// SP_COPY_E2E set to a Rocky 9 cloud image on the same drive as
// SP_LAB_E2E_DIR (default D:\sp-copy-e2e).
func TestCopyDrillEndToEnd(t *testing.T) {
	source := os.Getenv("SP_COPY_E2E")
	if source == "" {
		t.Skip("set SP_COPY_E2E to a Rocky 9 image to run a real machine")
	}
	dir := os.Getenv("SP_LAB_E2E_DIR")
	if dir == "" {
		dir = `D:\sp-copy-e2e`
	}
	lab := newLab(dir)
	lab.watching.Store(true)
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	if engine := lab.refreshEngine(true); !engine.Found {
		t.Skip("QEMU is not installed")
	}
	image, _ := labImageByID(copyDrillImage)
	if err := os.MkdirAll(filepath.Dir(lab.imagePath(image)), 0o700); err != nil {
		t.Fatal(err)
	}
	_ = os.Remove(lab.imagePath(image))
	if err := os.Link(source, lab.imagePath(image)); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 55*time.Minute)
	defer cancel()

	// A dump made by the same database version.
	job, vm, err := lab.create(labCreateRequest{Name: "copy-source", ImageID: copyDrillImage, Username: "drill", CPUs: 2, MemoryMB: 2048, DiskGB: 20, Start: true, drill: "copy-source"}, Panel{})
	if err != nil {
		t.Fatal(err)
	}
	defer lab.removeDrill(vm.ID)
	for {
		state, _ := lab.jobByID(job.ID)
		if state.State == "done" {
			break
		}
		if state.State != "running" {
			t.Fatal(state.Error)
		}
		time.Sleep(2 * time.Second)
	}
	vm, _ = lab.machine(vm.ID)
	if output, err := lab.runSSH(ctx, vm, copyDrillPrepare, 20*time.Minute); err != nil {
		t.Fatal(output, err)
	}
	setup := `cd / && echo "create table users(id int, name text); insert into users values (1,'it''s me'); create table big as select g as id, md5(g::text) as v from generate_series(1,300000) g; create index on big(v)" | sudo -u postgres psql -q -d drill && sudo -u postgres pg_dump -Fc drill`
	var dump bytes.Buffer
	if err := lab.sshStream(ctx, vm, setup, strings.NewReader(""), &dump); err != nil || dump.Len() < 1<<20 {
		t.Fatal(dump.Len(), err)
	}
	if err := lab.removeDrill(vm.ID); err != nil {
		t.Fatal(err)
	}

	code := newRecoveryCode()
	file := filepath.Join(t.TempDir(), "x.enc")
	for name, want := range map[string]bool{"good": true, "spoilt": false} {
		data := append([]byte{}, dump.Bytes()...)
		if !want {
			for index := len(data) / 2; index < len(data)/2+4096; index++ {
				data[index] = 0
			}
		}
		if err := os.WriteFile(file, sealCopy(t, testBundle(t, data, false), code), 0o600); err != nil {
			t.Fatal(err)
		}
		started := time.Now()
		result, err := lab.drillCopy(ctx, Panel{ID: "p"}, file, code)
		t.Logf("%s: %+v %v in %s", name, result, err, time.Since(started).Round(time.Second))
		if err != nil || result.OK != want || (want && result.Tables != 2) || (!want && result.Message == "") {
			t.Errorf("%s: %+v %v", name, result, err)
		}
		if left := lab.machines(); len(left) != 0 {
			t.Errorf("machines left: %+v", left)
		}
	}
}
