package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"

	"github.com/dapenginfo/server-panel-v4/internal/probe"
)

// probeRun runs one 拨测 spec from this host with the panel's own probe code
// and prints the result as JSON. The panel calls it through the host channel
// so hosts need no curl, dig, openssl or traceroute.
func probeRun(args []string) error {
	if len(args) != 1 {
		return errors.New("usage: server-panel-agent probe-run <base64 JSON spec>")
	}
	data, err := base64.StdEncoding.DecodeString(args[0])
	if err != nil {
		return errors.New("probe spec is not base64")
	}
	var spec probe.Spec
	if err := json.Unmarshal(data, &spec); err != nil {
		return errors.New("probe spec is not JSON")
	}
	spec, err = spec.Normalize()
	if err != nil {
		return err
	}
	return json.NewEncoder(os.Stdout).Encode(probe.RunLocal(context.Background(), spec))
}
