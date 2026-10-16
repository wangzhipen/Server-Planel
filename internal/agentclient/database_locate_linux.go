//go:build linux

package agentclient

import databaseservice "github.com/dapenginfo/server-panel-v4/internal/database"

// Tarball and hosting-panel installs keep their clients off PATH.
func locateDatabaseClient(name string) string { return databaseservice.LocateClient(name) }
