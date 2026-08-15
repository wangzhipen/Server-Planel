// panelctl provides local-only V4 administration without weakening HTTP authentication.
package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"github.com/dapenginfo/server-panel-v4/internal/agent"
	"github.com/dapenginfo/server-panel-v4/internal/auth"
	"github.com/dapenginfo/server-panel-v4/internal/migration"
	"io"
	"os"
	"strings"
)

func main() {
	if err := run(os.Args[1:], os.Stdin, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
func run(args []string, input io.Reader, output io.Writer) error {
	flags := flag.NewFlagSet("panelctl", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	dbPath := flags.String("db", os.Getenv("PANEL_V4_DB_PATH"), "isolated V4 SQLite database path")
	if err := flags.Parse(args); err != nil {
		return err
	}
	args = flags.Args()
	if strings.TrimSpace(*dbPath) == "" {
		return errors.New("--db or PANEL_V4_DB_PATH is required for local administrative commands")
	}
	if len(args) < 2 {
		return errors.New("usage: panelctl [--db path] admin create --username name | agent enrollment create")
	}
	switch args[0] + " " + args[1] {
	case "admin create":
		return adminCreate(args[2:], *dbPath, input, output)
	case "agent enrollment":
		if len(args) < 3 || args[2] != "create" {
			return errors.New("usage: panelctl [--db path] agent enrollment create")
		}
		return enrollmentCreate(args[3:], *dbPath, output)
	default:
		return errors.New("unsupported command")
	}
}
func open(path string) (*migration.Service, error) {
	if path == "" {
		path = "data/v4-panel.db"
	}
	return migration.Open(path)
}
func adminCreate(args []string, path string, input io.Reader, output io.Writer) error {
	f := flag.NewFlagSet("admin create", flag.ContinueOnError)
	f.SetOutput(io.Discard)
	username := f.String("username", "", "username")
	if err := f.Parse(args); err != nil {
		return err
	}
	if strings.TrimSpace(*username) == "" {
		return errors.New("username is required")
	}
	m, err := open(path)
	if err != nil {
		return err
	}
	defer m.Close()
	service := auth.NewService(auth.NewSQLiteStore(m.Database()), 0)
	exists, err := service.AdminExists(context.Background(), *username)
	if err != nil {
		return err
	}
	if exists {
		_, err = fmt.Fprintln(output, "admin already exists")
		return err
	}
	password, err := readSecret(input)
	if err != nil {
		return err
	}
	created, err := service.BootstrapAdmin(context.Background(), *username, password)
	if err != nil {
		return err
	}
	if created {
		_, err = fmt.Fprintln(output, "admin created")
	}
	return err
}
func enrollmentCreate(args []string, path string, output io.Writer) error {
	f := flag.NewFlagSet("agent enrollment create", flag.ContinueOnError)
	f.SetOutput(io.Discard)
	if err := f.Parse(args); err != nil {
		return err
	}
	m, err := open(path)
	if err != nil {
		return err
	}
	defer m.Close()
	token, _, err := agent.NewRepository(m.Database()).IssueEnrollment(context.Background(), "panelctl", 0)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(output, token)
	return err
}
func readSecret(input io.Reader) (string, error) {
	value, err := bufio.NewReader(input).ReadString('\n')
	if err != nil && !(errors.Is(err, io.EOF) && value != "") {
		return "", err
	}
	value = strings.TrimSuffix(value, "\n")
	value = strings.TrimSuffix(value, "\r")
	if value == "" {
		return "", fmt.Errorf("secret is required")
	}
	return value, nil
}
