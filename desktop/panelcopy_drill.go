//go:build windows

package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// The restore drill of a stored copy: a throwaway machine of this computer's
// lab, a database of the panel's version installed in it, and the backup
// restored there as a new server would. The machine joins no panel and no
// lab network, and is deleted whatever happens.

const (
	copyDrillImage    = "rocky-9" // its repository has the panel's PostgreSQL version
	copyDrillMemoryMB = 2048
	copyDrillSpareMB  = 2048 // left to Windows
	copyDrillDiskMB   = 12 << 10
)

// copyDrillPrepare runs before the backup is there; failing is not a failed
// restore.
const copyDrillPrepare = `set -e
sudo dnf -y -q module enable postgresql:16 >/dev/null
sudo dnf -y -q install postgresql-server postgresql-contrib >/dev/null
sudo postgresql-setup --initdb >/dev/null
sudo systemctl start postgresql
sudo -u postgres createdb drill
echo PREPARED`

const copyDrillRestore = `set -e
cd /root
mkdir b
tar -C b --no-same-owner -xzf b.tar.gz
cd b
sha256sum --quiet -c SHA256SUMS
grep -q '^PANEL_CREDENTIAL_ENCRYPTION_KEY=.' etc/server-panel.env
install -o postgres -g postgres -m 600 database.dump /var/lib/pgsql/panel.dump
cd /
runuser -u postgres -- pg_restore --no-owner --no-privileges --exit-on-error -d drill /var/lib/pgsql/panel.dump
count() { runuser -u postgres -- psql -d drill -AtqX -v ON_ERROR_STOP=1 -c "$1"; }
tables=$(count "select count(*) from information_schema.tables where table_schema='public'")
users=$(count "select count(*) from users")
echo "DRILL tables=$tables users=$users"`

var copyDrillResult = regexp.MustCompile(`(?m)^DRILL tables=(\d+) users=(\d+)\s*$`)

func readDrillResult(output string) (tables int, ok bool) {
	match := copyDrillResult.FindStringSubmatch(output)
	if match == nil {
		return 0, false
	}
	tables, _ = strconv.Atoi(match[1])
	users, _ := strconv.Atoi(match[2])
	return tables, tables > 0 && users > 0
}

// drillCopy restores file in a throwaway machine. An error means the drill
// could not be carried out; a restore that failed is in the result.
func (l *Lab) drillCopy(ctx context.Context, panel Panel, file, code string) (copyDrill, error) {
	engine := l.refreshEngine(false)
	if !engine.Found || l.ending.Load() || !l.watching.Load() {
		return copyDrill{}, errors.New("no-lab")
	}
	image, known := labImageByID(copyDrillImage)
	if !known {
		return copyDrill{}, errors.New("no-image")
	}
	// Nothing is downloaded behind the person's back.
	if _, err := os.Stat(l.imagePath(image)); err != nil {
		return copyDrill{}, errors.New("no-image")
	}
	if _, free := physicalMemory(); free < copyDrillMemoryMB+copyDrillSpareMB {
		return copyDrill{}, errors.New("no-memory")
	}
	if diskFreeMB(l.storage()) < copyDrillDiskMB {
		return copyDrill{}, errors.New("no-disk")
	}
	raw := make([]byte, 5)
	_, _ = rand.Read(raw)
	name := "drill-" + hex.EncodeToString(raw)
	job, vm, err := l.create(labCreateRequest{Name: name, ImageID: image.ID, Username: "drill", CPUs: min(2, max(1, engine.CPUs)), MemoryMB: copyDrillMemoryMB, DiskGB: 20, Start: true, drill: name}, panel)
	if err != nil {
		return copyDrill{}, err
	}
	l.mu.Lock()
	job.quiet = true
	l.mu.Unlock()
	defer func() {
		if err := l.removeDrill(vm.ID); err != nil {
			logf("copies: the drill machine %s is still there: %v", vm.ID, err)
		}
	}()
	for {
		state, found := l.jobByID(job.ID)
		if !found || state.State == "failed" || state.State == "cancelled" {
			return copyDrill{}, fmt.Errorf("the machine did not start: %s", state.Error)
		}
		if state.State == "done" {
			break
		}
		select {
		case <-ctx.Done():
			return copyDrill{}, ctx.Err()
		case <-time.After(3 * time.Second):
		}
	}
	if vm, err = l.machine(vm.ID); err != nil {
		return copyDrill{}, err
	}
	output, err := l.runSSH(ctx, vm, copyDrillPrepare, 20*time.Minute)
	if err != nil || !strings.Contains(output, "PREPARED") {
		return copyDrill{}, fmt.Errorf("the database could not be installed in the machine: %s", clip(output, 200))
	}
	reader, writer := io.Pipe()
	go func() {
		in, err := os.Open(file)
		if err == nil {
			err = decryptCopy(writer, in, code)
			in.Close()
		}
		writer.CloseWithError(err)
	}()
	err = l.sshStream(ctx, vm, "sudo sh -c 'umask 077; cat > /root/b.tar.gz'", reader, io.Discard)
	reader.Close()
	if err != nil {
		return copyDrill{}, fmt.Errorf("the backup could not be sent to the machine: %w", err)
	}
	output, err = l.runSSH(ctx, vm, "sudo bash -c "+shellQuote(copyDrillRestore), 60*time.Minute)
	if err != nil && strings.Contains(output, "unsupported version") {
		return copyDrill{}, errors.New("the machine's database is older than the panel's")
	}
	tables, ok := readDrillResult(output)
	result := copyDrill{OK: err == nil && ok, Tables: tables}
	if !result.OK {
		// The SSH connection going away says nothing about the backup.
		if current, machineErr := l.machine(vm.ID); machineErr != nil || !l.running(current) {
			return copyDrill{}, errors.New("the machine stopped during the drill")
		}
		result.Message = clip(output, 250)
		if result.Message == "" && err != nil {
			return copyDrill{}, err
		}
	}
	return result, nil
}
