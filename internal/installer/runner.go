package installer

import (
	"context"
	"os/exec"
	"strings"
	"sync"
)

type CommandResult struct {
	Stdout   string
	Stderr   string
	ExitCode int
}

// CommandRunner is the only seam allowed to execute operating-system commands.
// It accepts argv separately, so user input can never become shell syntax.
type CommandRunner interface {
	Run(context.Context, string, ...string) (CommandResult, error)
}

type ExecRunner struct{}

func (ExecRunner) Run(ctx context.Context, name string, args ...string) (CommandResult, error) {
	command := exec.CommandContext(ctx, name, args...)
	var stdout, stderr strings.Builder
	command.Stdout, command.Stderr = &stdout, &stderr
	err := command.Run()
	result := CommandResult{Stdout: stdout.String(), Stderr: stderr.String()}
	if command.ProcessState != nil {
		result.ExitCode = command.ProcessState.ExitCode()
	}
	return result, err
}

type RecordedCommand struct {
	Name string
	Args []string
}

// FakeRunner is intentionally a command recorder with per-command responses;
// tests still exercise the real planner and lifecycle code around it.
type FakeRunner struct {
	mu        sync.Mutex
	Commands  []RecordedCommand
	Responses map[string]CommandResult
	Errors    map[string]error
}

func NewFakeRunner() *FakeRunner {
	return &FakeRunner{Responses: map[string]CommandResult{}, Errors: map[string]error{}}
}

func (r *FakeRunner) Run(_ context.Context, name string, args ...string) (CommandResult, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.Commands = append(r.Commands, RecordedCommand{Name: name, Args: append([]string(nil), args...)})
	if err := r.Errors[name]; err != nil {
		return CommandResult{}, err
	}
	if result, ok := r.Responses[name]; ok {
		return result, nil
	}
	return CommandResult{}, nil
}
