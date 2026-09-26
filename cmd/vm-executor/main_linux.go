//go:build linux

package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"os/user"
	"strconv"
	"strings"
	"syscall"

	"github.com/dapenginfo/server-panel-v4/internal/vmlab"
)

func main() {
	socket := flag.String("socket", vmlab.ExecutorSocketPath, "")
	panelUser := flag.String("panel-user", "server-panel", "")
	dataDir := flag.String("data-dir", "/var/lib/server-panel/vm-data", "")
	flag.Parse()
	if os.Geteuid() != 0 {
		fmt.Fprintln(os.Stderr, "VM executor must run as root")
		os.Exit(1)
	}
	if _, _, errno := syscall.Syscall6(syscall.SYS_PRCTL, 38 /* PR_SET_NO_NEW_PRIVS */, 1, 0, 0, 0, 0); errno != 0 {
		fmt.Fprintf(os.Stderr, "could not restrict future privilege gains: %v\n", errno)
		os.Exit(1)
	}
	account, err := user.Lookup(strings.TrimSpace(*panelUser))
	if err != nil {
		fmt.Fprintln(os.Stderr, "configured Panel service account does not exist")
		os.Exit(1)
	}
	uid, err := strconv.ParseUint(account.Uid, 10, 32)
	if err != nil {
		fmt.Fprintln(os.Stderr, "configured Panel service account is invalid")
		os.Exit(1)
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	backend := vmlab.NewLibvirtBackend(*dataDir, nil)
	if err := vmlab.ListenExecutor(ctx, *socket, uint32(uid), backend); err != nil {
		fmt.Fprintln(os.Stderr, "VM executor stopped with a non-sensitive error")
		os.Exit(1)
	}
}
