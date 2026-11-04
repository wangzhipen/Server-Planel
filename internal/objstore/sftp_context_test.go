package objstore

import (
	"context"
	"net"
	"testing"
	"time"
)

func TestSFTPHandshakeHonorsDeadlineAndCancellation(t *testing.T) {
	for _, mode := range []string{"deadline", "cancel"} {
		t.Run(mode, func(t *testing.T) {
			listener, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			defer listener.Close()
			accepted := make(chan struct{})
			release := make(chan struct{})
			defer close(release)
			go func() {
				conn, err := listener.Accept()
				if err != nil {
					return
				}
				defer conn.Close()
				close(accepted)
				<-release
			}()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if mode == "deadline" {
				ctx, cancel = context.WithTimeout(ctx, 80*time.Millisecond)
				defer cancel()
			}
			target := SFTP{Host: "127.0.0.1", Port: listener.Addr().(*net.TCPAddr).Port, Username: "fixture", Password: "fixture"}
			done := make(chan error, 1)
			go func() { _, err := target.Fingerprint(ctx); done <- err }()
			select {
			case <-accepted:
			case <-time.After(2 * time.Second):
				t.Fatal("TCP dial did not reach fixture")
			}
			if mode == "cancel" {
				cancel()
			}
			select {
			case err := <-done:
				if err == nil {
					t.Fatal("blackhole handshake succeeded")
				}
			case <-time.After(2 * time.Second):
				t.Fatal("SSH handshake ignored cancellation/deadline")
			}
		})
	}
}
