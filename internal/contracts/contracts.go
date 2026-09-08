// Package contracts is the V7.3 public name for the Go-owned API contract.
// The original internal/contract package remains the implementation so older
// integrations continue to compile while new code imports the plural name.
package contracts

import legacy "github.com/dapenginfo/server-panel-v4/internal/contract"

const Version = legacy.Version

type Route = legacy.Route

func Routes() []Route    { return legacy.Routes() }
func Hash() string       { return legacy.Hash() }
func JavaScript() string { return legacy.JavaScript() }
