package main

import (
	"os"
	"strings"
	"testing"
)

// A test copy (--data-dir) found the running client by window class alone,
// so its second launch could hand a link, or an uninstall's quit request, to
// the installed client instead (found preparing the client smoke test, r392).
func TestTestCopiesFindOnlyTheirOwnWindow(t *testing.T) {
	data, err := os.ReadFile("main.go")
	if err != nil {
		t.Fatal(err)
	}
	source := strings.ReplaceAll(string(data), "\r\n", "\n")
	if strings.Contains(source, "procFindWindowW.Call(up(agentClass), 0)") {
		t.Fatal("the agent window is looked up by class alone")
	}
	if strings.Count(source, "procFindWindowW.Call(up(agentClass), up(agentTitle))") < 3 {
		t.Fatal("forwarding, closing and waiting must all look up the instance's own title")
	}
	if !strings.Contains(source, "createWindow(0, agentClass, agentTitle,") {
		t.Fatal("the agent window must carry the instance's title")
	}
	copyBlock := source[strings.Index(source, "if dataDirVal != \"\" {\n\t\tfolder, _ := filepath.Abs(dataDirVal)"):]
	copyBlock = copyBlock[:strings.Index(copyBlock, "\n\t}\n")]
	if !strings.Contains(copyBlock, "agentTitle += ") {
		t.Fatal("a test copy must give its agent window its own title")
	}
}
