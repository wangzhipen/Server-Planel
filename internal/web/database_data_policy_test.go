package web

import (
	"net/http"
	"testing"
)

func TestDatabaseDataReadOnlyPolicyIsActionSpecific(t *testing.T) {
	for _, action := range []string{"tables", "columns", "query"} {
		p := "/api/v8/hosts/host-1/database/data/" + action
		if !readOnlyAllowed(p, http.MethodPost) {
			t.Fatal("closed read denied", p)
		}
		permission, ok := v8DatabaseRoutePermission(p, http.MethodPost)
		if !ok || permission != "host-access" {
			t.Fatal("read bypassed host permission", p)
		}
	}
	for _, action := range []string{"insert", "update", "delete", "query/extra", "QUERY"} {
		if readOnlyAllowed("/api/v8/hosts/host-1/database/data/"+action, http.MethodPost) {
			t.Fatal("readonly mutation allowed", action)
		}
	}
}
