package ai

// ProjectPromptForTest is projectPrompt for other packages' tests.
func ProjectPromptForTest(workspaces []Workspace, projects map[string]ProjectContext) string {
	return projectPrompt(workspaces, projects)
}
