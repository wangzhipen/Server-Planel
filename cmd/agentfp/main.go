// Command agentfp prints a fingerprint of the Go source the Linux Agent and
// Docker broker are built from: every non-test Go file of the module's own
// packages they import, plus go.mod, go.sum and the Go version. The release
// build stamps it into the binaries, so the panel can tell whether a host's
// Agent runs the same code as the release even when the version differs.
package main

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
)

func main() {
	command := exec.Command("go", "list", "-deps", "-f", `{{if not .Standard}}{{.ImportPath}}|{{with .Module}}{{.Path}}{{end}}|{{.Dir}}|{{join .GoFiles ","}}|{{join .CgoFiles ","}}{{end}}`, "./cmd/agent", "./cmd/docker-broker")
	command.Env = append(os.Environ(), "GOOS=linux", "GOARCH=amd64")
	command.Stderr = os.Stderr
	output, err := command.Output()
	if err != nil {
		fmt.Fprintln(os.Stderr, "agentfp:", err)
		os.Exit(1)
	}
	module := strings.TrimSpace(run("go", "list", "-m"))
	files := []string{}
	scanner := bufio.NewScanner(bytes.NewReader(output))
	for scanner.Scan() {
		parts := strings.Split(scanner.Text(), "|")
		if len(parts) != 5 || !strings.HasPrefix(parts[1], module) {
			continue // other modules are pinned by go.sum
		}
		for _, list := range parts[3:] {
			for _, name := range strings.Split(list, ",") {
				if name != "" {
					files = append(files, filepath.Join(parts[2], name))
				}
			}
		}
	}
	root, _ := os.Getwd()
	sort.Strings(files)
	hash := sha256.New()
	fmt.Fprintf(hash, "go %s\n", runtime.Version())
	for _, name := range append([]string{"go.mod", "go.sum"}, files...) {
		path := name
		if !filepath.IsAbs(path) {
			path = filepath.Join(root, path)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			fmt.Fprintln(os.Stderr, "agentfp:", err)
			os.Exit(1)
		}
		relative, _ := filepath.Rel(root, path)
		fmt.Fprintf(hash, "%s %d\n", filepath.ToSlash(relative), len(data))
		hash.Write(bytes.ReplaceAll(data, []byte("\r\n"), []byte("\n")))
	}
	fmt.Println(hex.EncodeToString(hash.Sum(nil)))
}

func run(name string, args ...string) string {
	output, err := exec.Command(name, args...).Output()
	if err != nil {
		fmt.Fprintln(os.Stderr, "agentfp:", err)
		os.Exit(1)
	}
	return string(output)
}
