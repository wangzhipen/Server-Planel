package transfer

import (
	"errors"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agenttunnel"
)

// transferAttempts is how many times one start or resume runs the relay
// before the task stays interrupted for the user to continue.
const transferAttempts = 3

var transferRetryDelay = 3 * time.Second

// permanentFailures are Agent answers a retry cannot change.
var permanentFailures = []string{
	"already exists", "exceeds maximum", "denied", "not a regular file", "open failed",
	"permission", "changed", "truncated", "invalid", "checksum mismatch", "cannot keep",
	"unsupported", "access",
}

func retriable(err error) bool {
	if err == nil {
		return false
	}
	text := strings.ToLower(err.Error())
	for _, permanent := range permanentFailures {
		if strings.Contains(text, permanent) {
			return false
		}
	}
	return true
}

// describeFailure is the reason saved on the task: the Agent's own words
// without the relay's generic suffix.
func describeFailure(err error) string {
	if err == nil {
		return ""
	}
	text := err.Error()
	text = strings.TrimSuffix(text, ": "+agenttunnel.ErrRelayInterrupted.Error())
	if errors.Is(err, agenttunnel.ErrRelayInterrupted) && text == agenttunnel.ErrRelayInterrupted.Error() {
		text = "the connection to an Agent was interrupted"
	}
	text = strings.TrimSpace(text)
	if len(text) > 300 {
		text = text[:300]
	}
	// B4-09: Agents before r413 left a partial file under the real name when
	// a transfer broke off, and the retry then stopped here with no way out.
	if strings.Contains(strings.ToLower(text), "already exists") {
		text += "。目标位置已有同名文件（可能是之前中断的传输留下的半个文件）：删除或改名后点「继续」，或换一个目标路径重新传输。A file with this name is already at the destination (possibly half a file from an interrupted transfer): delete or rename it, then continue, or send to another path."
	}
	return text
}
