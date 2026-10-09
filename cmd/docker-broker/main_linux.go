//go:build linux

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"os/user"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	"github.com/dapenginfo/server-panel-v4/internal/componentidentity"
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
	return r.run(parent, nil, args...)
}

func (r dockerRunner) RunInput(parent context.Context, input []byte, args ...string) (string, error) {
	return r.run(parent, bytes.NewReader(input), args...)
}

func (r dockerRunner) run(parent context.Context, input io.Reader, args ...string) (string, error) {
	timeout := 30 * time.Second
	if len(args) == 2 && args[0] == "pull" {
		timeout = 115 * time.Second
	}
	if len(args) > 0 && args[0] == "compose" {
		timeout = 115 * time.Second
	}
	ctx, cancel := context.WithTimeout(parent, timeout)
	defer cancel()
	binary := r.binary
	if len(args) > 0 && args[0] == "compose" {
		managed, err := managedComposeExecutable()
		if err != nil {
			return "", err
		}
		if managed != "" {
			binary, args = managed, args[1:]
		}
	}
	command := exec.CommandContext(ctx, binary, args...)
	if input != nil {
		command.Stdin = input
	}
	command.Env = []string{"PATH=/usr/sbin:/usr/bin:/sbin:/bin", "HOME=/root", "DOCKER_CONFIG=/etc/server-panel-docker-broker"}
	output := &limitedOutput{}
	command.Stdout = output
	command.Stderr = output
	err := command.Run()
	return output.value.String(), err
}

type clientResult struct {
	Handled  bool                    `json:"handled"`
	Response protocol.DockerResponse `json:"response,omitempty"`
}

func runClientStdio(socket string) {
	decoder := json.NewDecoder(io.LimitReader(os.Stdin, (64<<10)+1))
	decoder.DisallowUnknownFields()
	var request protocol.DockerRequest
	if err := decoder.Decode(&request); err != nil {
		_ = json.NewEncoder(os.Stdout).Encode(clientResult{Handled: true, Response: protocol.DockerResponse{Error: "Docker request is invalid"}})
		return
	}
	if decoder.Decode(&struct{}{}) != io.EOF {
		_ = json.NewEncoder(os.Stdout).Encode(clientResult{Handled: true, Response: protocol.DockerResponse{Error: "Docker request is invalid"}})
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 122*time.Second)
	defer cancel()
	response, handled := dockerbroker.Request(ctx, socket, request)
	_ = json.NewEncoder(os.Stdout).Encode(clientResult{Handled: handled, Response: response})
}

func main() {
	identity := flag.Bool("identity", false, "print non-secret build identity")
	socket := flag.String("socket", dockerbroker.SocketPath, "")
	agentUser := flag.String("agent-user", "server-panel-agent", "")
	dockerBinary := flag.String("docker", "/usr/bin/docker", "")
	clientStdio := flag.Bool("client-stdio", false, "")
	flag.Parse()
	if *identity {
		_ = json.NewEncoder(os.Stdout).Encode(map[string]string{"component": "docker-broker", "commit": componentidentity.Commit, "protocol": componentidentity.Protocol})
		return
	}
	if *clientStdio {
		runClientStdio(*socket)
		return
	}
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
