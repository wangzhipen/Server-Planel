package remote

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"strconv"
	"time"
)

// DialHappyEyeballs races IPv6 and IPv4 candidates with a short stagger. The
// first successful socket wins and all losing attempts are cancelled.
func DialHappyEyeballs(ctx context.Context, host string, port int, lookup func(context.Context, string) ([]netip.Addr, error), dial func(context.Context, string) (net.Conn, error)) (net.Conn, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if lookup == nil {
		lookup = func(ctx context.Context, host string) ([]netip.Addr, error) {
			return net.DefaultResolver.LookupNetIP(ctx, "ip", host)
		}
	}
	if dial == nil {
		dialer := &net.Dialer{}
		dial = func(ctx context.Context, address string) (net.Conn, error) {
			return dialer.DialContext(ctx, "tcp", address)
		}
	}
	if host == "" || port < 1 || port > 65535 {
		return nil, &NetworkError{Code: ACLDenied, Err: errors.New("invalid dial target")}
	}
	addresses, err := lookup(ctx, host)
	if err != nil {
		return nil, &NetworkError{Code: DNSFailed, Err: err}
	}
	ordered := interleaveAddresses(addresses)
	if len(ordered) == 0 {
		return nil, &NetworkError{Code: DNSFailed, Err: errors.New("target has no addresses")}
	}
	type result struct {
		conn net.Conn
		err  error
	}
	child, cancel := context.WithCancel(ctx)
	defer cancel()
	results := make(chan result, len(ordered))
	stagger := 250 * time.Millisecond
	launch := func(address netip.Addr) {
		go func() {
			conn, err := dial(child, net.JoinHostPort(address.String(), strconv.Itoa(port)))
			if err == nil && conn != nil {
				select {
				case <-child.Done():
					_ = conn.Close()
					return
				default:
				}
			}
			select {
			case results <- result{conn: conn, err: err}:
			case <-child.Done():
				if conn != nil {
					_ = conn.Close()
				}
			}
		}()
	}
	next, pending := 0, 0
	launch(ordered[next])
	next++
	pending++
	var timer *time.Timer
	if next < len(ordered) {
		timer = time.NewTimer(stagger)
	}
	var last error
	for pending > 0 || next < len(ordered) {
		var timerC <-chan time.Time
		if timer != nil {
			timerC = timer.C
		}
		select {
		case <-ctx.Done():
			if timer != nil {
				timer.Stop()
			}
			return nil, ctx.Err()
		case <-timerC:
			launch(ordered[next])
			next++
			pending++
			if next < len(ordered) {
				timer.Reset(stagger)
			} else {
				timer.Stop()
				timer = nil
			}
		case item := <-results:
			pending--
			if item.err == nil && item.conn != nil {
				cancel()
				return item.conn, nil
			}
			last = item.err
		}
	}
	if last == nil {
		last = errors.New("all dial attempts failed")
	}
	return nil, &NetworkError{Code: TCPFailed, Err: last}
}

func interleaveAddresses(values []netip.Addr) []netip.Addr {
	v4, v6 := make([]netip.Addr, 0), make([]netip.Addr, 0)
	for _, value := range values {
		if !value.IsValid() {
			continue
		}
		if value.Is6() {
			v6 = append(v6, value)
		} else {
			v4 = append(v4, value)
		}
	}
	ordered := make([]netip.Addr, 0, len(v4)+len(v6))
	for len(v6) > 0 || len(v4) > 0 {
		if len(v6) > 0 {
			ordered = append(ordered, v6[0])
			v6 = v6[1:]
		}
		if len(v4) > 0 {
			ordered = append(ordered, v4[0])
			v4 = v4[1:]
		}
	}
	return ordered
}
