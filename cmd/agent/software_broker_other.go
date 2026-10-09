//go:build !linux

package main

import "errors"

func runSoftwareBroker([]string) error {
	return errors.New("software broker is available only on Linux")
}
