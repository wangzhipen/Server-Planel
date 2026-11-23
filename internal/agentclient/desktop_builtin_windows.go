//go:build windows

package agentclient

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"strings"
	"time"
	"unicode/utf16"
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

// builtinDesktopAvailable reports whether the Agent can stream the console
// screen right now, either directly or through a session helper. Running as
// SYSTEM the helper also shows the sign-in screen, so no one needs to be
// signed in.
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
		return false, "no console session is attached"
	}
	if runningAsSystem() {
		return true, ""
	}
	var token windows.Token
	if err := windows.WTSQueryUserToken(session, &token); err != nil {
		return false, "no user is signed in at the console"
	}
	token.Close()
	return true, ""
}

func runningAsSystem() bool {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	return err == nil && user.User.Sid.IsWellKnown(windows.WinLocalSystemSid)
}

// helperToken returns a primary token for the helper in the console session:
// a copy of the Agent's own SYSTEM token moved into that session (it can open
// the sign-in and UAC desktops), else the signed-in user's token.
func helperToken(session uint32) (windows.Token, error) {
	if runningAsSystem() {
		var own windows.Token
		if err := windows.OpenProcessToken(windows.CurrentProcess(), windows.TOKEN_DUPLICATE|windows.TOKEN_QUERY|windows.TOKEN_ASSIGN_PRIMARY|windows.TOKEN_ADJUST_SESSIONID|windows.TOKEN_ADJUST_DEFAULT, &own); err == nil {
			var token windows.Token
			err = windows.DuplicateTokenEx(own, windows.MAXIMUM_ALLOWED, nil, windows.SecurityImpersonation, windows.TokenPrimary, &token)
			own.Close()
			if err == nil {
				if err = windows.SetTokenInformation(token, windows.TokenSessionId, (*byte)(unsafe.Pointer(&session)), uint32(unsafe.Sizeof(session))); err == nil {
					return token, nil
				}
				token.Close()
			}
		}
	}
	var token windows.Token
	if err := windows.WTSQueryUserToken(session, &token); err != nil {
		return 0, fmt.Errorf("query console user token: %w", err)
	}
	return token, nil
}

