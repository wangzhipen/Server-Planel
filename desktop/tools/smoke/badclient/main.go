// Command badclient stands in for a client release that cannot start. The
// update test (tools/smoke/update-e2e.mjs) offers it as a signed update and
// expects the client to switch to it, see it end and go back by itself.
package main

import "os"

func main() { os.Exit(3) }
