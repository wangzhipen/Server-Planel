package web

import (
	"net/http"
	"testing"
)

func TestDatabaseDataReadOnlyPolicyIsActionSpecific(t *testing.T) {
	for _, method := range []string{http.MethodGet, http.MethodPut} {
		permission, ok := v8DatabaseRoutePermission("/api/v8/hosts/host-1/database/connection", method)
		if !ok || permission != "host-access" {
			t.Fatal("connection settings bypass host authorization")
		}
	}
	if readOnlyAllowed("/api/v8/hosts/host-1/database/connection", http.MethodPut) {
		t.Fatal("readonly can change connection settings")
	}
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

func TestReadOnlyMayPostRedisReadsButNotOtherHostRoutes(t *testing.T) {
	if !readOnlyAllowed("/api/v8/hosts/host-1/redis", http.MethodPost) {
		t.Fatal("read-only accounts cannot reach the Redis manager")
	}
	if readOnlyAllowed("/api/v8/hosts/host-1/redis/x", http.MethodPost) || readOnlyAllowed("/api/v8/hosts//redis", http.MethodPost) {
		t.Fatal("redis read-only exception is too broad")
	}
}
