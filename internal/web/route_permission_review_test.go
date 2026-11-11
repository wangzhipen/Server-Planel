package web

import (
	"bufio"
	"os"
	"sort"
	"strings"
	"testing"

	generated "github.com/dapenginfo/server-panel-v4/internal/api/generated"
)

// knownPermissions are the values the gateway's authorize switch handles;
// any other value would refuse every request to the route.
var knownPermissions = map[string]bool{"admin": true, "authenticated": true, "host-access": true}

func TestEveryContractRouteUsesAKnownPermission(t *testing.T) {
	for _, route := range generated.Routes() {
		if !knownPermissions[route.Permission] {
			t.Errorf("%s %s has permission %q, which the gateway does not handle", route.Method, route.Path, route.Permission)
		}
	}
}

// needsReview lists routes whose safety rests on their handler: changes any
// signed-in account may call, and host pages without the gateway host check.
func needsReview() []string {
	out := []string{}
	for _, route := range generated.Routes() {
		mutating := route.Method != "GET" && route.Method != "HEAD"
		hostScoped := strings.Contains(route.Path, "{hostId}")
		if (mutating && route.Permission == "authenticated") || (hostScoped && route.Permission != "host-access" && route.Permission != "admin") {
			out = append(out, route.Method+" "+route.Path)
		}
	}
	sort.Strings(out)
	return out
}

func TestRoutePermissionReview(t *testing.T) {
	file, err := os.Open("testdata/route-permission-review.txt")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	reviewed := map[string]bool{}
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line != "" && !strings.HasPrefix(line, "#") {
			reviewed[line] = true
		}
	}
	current := map[string]bool{}
	for _, route := range needsReview() {
		current[route] = true
		if !reviewed[route] {
			t.Errorf("%s: any signed-in account can call it (or it names a host without the gateway host check); review its ownership checks and add it to testdata/route-permission-review.txt", route)
		}
	}
	for route := range reviewed {
		if !current[route] {
			t.Errorf("%s is in testdata/route-permission-review.txt but no longer needs review; remove it", route)
		}
	}
}
