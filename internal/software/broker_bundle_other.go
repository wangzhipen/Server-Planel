//go:build !linux

package software

func protectedBrokerFile(string) error { return ErrUnavailable }
