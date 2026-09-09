// Command v8onlygate prevents deprecated V4/V6/V7 transports and old adapter
// symbols from returning to the shipped V8 runtime source tree.
package main

import (
	"fmt"
	"os"

	"github.com/dapenginfo/server-panel-v4/internal/runtimecontract"
)

func main() {
	report, err := runtimecontract.ScanV8OnlyRuntime(".")
	if err != nil {
		fmt.Fprintln(os.Stderr, "v8-only gate: ERROR:", err)
		os.Exit(2)
	}
	fmt.Println(runtimecontract.FormatV8OnlyReport(report))
	if !report.OK() {
		os.Exit(1)
	}
}
