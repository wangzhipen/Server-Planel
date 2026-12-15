package api

import (
	"errors"
	"strings"
	"testing"
)

func TestDockerFailureSaysWhy(t *testing.T) {
	got := dockerFailure(errors.New("Cannot connect to the Docker daemon at unix:///var/run/docker.sock. Is the docker daemon running?\nexit status 1"))
	if !strings.HasPrefix(got, "docker operation failed: Cannot connect to the Docker daemon") || strings.Contains(got, "exit status") {
		t.Fatalf("reason = %q", got)
	}
	if got := dockerFailure(errors.New("login failed password=hunter2")); strings.Contains(got, "hunter2") {
		t.Fatalf("a secret leaked: %q", got)
	}
	if got := dockerFailure(errors.New(strings.Repeat("x", 400))); len([]rune(got)) > 180 {
		t.Fatalf("too long for the page: %d", len([]rune(got)))
	}
}
