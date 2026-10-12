//go:build windows

package agentclient

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"net"
	"os"
	"strings"
	"time"
	"unsafe"

	"github.com/dapenginfo/server-panel-v4/internal/rfbserver"
	"golang.org/x/sys/windows"
)

// builtinDesktopPort is the loopback VNC port the Panel targets for the
// Agent's own screen server. Nothing listens there: the Agent intercepts the
// dial and serves RFB over an in-memory pipe (or a token-checked loopback
// connection to a helper in the user's session).
const builtinDesktopPort = 5901

const noConsoleSession = 0xFFFFFFFF

func builtinDesktopDisabled() bool {
	value := strings.ToLower(strings.TrimSpace(os.Getenv("SERVER_PANEL_BUILTIN_DESKTOP")))
	return value == "0" || value == "false" || value == "off"
}

func currentSessionID() uint32 {
	var session uint32
	if err := windows.ProcessIdToSessionId(windows.GetCurrentProcessId(), &session); err != nil {
		return 0
	}
	return session
}

// builtinDesktopAvailable reports whether the Agent can stream a signed-in
// user's screen right now, either directly or through a session helper.
func builtinDesktopAvailable() (bool, string) {
	if builtinDesktopDisabled() {
		return false, "disabled by SERVER_PANEL_BUILTIN_DESKTOP"
	}
	if currentSessionID() != 0 {
		if _, err := rfbserver.NewScreen(); err != nil {
			return false, err.Error()
		}
		return true, ""
	}
	session := windows.WTSGetActiveConsoleSessionId()
	if session == noConsoleSession {
		return false, "no user is signed in at the console"
	}
	var token windows.Token
	if err := windows.WTSQueryUserToken(session, &token); err != nil {
		return false, "no user is signed in at the console"
	}
	token.Close()
	return true, ""
}

func dialBuiltinDesktop(ctx context.Context) (net.Conn, error) {
	if builtinDesktopDisabled() {
		return nil, errors.New("built-in desktop is disabled")
	}
	if currentSessionID() != 0 {
		screen, err := rfbserver.NewScreen()
		if err != nil {
			return nil, err
		}
		agentSide, serverSide := net.Pipe()
		name, _ := os.Hostname()
		go func() { _ = rfbserver.Serve(context.Background(), serverSide, screen, name) }()
		return agentSide, nil
	}
	return spawnDesktopHelper(ctx)
}

// spawnDesktopHelper starts `agent desktop-helper` in the active console
// session (a session-0 service cannot see the user's desktop) and accepts its
// loopback connection after checking a one-time token.
func spawnDesktopHelper(ctx context.Context) (net.Conn, error) {
	session := windows.WTSGetActiveConsoleSessionId()
	if session == noConsoleSession {
		return nil, errors.New("no user is signed in at the console")
	}
	var token windows.Token
	if err := windows.WTSQueryUserToken(session, &token); err != nil {
		return nil, fmt.Errorf("query console user token: %w", err)
	}
	defer token.Close()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	defer listener.Close()
	secretBytes := make([]byte, 24)
	if _, err := rand.Read(secretBytes); err != nil {
		return nil, err
	}
	secret := hex.EncodeToString(secretBytes)
	executable, err := os.Executable()
	if err != nil {
		return nil, err
	}
	command := fmt.Sprintf(`"%s" desktop-helper --connect %s --token %s`, executable, listener.Addr().String(), secret)
	var environment *uint16
	if err := windows.CreateEnvironmentBlock(&environment, token, false); err == nil {
		defer windows.DestroyEnvironmentBlock(environment)
	}
	startup := windows.StartupInfo{Desktop: windows.StringToUTF16Ptr(`winsta0\default`)}
	startup.Cb = uint32(unsafe.Sizeof(startup))
	var process windows.ProcessInformation
	if err := windows.CreateProcessAsUser(token, nil, windows.StringToUTF16Ptr(command), nil, nil, false, windows.CREATE_NO_WINDOW|windows.CREATE_UNICODE_ENVIRONMENT, environment, nil, &startup, &process); err != nil {
		return nil, fmt.Errorf("start desktop helper: %w", err)
	}
	_ = windows.CloseHandle(process.Thread)
	defer windows.CloseHandle(process.Process)
	deadline := time.Now().Add(15 * time.Second)
	if until, ok := ctx.Deadline(); ok && until.Before(deadline) {
		deadline = until
	}
	_ = listener.(*net.TCPListener).SetDeadline(deadline)
	for {
		conn, err := listener.Accept()
		if err != nil {
			_ = windows.TerminateProcess(process.Process, 1)
			return nil, fmt.Errorf("desktop helper did not connect: %w", err)
		}
		_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
		line, readErr := bufio.NewReader(conn).ReadString('\n')
		_ = conn.SetReadDeadline(time.Time{})
		if readErr == nil && subtle.ConstantTimeCompare([]byte(strings.TrimSpace(line)), []byte(secret)) == 1 {
			return conn, nil
		}
		_ = conn.Close()
	}
}

// RunDesktopHelper is the user-session side of spawnDesktopHelper.
func RunDesktopHelper(args []string) error {
	flags := flag.NewFlagSet("desktop-helper", flag.ContinueOnError)
	address := flags.String("connect", "", "loopback address of the Agent")
	secret := flags.String("token", "", "one-time token")
	if err := flags.Parse(args); err != nil {
		return err
	}
	host, _, err := net.SplitHostPort(*address)
	if err != nil || host != "127.0.0.1" || *secret == "" {
		return errors.New("desktop-helper requires --connect 127.0.0.1:<port> and --token")
	}
	conn, err := net.DialTimeout("tcp", *address, 5*time.Second)
	if err != nil {
		return err
	}
	if _, err := conn.Write([]byte(*secret + "\n")); err != nil {
		_ = conn.Close()
		return err
	}
	screen, err := rfbserver.NewScreen()
	if err != nil {
		_ = conn.Close()
		return err
	}
	name, _ := os.Hostname()
	return rfbserver.Serve(context.Background(), conn, screen, name)
}
