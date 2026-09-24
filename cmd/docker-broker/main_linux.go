//go:build linux

package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"os/user"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/dockerbroker"
)

type dockerRunner struct{ binary string }

type limitedOutput struct{ value strings.Builder }

func (b *limitedOutput) Write(data []byte) (int, error) {
	original := len(data)
	remaining := (512 << 10) - b.value.Len()
	if remaining > 0 {
		if len(data) > remaining {
			data = data[:remaining]
		}
		_, _ = b.value.Write(data)
	}
	return original, nil
}

func (r dockerRunner) Run(parent context.Context, args ...string) (string, error) {
	timeout := 30 * time.Second
	if len(args) == 2 && args[0] == "pull" {
		timeout = 115 * time.Second
	}
	ctx, cancel := context.WithTimeout(parent, timeout)
	defer cancel()
	command := exec.CommandContext(ctx, r.binary, args...)
	command.Env = []string{"PATH=/usr/sbin:/usr/bin:/sbin:/bin", "HOME=/root", "DOCKER_CONFIG=/etc/server-panel-docker-broker"}
	output := &limitedOutput{}
	command.Stdout = output
	command.Stderr = output
	err := command.Run()
	return output.value.String(), err
}

func main() {
	socket := flag.String("socket", dockerbroker.SocketPath, "")
	agentUser := flag.String("agent-user", "server-panel-agent", "")
	dockerBinary := flag.String("docker", "/usr/bin/docker", "")
	flag.Parse()
	if os.Geteuid() != 0 {
		fmt.Fprintln(os.Stderr, "Docker broker must run as root")
		os.Exit(1)
	}
	// Older supported systemd releases may not implement NoNewPrivileges=.
	// Enforce it in the process too so the Docker CLI child cannot gain new
	// privilege through setuid/setgid binaries.
	if _, _, errno := syscall.Syscall6(syscall.SYS_PRCTL, 38 /* PR_SET_NO_NEW_PRIVS */, 1, 0, 0, 0, 0); errno != 0 {
		fmt.Fprintf(os.Stderr, "could not restrict future privilege gains: %v\n", errno)
		os.Exit(1)
	}
	account, err := user.Lookup(strings.TrimSpace(*agentUser))
	if err != nil {
		fmt.Fprintln(os.Stderr, "configured Agent account does not exist")
		os.Exit(1)
	}
	uid, err := strconv.ParseUint(account.Uid, 10, 32)
	if err != nil {
		fmt.Fprintln(os.Stderr, "configured Agent account is invalid")
		os.Exit(1)
	}
	info, err := os.Stat(*dockerBinary)
	if err != nil || !info.Mode().IsRegular() || info.Mode()&0111 == 0 {
		fmt.Fprintln(os.Stderr, "Docker executable is unavailable")
		os.Exit(1)
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()
	if err = dockerbroker.ListenAndServe(ctx, *socket, uint32(uid), dockerRunner{binary: *dockerBinary}); err != nil {
		fmt.Fprintf(os.Stderr, "Docker broker stopped: %v\n", err)
		os.Exit(1)
	}
}
