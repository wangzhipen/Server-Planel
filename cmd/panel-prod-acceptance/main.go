package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"strings"

	"github.com/dapenginfo/server-panel-v4/acceptance/prodcheck"
)

func main() {
	modulesArg := flag.String("modules", "", "comma-separated explicit modules; required (never defaults to all)")
	commitArg := flag.String("source-commit", "", "source commit represented by the prepared plan")
	flag.Parse()

	modules, err := prodcheck.ParseModules(*modulesArg)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	if _, err = prodcheck.BuildPlan(modules); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	commit := strings.TrimSpace(*commitArg)
	report := (prodcheck.Runner{}).Run(context.Background(), prodcheck.RunOptions{
		RunID:        "offline-plan",
		SourceCommit: commit,
		Modules:      modules,
	}, nil)
	if err = prodcheck.WriteEvidence(os.Stdout, report); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