func dialBuiltinDesktop(ctx context.Context) (net.Conn, error) {
	if builtinDesktopDisabled() {
		return nil, errors.New("built-in desktop is disabled")
	}
	if currentSessionID() != 0 {
		screen, err := rfbserver.NewFollowingScreen()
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
	return spawnDesktopHelperMode(ctx, false)
}

func spawnDesktopHelperMode(ctx context.Context, clipboard bool) (net.Conn, error) {
	session := windows.WTSGetActiveConsoleSessionId()
	if session == noConsoleSession {
		return nil, errors.New("no console session is attached")
	}
	token, err := helperToken(session)
	if err != nil {
		return nil, err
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
	command := fmt.Sprintf(`"%s" desktop-helper --connect %s`, executable, listener.Addr().String())
	if clipboard {
		command += " --clipboard-files"
	}
	var envBlock *uint16
	var rawEnv []uint16
	if err := windows.CreateEnvironmentBlock(&envBlock, token, false); err == nil {
		defer windows.DestroyEnvironmentBlock(envBlock)
		rawEnv = appendEnvUTF16(envBlock, "SP_DESKTOP_HELPER_TOKEN="+secret)
	} else {
		rawEnv = appendEnvUTF16(nil, "SP_DESKTOP_HELPER_TOKEN="+secret)
	}
	var environment *uint16
	if len(rawEnv) > 0 {
		environment = &rawEnv[0]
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
	tokenBuf := make([]byte, len(secret)+1)
	for {
		conn, err := listener.Accept()
		if err != nil {
			_ = windows.TerminateProcess(process.Process, 1)
			return nil, fmt.Errorf("desktop helper did not connect: %w", err)
		}
		_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
		_, readErr := io.ReadFull(conn, tokenBuf)
		_ = conn.SetReadDeadline(time.Time{})
		if readErr == nil && tokenBuf[len(secret)] == '\n' && subtle.ConstantTimeCompare(tokenBuf[:len(secret)], []byte(secret)) == 1 {
			return conn, nil
		}
		_ = conn.Close()
	}
}

// appendEnvUTF16 copies a Windows CreateEnvironmentBlock (double-NUL-terminated
// UTF-16LE) and appends one KEY=VALUE entry without exposing secrets on argv.
func appendEnvUTF16(block *uint16, extra string) []uint16 {
	var out []uint16
	if block != nil {
		const maxUnits = 1 << 20
		ptr := unsafe.Slice(block, maxUnits)
		for i := 0; i+1 < len(ptr); i++ {
			if ptr[i] == 0 && ptr[i+1] == 0 {
				if i > 0 {
					out = append(out, ptr[:i+1]...)
				}
				break
			}
		}
	}
	out = append(out, utf16.Encode([]rune(extra))...)
	out = append(out, 0, 0)
	return out
}

// RunDesktopHelper is the user-session side of spawnDesktopHelper.
func RunDesktopHelper(args []string) error {
	flags := flag.NewFlagSet("desktop-helper", flag.ContinueOnError)
	address := flags.String("connect", "", "loopback address of the Agent")
	secret := flags.String("token", "", "one-time token (deprecated; prefer SP_DESKTOP_HELPER_TOKEN)")
	clipboard := flags.Bool("clipboard-files", false, "bounded file clipboard IPC")
	if err := flags.Parse(args); err != nil {
		return err
	}
	token := strings.TrimSpace(os.Getenv("SP_DESKTOP_HELPER_TOKEN"))
	if token == "" {
		token = strings.TrimSpace(*secret)
	}
	host, _, err := net.SplitHostPort(*address)
	if err != nil || host != "127.0.0.1" || token == "" {
		return errors.New("desktop-helper requires --connect 127.0.0.1:<port> and SP_DESKTOP_HELPER_TOKEN")
	}
	conn, err := net.DialTimeout("tcp", *address, 5*time.Second)
	if err != nil {
		return err
	}
	if _, err := conn.Write([]byte(token + "\n")); err != nil {
		_ = conn.Close()
		return err
	}
	screen, err := rfbserver.NewFollowingScreen()
	if err != nil {
		_ = conn.Close()
		return fmt.Errorf("open screen: %w", err)
	}
	if *clipboard {
		defer conn.Close()
		defer screen.Close()
		conn.SetDeadline(time.Now().Add(10 * time.Second))
		var request struct {
			Action string   `json:"action"`
			Paths  []string `json:"paths"`
		}
		decoder := json.NewDecoder(io.LimitReader(conn, 64<<10))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&request); err != nil {
			return errors.New("invalid clipboard request")
		}
		board := screen.(interface {
			FilesClipboard() ([]string, error)
			SetFilesClipboard([]string) error
		})
		var paths []string
		switch request.Action {
		case "read":
			paths, err = board.FilesClipboard()
		case "write":
			err = board.SetFilesClipboard(request.Paths)
		default:
			err = errors.New("invalid clipboard operation")
		}
		answer := map[string]any{"success": err == nil, "paths": paths}
		if err != nil {
			answer["error"] = "Windows file clipboard unavailable"
		}
		return json.NewEncoder(conn).Encode(answer)
	}
	own := currentSessionID()
	log.Printf("desktop helper started: session %d, system %v", own, runningAsSystem())
	// When another session takes the console (fast user switching, a user
	// signing in on a new session) this helper sees a stale screen; ending
	// the stream lets the viewer reconnect to the new console session.
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		for ctx.Err() == nil {
			time.Sleep(2 * time.Second)
			if active := windows.WTSGetActiveConsoleSessionId(); active != noConsoleSession && active != own {
				log.Printf("console moved to session %d; ending the stream", active)
				cancel()
				return
			}
		}
	}()
	name, _ := os.Hostname()
	err = rfbserver.Serve(ctx, conn, screen, name)
	log.Printf("desktop helper finished: %v", err)
	return err
}

func nativeClipboardFiles(ctx context.Context, action string, paths []string) ([]string, error) {
	conn, err := spawnDesktopHelperMode(ctx, true)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	deadline := time.Now().Add(10 * time.Second)
	if until, ok := ctx.Deadline(); ok && until.Before(deadline) {
		deadline = until
	}
	conn.SetDeadline(deadline)
	if err := json.NewEncoder(conn).Encode(map[string]any{"action": action, "paths": paths}); err != nil {
		return nil, err
	}
	var result struct {
		Success bool     `json:"success"`
		Paths   []string `json:"paths"`
		Error   string   `json:"error"`
	}
	if err := json.NewDecoder(io.LimitReader(conn, 64<<10)).Decode(&result); err != nil {
		return nil, err
	}
	if !result.Success {
		return nil, errors.New("Windows file clipboard unavailable")
	}
	return result.Paths, nil
}
