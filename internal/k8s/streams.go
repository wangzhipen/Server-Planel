package k8s

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/url"
	"strings"

	"github.com/gorilla/websocket"
)

// execStream runs a command in a container without a terminal, feeding
// stdin when given and copying stdout to out. A failing command returns
// its exit status and the start of its stderr.
//
// The v4 stream protocol cannot close stdin, so commands that read stdin
// must stop on their own (for example "head -c N | tar x").
func execStream(ctx context.Context, client *Client, as *Identity, namespace, pod, container string, command []string, stdin io.Reader, out io.Writer) error {
	query := url.Values{"stdout": {"true"}, "stderr": {"true"}}
	if stdin != nil {
		query.Set("stdin", "true")
	}
	for _, part := range command {
		query.Add("command", part)
	}
	if container != "" {
		query.Set("container", container)
	}
	pods, _ := LookupResource("pods")
	conn, err := client.WebSocket(ctx, Request{Path: pods.Path(namespace, pod) + "/exec", Query: query, As: as}, []string{streamProtocol})
	if err != nil {
		return translate(err)
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	writeErr := make(chan error, 1)
	if stdin != nil {
		go func() {
			buffer := make([]byte, 32<<10)
			for {
				n, err := stdin.Read(buffer)
				if n > 0 {
					if werr := conn.WriteMessage(websocket.BinaryMessage, append([]byte{channelStdin}, buffer[:n]...)); werr != nil {
						writeErr <- werr
						return
					}
				}
				if err == io.EOF {
					writeErr <- nil
					return
				}
				if err != nil {
					writeErr <- err
					return
				}
			}
		}()
	}
	var stderr bytes.Buffer
	status := ""
	for {
		_, data, err := conn.ReadMessage()
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if websocket.IsCloseError(err, websocket.CloseNormalClosure) || status != "" {
				break
			}
			return fmt.Errorf("the stream from %s/%s ended: %w", namespace, pod, err)
		}
		if len(data) == 0 {
			continue
		}
		switch data[0] {
		case channelStdout:
			if out != nil {
				if _, err := out.Write(data[1:]); err != nil {
					return err
				}
			}
		case channelStderr:
			if stderr.Len() < 4<<10 {
				stderr.Write(data[1:])
			}
		case channelError:
			status = exitMessage(data[1:])
		}
	}
	if stdin != nil {
		select {
		case err := <-writeErr:
			if err != nil && status == "" {
				return err
			}
		default:
		}
	}
	if status != "" && status != "exit 0" {
		message := strings.TrimSpace(stderr.String())
		if len(message) > 600 {
			message = message[:600]
		}
		return fmt.Errorf("%s in %s/%s: %s", status, namespace, pod, message)
	}
	return nil
}
