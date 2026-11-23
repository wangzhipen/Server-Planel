package remote

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"
)

var ErrConnectionPoolClosed = errors.New("SSH connection pool is closed")
var ErrConnectionPoolBusy = errors.New("SSH connection pool session limit reached")

// Connector is the narrow transport seam shared by terminal, direct files
// and future host sessions. SSHClient remains a valid connector for tests and
// isolated operations; ConnectionPool adds reuse for long-lived UI channels.
type Connector interface {
	Connect(context.Context, Connection, ssh.HostKeyCallback) (*SSHConnection, error)
}

type ConnectionPoolOptions struct {
	IdleTimeout  time.Duration
	MaxLifetime  time.Duration
	MaxSessions  int
	ProbeTimeout time.Duration
}

type pooledEntry struct {
	connection *SSHConnection
	createdAt  time.Time
	lastUsed   time.Time
	refs       int
	probing    bool
	probeDone  chan struct{}
}

// ConnectionPool reuses authenticated SSH transports while returning a
// lease-shaped SSHConnection. Closing a lease releases only that session; the
// underlying TCP/SSH transport stays warm until idle or lifetime expiry.
type ConnectionPool struct {
	mu      sync.Mutex
	client  *SSHClient
	options ConnectionPoolOptions
	entries map[string]*pooledEntry
	closed  bool
}

func NewConnectionPool(client *SSHClient, options ConnectionPoolOptions) *ConnectionPool {
	if options.IdleTimeout <= 0 {
		options.IdleTimeout = 2 * time.Minute
	}
	if options.MaxLifetime <= 0 {
		options.MaxLifetime = 15 * time.Minute
	}
	if options.MaxSessions <= 0 {
		options.MaxSessions = 16
	}
	if options.ProbeTimeout <= 0 {
		options.ProbeTimeout = 2 * time.Second
	}
	return &ConnectionPool{client: client, options: options, entries: map[string]*pooledEntry{}}
}

func (p *ConnectionPool) Connect(ctx context.Context, connection Connection, hostKeyCallback ssh.HostKeyCallback) (*SSHConnection, error) {
	if p == nil || p.client == nil {
		return nil, ErrSSHConnect
	}
	key := connectionPoolKey(connection)
	for {
		p.mu.Lock()
		if p.closed {
			p.mu.Unlock()
			return nil, ErrConnectionPoolClosed
		}
		now := time.Now()
		p.cleanupLocked(now)
		entry := p.entries[key]
		if entry != nil && entry.connection != nil && entry.connection.client != nil {
			if entry.probing {
				probeDone := entry.probeDone
				p.mu.Unlock()
				select {
				case <-ctx.Done():
					return nil, ctx.Err()
				case <-probeDone:
					continue
				}
			}
			if entry.refs >= p.options.MaxSessions {
				p.mu.Unlock()
				return nil, ErrConnectionPoolBusy
			}
			if entry.refs > 0 {
				entry.refs++
				entry.lastUsed = now
				lease := p.leaseLocked(key, entry)
				p.mu.Unlock()
				return lease, nil
			}
			// Only probe idle transports. An active lease is already using a live
			// channel, and changing its net.Conn deadline would disrupt that session.
			entry.probing = true
			entry.probeDone = make(chan struct{})
			probeDone := entry.probeDone
			p.mu.Unlock()

			probeErr := entry.connection.probeIdle(ctx, p.options.ProbeTimeout)

			p.mu.Lock()
			stillCurrent := p.entries[key] == entry
			if entry.probeDone == probeDone {
				entry.probing = false
				entry.probeDone = nil
				close(probeDone)
			}
			if p.closed {
				p.mu.Unlock()
				return nil, ErrConnectionPoolClosed
			}
			if ctx.Err() != nil {
				p.mu.Unlock()
				return nil, ctx.Err()
			}
			if !stillCurrent {
				p.mu.Unlock()
				continue
			}
			if probeErr == nil {
				entry.refs = 1
				entry.lastUsed = time.Now()
				lease := p.leaseLocked(key, entry)
				p.mu.Unlock()
				return lease, nil
			}
			delete(p.entries, key)
			p.mu.Unlock()
			_ = entry.connection.Close()
			// The host may have rebooted while this SSH transport was idle. Its
			// key is still verified by the configured callback on the fresh dial.
			continue
		}
		p.mu.Unlock()

		connected, err := p.client.Connect(ctx, connection, hostKeyCallback)
		if err != nil {
			return nil, err
		}
		p.mu.Lock()
		if p.closed {
			p.mu.Unlock()
			_ = connected.Close()
			return nil, ErrConnectionPoolClosed
		}
		if current := p.entries[key]; current != nil && current.connection != nil && current.connection.client != nil {
			p.mu.Unlock()
			_ = connected.Close()
			continue
		}
		now = time.Now()
		entry = &pooledEntry{connection: connected, createdAt: now, lastUsed: now, refs: 1}
		p.entries[key] = entry
		lease := p.leaseLocked(key, entry)
		p.mu.Unlock()
		return lease, nil
	}
}

func (p *ConnectionPool) leaseLocked(key string, entry *pooledEntry) *SSHConnection {
	var once sync.Once
	return &SSHConnection{
		client:  entry.connection.client,
		options: entry.connection.options,
		release: func() error {
			var err error
			once.Do(func() {
				p.mu.Lock()
				defer p.mu.Unlock()
				if entry.refs > 0 {
					entry.refs--
				}
				now := time.Now()
				if p.closed || (entry.refs == 0 && (now.Sub(entry.createdAt) >= p.options.MaxLifetime || p.options.IdleTimeout <= 0)) {
					if p.entries[key] == entry {
						delete(p.entries, key)
					}
					err = entry.connection.Close()
				} else {
					entry.lastUsed = now
				}
			})
			return err
		},
	}
}

func (p *ConnectionPool) cleanupLocked(now time.Time) {
	for key, entry := range p.entries {
		if entry == nil || entry.connection == nil || entry.connection.client == nil {
			delete(p.entries, key)
			continue
		}
		if !entry.probing && entry.refs == 0 && (now.Sub(entry.lastUsed) >= p.options.IdleTimeout || now.Sub(entry.createdAt) >= p.options.MaxLifetime) {
			_ = entry.connection.Close()
			delete(p.entries, key)
		}
	}
}

func (p *ConnectionPool) Close() error {
	if p == nil {
		return nil
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return nil
	}
	p.closed = true
	var first error
	for key, entry := range p.entries {
		if entry != nil && entry.connection != nil {
			if err := entry.connection.Close(); err != nil && first == nil {
				first = err
			}
		}
		delete(p.entries, key)
	}
	return first
}

func (p *ConnectionPool) Stats() map[string]int {
	if p == nil {
		return map[string]int{}
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.cleanupLocked(time.Now())
	result := make(map[string]int, len(p.entries))
	for key, entry := range p.entries {
		result[key] = entry.refs
	}
	return result
}

func connectionPoolKey(connection Connection) string {
	authHash := sha256.Sum256([]byte(connection.password + "\x00" + connection.privateKey))
	return fmt.Sprintf("%s|%s|%d|%s|%x", connection.HostID, connection.Address, connection.Port, connection.Username, authHash[:8])
}
