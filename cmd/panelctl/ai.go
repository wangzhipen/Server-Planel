package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/signal"
	"strings"
)

// panelctl ai run (DA11): one AI task in a workspace from a script or CI,
// streamed as it works. It talks to the panel over HTTPS with an access
// token (AI assistant → MCP access tokens; the operate scope lets the run
// change things), not to the database, so it works from any machine.

const aiRunUsage = `usage: panelctl ai run --url https://panel:8443 [--workspace <id|hostId:/path>] [--permission-mode plan|default|auto] [--max-tokens N] [--output text|json] [--insecure] "task"
  The token comes from PANEL_AI_TOKEN (or --token-file); "-" as the task reads it from standard input.
  plan only reads; default puts each change on your "waiting for me" list in the panel; auto runs ordinary changes and still holds destructive ones.`

// errRunNotDone is a run that ended without finishing (exit code 3 for over
// budget, 1 otherwise).
type errRunNotDone struct{ status, message string }

func (e errRunNotDone) Error() string {
	if e.message != "" {
		return "AI run " + e.status + ": " + e.message
	}
	return "AI run " + e.status
}

func aiCommand(args []string, input io.Reader, output io.Writer) error {
	if len(args) == 0 || args[0] != "run" {
		return errors.New(aiRunUsage)
	}
	flags := flag.NewFlagSet("panelctl ai run", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	baseURL := flags.String("url", os.Getenv("PANEL_URL"), "panel address")
	tokenFile := flags.String("token-file", "", "file holding the access token")
	workspace := flags.String("workspace", "", "workspace id or hostId:/path")
	mode := flags.String("permission-mode", "plan", "plan, default or auto")
	maxTokens := flags.Int64("max-tokens", 0, "token limit of this run")
	format := flags.String("output", "text", "text or json")
	insecure := flags.Bool("insecure", false, "accept the panel's self-signed certificate")
	if err := flags.Parse(args[1:]); err != nil {
		return fmt.Errorf("%v\n%s", err, aiRunUsage)
	}
	token := strings.TrimSpace(os.Getenv("PANEL_AI_TOKEN"))
	if *tokenFile != "" {
		data, err := os.ReadFile(*tokenFile)
		if err != nil {
			return err
		}
		token = strings.TrimSpace(string(data))
	}
	prompt := strings.TrimSpace(strings.Join(flags.Args(), " "))
	if prompt == "-" {
		data, err := io.ReadAll(io.LimitReader(input, 80<<10))
		if err != nil {
			return err
		}
		prompt = strings.TrimSpace(string(data))
	}
	switch {
	case strings.TrimSpace(*baseURL) == "":
		return errors.New("--url or PANEL_URL is required\n" + aiRunUsage)
	case token == "":
		return errors.New("set PANEL_AI_TOKEN (or --token-file) to an access token from the panel\n" + aiRunUsage)
	case prompt == "":
		return errors.New("the task is empty\n" + aiRunUsage)
	case *format != "text" && *format != "json":
		return errors.New("--output is text or json")
	}
	body, _ := json.Marshal(map[string]any{"prompt": prompt, "workspace": *workspace, "permissionMode": *mode, "maxTokens": *maxTokens})
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(*baseURL, "/")+"/api/v8/ai/runs", bytes.NewReader(body))
	if err != nil {
		return err
	}
	request.Header.Set("Authorization", "Bearer "+token)
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Accept", "text/event-stream")
	transport := http.DefaultTransport.(*http.Transport).Clone()
	if *insecure {
		transport.TLSClientConfig = &tls.Config{InsecureSkipVerify: true} //nolint:gosec // the operator asked for it
	}
	response, err := (&http.Client{Transport: transport}).Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		text, _ := io.ReadAll(io.LimitReader(response.Body, 4096))
		return fmt.Errorf("panel answered %s: %s", response.Status, strings.TrimSpace(string(text)))
	}
	return followRun(response.Body, output, os.Stderr, *format == "json")
}

// followRun prints a run's stream: the answer to output, tool steps to
// progress, and in json mode only the final result.
func followRun(stream io.Reader, output, progress io.Writer, asJSON bool) error {
	scanner := bufio.NewScanner(stream)
	scanner.Buffer(make([]byte, 0, 64<<10), 8<<20)
	var result map[string]any
	wrote := false
	for scanner.Scan() {
		line := scanner.Text()
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		var event map[string]any
		if json.Unmarshal([]byte(strings.TrimSpace(strings.TrimPrefix(line, "data:"))), &event) != nil {
			continue
		}
		kind, _ := event["type"].(string)
		tool, _ := event["toolName"].(string)
		switch kind {
		case "delta":
			if text, _ := event["content"].(string); text != "" && !asJSON {
				fmt.Fprint(output, text)
				wrote = !strings.HasSuffix(text, "\n")
			}
		case "tool.started":
			if !asJSON && tool != "" {
				fmt.Fprintf(progress, "› %s\n", tool)
			}
		case "tool_result":
			if !asJSON && tool != "" {
				status, _ := event["status"].(string)
				fmt.Fprintf(progress, "  %s %s\n", map[bool]string{true: "✓", false: "·"}[status == "success"], tool+" "+status)
			}
		case "error":
			if text, _ := event["content"].(string); text != "" && !asJSON {
				fmt.Fprintln(progress, "error: "+text)
			}
		case "run.result":
			result = event
		}
	}
	if err := scanner.Err(); err != nil {
		return err
	}
	if wrote {
		fmt.Fprintln(output)
	}
	if result == nil {
		return errors.New("the stream ended without a result")
	}
	if asJSON {
		encoded, _ := json.MarshalIndent(result, "", "  ")
		fmt.Fprintln(output, string(encoded))
	}
	status, _ := result["status"].(string)
	if status != "done" {
		message, _ := result["error"].(string)
		return errRunNotDone{status: status, message: message}
	}
	return nil
}
