// Package contracts is the V8 public name for the Go-owned API contract.
// The original internal/contract package remains the implementation so older
// integrations continue to compile while new code imports the plural name.
package contracts

import v8 "github.com/dapenginfo/server-panel-v4/internal/contract"

const Version = v8.Version

type Route = v8.Route

func Routes() []Route    { return v8.Routes() }
func Hash() string       { return v8.Hash() }
func JavaScript() string { return v8.JavaScript() }
