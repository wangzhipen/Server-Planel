package api

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// Messages the server writes only in Chinese reach English readers through
// the frontend's list in frontend/src/errors/server-messages.ts; a new one
// must be added there.
func TestChineseServerMessagesHaveEnglish(t *testing.T) {
	list, err := os.ReadFile(filepath.Join("..", "..", "frontend", "src", "errors", "server-messages.ts"))
	if err != nil {
		t.Skip("frontend sources are not here")
	}
	known := string(list)
	cjk := regexp.MustCompile(`[\p{Han}]`)
	english := regexp.MustCompile(`[A-Za-z]{4,}`)
	patterns := []*regexp.Regexp{
		regexp.MustCompile(`"message":\s*"([^"]*)"`),
		regexp.MustCompile(`(?:errors\.New|fmt\.Errorf)\("([^"]*)"`),
	}
	missing := map[string]string{}
	_ = filepath.WalkDir(filepath.Join(".."), func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		source, _ := os.ReadFile(path)
		for _, pattern := range patterns {
			for _, match := range pattern.FindAllStringSubmatch(string(source), -1) {
				message := match[1]
				if !cjk.MatchString(message) || english.MatchString(message) {
					continue
				}
				if strings.Contains(known, `["`+message+`"`) || strings.Contains(known, `["`+message+`%s"`) {
					continue
				}
				missing[message] = path
			}
		}
		return nil
	})
	for message, path := range missing {
		t.Errorf("%s: %q has no English in server-messages.ts", path, message)
	}
}
