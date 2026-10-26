package monitoring

import (
	"strings"
	"testing"
)

func TestHostFailedServicesDropsHarmlessAndIgnoredOnes(t *testing.T) {
	got := HostFailedServices([]string{"ipmi", "kdump", "mariadb", "mysqld.service", "nginx"}, []string{"mysqld"})
	if strings.Join(got, ",") != "mariadb,nginx" {
		t.Fatalf("got %v", got)
	}
}
