package k8s

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/gorilla/websocket"
)

// The API server's WebSocket stream protocol: every binary message starts
// with a channel byte. It has been served for exec and attach since long
// before kubectl switched to it, so no SPDY client is needed.
const (
	streamProtocol = "v4.channel.k8s.io"
	channelStdin   = 0
	channelStdout  = 1
	channelStderr  = 2
	channelError   = 3
	channelResize  = 4
)

// shellCommand prefers bash and falls back to sh.
var shellCommand = []string{"/bin/sh", "-c", "if command -v bash >/dev/null 2>&1; then exec bash; else exec sh; fi"}

// TerminalInput opens a terminal in a container: exec into it, or (Debug)
// attach to a new ephemeral debug container next to it.
type TerminalInput struct {
	Namespace string
	Pod       string
	Container string
	Debug     bool
	Image     string // debug image; busybox by default
}

// Terminal is an open container stream.
type Terminal struct {
	conn      *websocket.Conn
	Container string
	writeMu   sync.Mutex
}

// OpenTerminal starts the session as the user; the cluster's RBAC decides
// (pods/exec, pods/attach, pods/ephemeralcontainers).
func (s *Service) OpenTerminal(ctx context.Context, user hosts.User, clusterID string, input TerminalInput) (*Terminal, error) {
	cluster, err := s.Cluster(ctx, user, clusterID)
	if err != nil {
		return nil, err
	}
	if !segment.MatchString(input.Namespace) || !segment.MatchString(input.Pod) || (input.Container != "" && !segment.MatchString(input.Container)) {
		return nil, ErrInvalid
	}
	if user.Role == RoleReadOnly {
		return nil, fmt.Errorf("%w: read-only users cannot open container terminals", ErrDenied)
	}
	if SystemNamespaces[input.Namespace] && user.Role != RoleAdmin {
		return nil, fmt.Errorf("%w: system namespaces are administrator-only", ErrDenied)
	}
	client, err := s.client(ctx, cluster)
	if err != nil {
		return nil, err
	}
	as := s.Identity(ctx, user)
	pods, _ := LookupResource("pods")
	query := url.Values{"stdin": {"true"}, "stdout": {"true"}, "stderr": {"true"}, "tty": {"true"}}
	path := pods.Path(input.Namespace, input.Pod)
	container := input.Container
	if input.Debug {
		container, err = s.addDebugContainer(ctx, client, as, input)
		if err != nil {
			return nil, err
		}
		path += "/attach"
	} else {
		path += "/exec"
		for _, part := range shellCommand {
			query.Add("command", part)
		}
	}
	if container != "" {
		query.Set("container", container)
	}
	conn, err := client.WebSocket(ctx, Request{Path: path, Query: query, As: as}, []string{streamProtocol})
	if err != nil {
		s.audit(ctx, user, "k8s.terminal.open", cluster, "failed", fmt.Sprintf("%s/%s %s: %v", input.Namespace, input.Pod, container, translate(err)))
		return nil, translate(err)
	}
	mode := "exec"
	if input.Debug {
		mode = "debug"
	}
	s.audit(ctx, user, "k8s.terminal.open", cluster, "success", fmt.Sprintf("%s %s/%s %s", mode, input.Namespace, input.Pod, container))
	return &Terminal{conn: conn, Container: container}, nil
}

// addDebugContainer adds an ephemeral container that shares the target
// container's processes and waits until it runs.
func (s *Service) addDebugContainer(ctx context.Context, client *Client, as *Identity, input TerminalInput) (string, error) {
	image := strings.TrimSpace(input.Image)
	if image == "" {
		image = "busybox:1.36"
	}
	if !validImage(image) {
		return "", ErrInvalid
	}
	suffix := make([]byte, 3)
	_, _ = rand.Read(suffix)
	name := "debugger-" + hex.EncodeToString(suffix)
	container := map[string]any{"name": name, "image": image, "stdin": true, "tty": true, "terminationMessagePolicy": "File"}
	if input.Container != "" {
		container["targetContainerName"] = input.Container
	}
	body, _ := json.Marshal(map[string]any{"spec": map[string]any{"ephemeralContainers": []any{container}}})
	pods, _ := LookupResource("pods")
	path := pods.Path(input.Namespace, input.Pod)
	if err := client.Do(ctx, Request{Method: "PATCH", Path: path + "/ephemeralcontainers", Body: body, ContentType: "application/strategic-merge-patch+json", As: as}, nil); err != nil {
		return "", fmt.Errorf("无法添加调试容器（需要 K8s 1.25+ 和 pods/ephemeralcontainers 权限）：%w", translate(err))
	}
	deadline := time.Now().Add(90 * time.Second)
	for time.Now().Before(deadline) {
		var pod map[string]any
		if err := client.Do(ctx, Request{Path: path, As: as}, &pod); err == nil {
			statuses, _ := dig(pod, "status", "ephemeralContainerStatuses").([]any)
			for _, entry := range statuses {
				status, _ := entry.(map[string]any)
				if status["name"] != name {
					continue
				}
				if dig(status, "state", "running") != nil {
					return name, nil
				}
				if reason := str(status, "state", "waiting", "reason"); reason == "ErrImagePull" || reason == "ImagePullBackOff" || reason == "InvalidImageName" {
					return "", fmt.Errorf("%w: 调试镜像 %s 拉取失败（%s）", ErrNotReady, image, reason)
				}
			}
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(time.Second):
		}
	}
	return "", fmt.Errorf("%w: 调试容器没有在 90 秒内启动", ErrNotReady)
}

