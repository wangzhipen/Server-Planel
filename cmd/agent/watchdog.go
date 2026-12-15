package main

import (
	"context"
	"log"
	"net"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// startAgentWatchdog tells systemd the Agent is alive while its report loop
// keeps turning: the returned function marks a turn, and beats stop once no
// turn came within stale. Without a systemd watchdog (WATCHDOG_USEC unset,
// Windows, a console run) it does nothing.
func startAgentWatchdog(ctx context.Context, stale time.Duration) func() {
	var last atomic.Int64
	mark := func() { last.Store(time.Now().UnixNano()) }
	socket, usec := takeNotifyEnv()
	if socket == "" || usec == "" {
		return mark
	}
	beat := watchdogBeat(usec)
	go func() {
		ticker := time.NewTicker(beat)
		defer ticker.Stop()
		warned := false
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
			if agentAlive(last.Load(), time.Now(), stale) {
				warned = false
				if err := notifySystemd(socket, "WATCHDOG=1"); err != nil {
					log.Printf("watchdog: notify systemd: %v", err)
				}
			} else if !warned {
				warned = true
				log.Printf("watchdog: the report loop has not turned for %s; letting systemd restart the Agent", stale)
			}
		}
	}()
	return mark
}

var notifyEnv struct {
	once         sync.Once
	socket, usec string
}

// takeNotifyEnv reads systemd's notify socket and watchdog interval once and
// removes them from the environment, so the commands the Agent starts do not
// inherit them: systemd logs every message from a process other than the
// main one ("Got notification message from PID ...").
func takeNotifyEnv() (socket, usec string) {
	notifyEnv.once.Do(func() {
		notifyEnv.socket, notifyEnv.usec = os.Getenv("NOTIFY_SOCKET"), os.Getenv("WATCHDOG_USEC")
		_ = os.Unsetenv("NOTIFY_SOCKET")
		_ = os.Unsetenv("WATCHDOG_USEC")
		_ = os.Unsetenv("WATCHDOG_PID")
	})
	return notifyEnv.socket, notifyEnv.usec
}

// watchdogBeat is half of systemd's watchdog interval, at most a minute.
func watchdogBeat(usec string) time.Duration {
	var micros int64
	for _, digit := range strings.TrimSpace(usec) {
		if digit < '0' || digit > '9' {
			return 30 * time.Second
		}
		micros = micros*10 + int64(digit-'0')
	}
	beat := time.Duration(micros) * time.Microsecond / 2
	if beat <= 0 || beat > time.Minute {
		return time.Minute
	}
	if beat < time.Second {
		return time.Second
	}
	return beat
}

func agentAlive(lastTurn int64, now time.Time, stale time.Duration) bool {
	return lastTurn > 0 && now.Sub(time.Unix(0, lastTurn)) < stale
}

func notifySystemd(socket, state string) error {
	if strings.HasPrefix(socket, "@") {
		socket = "\x00" + socket[1:]
	}
	connection, err := net.DialUnix("unixgram", nil, &net.UnixAddr{Name: socket, Net: "unixgram"})
	if err != nil {
		return err
	}
	defer connection.Close()
	_, err = connection.Write([]byte(state))
	return err
}
