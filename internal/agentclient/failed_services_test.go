package agentclient

import (
	"reflect"
	"testing"
)

func TestParseFailedServicesFindsFailedAndRestartLoops(t *testing.T) {
	output := "nginx.service loaded active running nginx\n" +
		"● netdata.service loaded activating auto-restart Real time performance monitoring\n" +
		"php-fpm.service loaded failed failed PHP FastCGI\n" +
		"server-panel-agent-upgrade-abc.service loaded failed failed Server Panel Agent upgrade\n" +
		"sp-market-x.service loaded failed failed Server Panel market job\n" +
		"dev-sda.device loaded active plugged disk\n"
	got := parseFailedServices(output)
	if want := []string{"netdata", "php-fpm"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("failed services = %v, want %v", got, want)
	}
}