// TerminalMessage is what the browser sends: input or a resize.
type TerminalMessage struct {
	Type string `json:"type"` // input | resize
	Data string `json:"data,omitempty"`
	Cols int    `json:"cols,omitempty"`
	Rows int    `json:"rows,omitempty"`
}

// Write sends keystrokes.
func (t *Terminal) Write(data []byte) error {
	t.writeMu.Lock()
	defer t.writeMu.Unlock()
	return t.conn.WriteMessage(websocket.BinaryMessage, append([]byte{channelStdin}, data...))
}

// Resize sets the terminal size.
func (t *Terminal) Resize(cols, rows int) error {
	if cols <= 0 || rows <= 0 || cols > 1000 || rows > 1000 {
		return nil
	}
	payload, _ := json.Marshal(map[string]int{"Width": cols, "Height": rows})
	t.writeMu.Lock()
	defer t.writeMu.Unlock()
	return t.conn.WriteMessage(websocket.BinaryMessage, append([]byte{channelResize}, payload...))
}

// Read returns the next output chunk; done is set with the exit message
// once the process ends.
func (t *Terminal) Read() (output []byte, done bool, message string, err error) {
	for {
		_, data, err := t.conn.ReadMessage()
		if err != nil {
			if websocket.IsCloseError(err, websocket.CloseNormalClosure) {
				return nil, true, "", nil
			}
			return nil, true, "", err
		}
		if len(data) == 0 {
			continue
		}
		switch data[0] {
		case channelStdout, channelStderr:
			if len(data) > 1 {
				return data[1:], false, "", nil
			}
		case channelError:
			if len(data) > 1 {
				return nil, true, exitMessage(data[1:]), nil
			}
		}
	}
}

func (t *Terminal) Close() error { return t.conn.Close() }

// exitMessage turns the final Status into a short text.
func exitMessage(data []byte) string {
	var status struct {
		Status  string `json:"status"`
		Message string `json:"message"`
		Reason  string `json:"reason"`
		Details struct {
			Causes []struct {
				Reason  string `json:"reason"`
				Message string `json:"message"`
			} `json:"causes"`
		} `json:"details"`
	}
	if json.Unmarshal(data, &status) != nil {
		return strings.TrimSpace(string(data))
	}
	if status.Status == "Success" {
		return "exit 0"
	}
	for _, cause := range status.Details.Causes {
		if cause.Reason == "ExitCode" {
			return "exit " + cause.Message
		}
	}
	return status.Message
}

// LogOptions select a container log.
type LogOptions struct {
	Namespace  string
	Pod        string
	Container  string
	Previous   bool
	Follow     bool
	Timestamps bool
	TailLines  int
	LimitBytes int64
	Since      time.Duration
}

// Logs streams a container log as the user (pods/log permission).
func (s *Service) Logs(ctx context.Context, user hosts.User, clusterID string, options LogOptions) (io.ReadCloser, error) {
	cluster, err := s.Cluster(ctx, user, clusterID)
	if err != nil {
		return nil, err
	}
	if !segment.MatchString(options.Namespace) || !segment.MatchString(options.Pod) || (options.Container != "" && !segment.MatchString(options.Container)) {
		return nil, ErrInvalid
	}
	client, err := s.client(ctx, cluster)
	if err != nil {
		return nil, err
	}
	query := url.Values{}
	if options.Container != "" {
		query.Set("container", options.Container)
	}
	if options.Previous {
		query.Set("previous", "true")
	}
	if options.Follow {
		query.Set("follow", "true")
	}
	if options.Timestamps {
		query.Set("timestamps", "true")
	}
	if options.TailLines > 0 {
		query.Set("tailLines", strconv.Itoa(min(options.TailLines, 100000)))
	}
	if options.LimitBytes > 0 {
		query.Set("limitBytes", strconv.FormatInt(options.LimitBytes, 10))
	}
	if options.Since > 0 {
		query.Set("sinceSeconds", strconv.Itoa(int(options.Since.Seconds())))
	}
	pods, _ := LookupResource("pods")
	body, err := client.Stream(ctx, Request{Path: pods.Path(options.Namespace, options.Pod) + "/log", Query: query, As: s.Identity(ctx, user)})
	if err != nil {
		return nil, translate(err)
	}
	return body, nil
}
