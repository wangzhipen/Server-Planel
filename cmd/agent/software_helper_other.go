//go:build !linux && !windows

package main

import (
	"errors"
	"time"
)

func requireSoftwareHelperPrivilege() error {
	return errors.New("software helper is only available on Linux")
}
func softwareHelperTimeout() time.Duration { return 30 * time.Minute }
func setupPrivilegedSoftware() error {
	return errors.New("privileged software setup is only available on Linux")
}
