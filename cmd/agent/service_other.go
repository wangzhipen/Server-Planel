//go:build !windows

package main

import "context"

func runWindowsService(func(context.Context) error) (bool, error) { return false, nil }
