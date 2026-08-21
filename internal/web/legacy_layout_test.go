package web

import (
	"bytes"
	"html/template"
	"strings"
	"testing"
)

func TestSettingsTemplateKeepsUserManagementPane(t *testing.T) {
	view := template.Must(template.New("settings").Parse(productionSettingsContent))
	var rendered bytes.Buffer
	if err := view.Execute(&rendered, map[string]any{}); err != nil {
		t.Fatalf("execute settings template: %v", err)
	}
	content, _, _, err := legacyParts(rendered.String())
	if err != nil {
		t.Fatalf("split settings template: %v", err)
	}
	if !strings.Contains(string(content), `data-settings-pane="users"`) {
		t.Fatal("settings content omits the user management pane")
	}
}
