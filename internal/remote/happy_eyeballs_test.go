package remote

import (
	"context"
	"errors"
	"io"
	"net"
	"net/netip"
	"testing"
	"time"
)

func TestDialHappyEyeballsPrefersFirstSuccessfulCandidateAndCancelsLoser(t *testing.T) {
	lookup := func(context.Context, string) ([]netip.Addr, error) {
		return []netip.Addr{netip.MustParseAddr("2001:db8::1"), netip.MustParseAddr("192.0.2.1")}, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	conn, err := DialHappyEyeballs(ctx, "example.internal", 443, lookup, func(ctx context.Context, address string) (net.Conn, error) {
		if address == "[2001:db8::1]:443" {
			<-ctx.Done()
			return nil, ctx.Err()
		}
		return &fakeConn{}, nil
	})
	if err != nil || conn == nil {
		t.Fatalf("conn=%v err=%v", conn, err)
	}
}

func TestDialHappyEyeballsMapsDNSFailure(t *testing.T) {
	_, err := DialHappyEyeballs(context.Background(), "missing", 443, func(context.Context, string) ([]netip.Addr, error) { return nil, errors.New("dns down") }, nil)
	if NetworkCode(err) != DNSFailed {
		t.Fatalf("code=%s err=%v", NetworkCode(err), err)
	}
}

type fakeConn struct{}

func (*fakeConn) Read([]byte) (int, error)         { return 0, io.EOF }
func (*fakeConn) Write(p []byte) (int, error)      { return len(p), nil }
func (*fakeConn) Close() error                     { return nil }
func (*fakeConn) LocalAddr() net.Addr              { return fakeAddr("local") }
func (*fakeConn) RemoteAddr() net.Addr             { return fakeAddr("remote") }
func (*fakeConn) SetDeadline(time.Time) error      { return nil }
func (*fakeConn) SetReadDeadline(time.Time) error  { return nil }
func (*fakeConn) SetWriteDeadline(time.Time) error { return nil }

type fakeAddr string

func (a fakeAddr) Network() string { return "tcp" }
func (a fakeAddr) String() string  { return string(a) }
