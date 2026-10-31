package market

import (
	"strings"
	"testing"
)

// In the Agent's sandbox the home directory cannot be read and the plain
// "docker compose" reports that compose is not a docker command.
func TestProbeLooksForComposeWithoutTheHomeDirectory(t *testing.T) {
	script := ProbeScript()
	if !strings.Contains(script, "DOCKER_CONFIG=/tmp/.sp-docker docker compose version >/dev/null") {
		t.Fatal("the compose check depends on the Agent's home directory")
	}
}
