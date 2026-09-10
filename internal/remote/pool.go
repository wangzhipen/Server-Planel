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
	IdleTimeout time.Duration
	MaxLifetime time.Duration
	MaxSessions int
}

type pooledEntry struct {
	connection *SSHConnection
	createdAt  time.Time
	lastUsed   time.Time
	refs       int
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
	return &ConnectionPool{client: client, options: options, entries: map[string]*pooledEntry{}}
}

func (p *ConnectionPool) Connect(ctx context.Context, connection Connection, hostKeyCallback ssh.HostKeyCallback) (*SSHConnection, error) {
	if p == nil || p.client == nil {
		return nil, ErrSSHConnect
	}
	key := connectionPoolKey(connection)
	now := time.Now()
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return nil, ErrConnectionPoolClosed
	}
	p.cleanupLocked(now)
	if entry := p.entries[key]; entry != nil && entry.connection != nil && entry.connection.client != nil {
		if entry.refs >= p.options.MaxSessions {
			p.mu.Unlock()
			return nil, ErrConnectionPoolBusy
		}
		entry.refs++
		entry.lastUsed = now
		lease := p.leaseLocked(key, entry)
		p.mu.Unlock()
		return lease, nil
	}
	p.mu.Unlock()

	connected, err := p.client.Connect(ctx, connection, hostKeyCallback)
	if err != nil {
		return nil, err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		_ = connected.Close()
		return nil, ErrConnectionPoolClosed
	}
	// Another caller may have completed the same handshake while this one was
	// dialing. Prefer the first healthy transport and close the duplicate.
	if entry := p.entries[key]; entry != nil && entry.connection != nil && entry.connection.client != nil {
		_ = connected.Close()
		if entry.refs >= p.options.MaxSessions {
			return nil, ErrConnectionPoolBusy
		}
		entry.refs++
		entry.lastUsed = now
		return p.leaseLocked(key, entry), nil
	}
	entry := &pooledEntry{connection: connected, createdAt: now, lastUsed: now, refs: 1}
	p.entries[key] = entry
	return p.leaseLocked(key, entry), nil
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
				entry.lastUsed = time.Now()
				if p.closed || entry.refs == 0 && time.Since(entry.lastUsed) >= p.options.IdleTimeout {
					if p.entries[key] == entry {
						delete(p.entries, key)
					}
					err = entry.connection.Close()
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
		if entry.refs == 0 && (now.Sub(entry.lastUsed) >= p.options.IdleTimeout || now.Sub(entry.createdAt) >= p.options.MaxLifetime) {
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
