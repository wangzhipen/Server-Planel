package dockerbroker

import (
	"reflect"
	"testing"
)

func TestPulledFrom(t *testing.T) {
	ref, _ := parseImageRef("postgres:16.4-alpine")
	got := pulledFrom(ref, []string{"docker.m.daocloud.io/library/postgres@sha256:a", "postgres@sha256:a", "ghcr.io/other/postgres@sha256:a"})
	if !reflect.DeepEqual(got, []string{"https://docker.m.daocloud.io"}) {
		t.Fatal(got)
	}
	other, _ := parseImageRef("ghcr.io/a/b:1")
	if got := pulledFrom(other, []string{"mirror.example.com/a/b@sha256:a"}); len(got) != 0 {
		t.Fatal(got)
	}
}
