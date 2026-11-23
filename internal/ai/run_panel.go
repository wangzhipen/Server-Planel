package ai

import (
	"context"
	"sort"
	"strings"
)

// The chat's side panel (AG5): what the conversation's latest run is doing
// and every file its runs changed, folded into one row per file, so a page
// load shows what the live events would have built up.

// PanelFile is one changed file, with all the runs' changes to it folded.
type PanelFile struct {
	WorkspaceID string `json:"workspaceId"`
	Path        string `json:"path"`
	// Kind is A (added), M (modified), D (deleted) or R (moved to ToPath).
	Kind      string   `json:"kind"`
	ToPath    string   `json:"toPath,omitempty"`
	Added     int      `json:"added"`
	Removed   int      `json:"removed"`
	ChangeIDs []string `json:"changeIds"`
	UpdatedAt string   `json:"updatedAt"`
}

// RunPanel is the side panel's data for one conversation.
type RunPanel struct {
	Run         *RunRecord  `json:"run,omitempty"`
	Runs        int         `json:"runs"`
	Compactions int         `json:"compactions"`
	Files       []PanelFile `json:"files"`
	Added       int         `json:"added"`
	Removed     int         `json:"removed"`
	Workspaces  []Workspace `json:"workspaces"`
	// Agents are the latest run's sub-agents (DA5).
	Agents []SubAgentView `json:"agents"`
	// Staged counts the conversation's edits waiting for review (DA7).
	Staged int `json:"staged"`
}

// ConversationPanel gathers the side panel for the user's conversation.
func (s *Service) ConversationPanel(ctx context.Context, userID, conversationID string) (RunPanel, error) {
	panel := RunPanel{Files: []PanelFile{}, Workspaces: []Workspace{}, Agents: []SubAgentView{}}
	conversationID = strings.TrimSpace(conversationID)
	if !s.runsStored() || conversationID == "" {
		return panel, nil
	}
	rows, err := s.db.QueryContext(ctx, `SELECT `+runColumns+` FROM ai_runs WHERE user_id=? AND conversation_id=? ORDER BY started_at DESC LIMIT 200`, userID, conversationID)
	if err != nil {
		return panel, err
	}
	runIDs := []string{}
	for rows.Next() {
		record, err := scanRun(rows)
		if err != nil {
			rows.Close()
			return panel, err
		}
		if panel.Run == nil {
			record.Live = s.liveRun(record.ID)
			latest := record
			panel.Run = &latest
		}
		runIDs = append(runIDs, record.ID)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return panel, err
	}
	panel.Runs = len(runIDs)
	if panel.Run == nil {
		return panel, nil
	}
	_ = s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM ai_run_checkpoints WHERE run_id=? AND user_id=?`, panel.Run.ID, userID).Scan(&panel.Compactions)
	for _, agent := range s.SubAgents(userID, conversationID) {
		if agent.RunID == panel.Run.ID {
			panel.Agents = append(panel.Agents, agent)
		}
	}
	if !s.extensions() {
		return panel, nil
	}
	placeholders := strings.TrimSuffix(strings.Repeat("?,", len(runIDs)), ",")
	args := []any{userID}
	for _, id := range runIDs {
		args = append(args, id)
	}
	changeRows, err := s.db.QueryContext(ctx, `SELECT `+wsChangeColumns+` FROM ai_ws_changes WHERE user_id=? AND reverted=0 AND run_id IN (`+placeholders+`) ORDER BY created_at, id LIMIT 5000`, args...)
	if err != nil {
		return panel, err
	}
	changes := []WorkspaceChange{}
	for changeRows.Next() {
		change, err := scanWorkspaceChange(changeRows)
		if err != nil {
			changeRows.Close()
			return panel, err
		}
		changes = append(changes, change)
	}
	changeRows.Close()
	if err := changeRows.Err(); err != nil {
		return panel, err
	}
	workspaces := map[string]bool{}
	gone := map[string]bool{}
	for _, file := range foldChanges(changes) {
		if !workspaces[file.WorkspaceID] && !gone[file.WorkspaceID] {
			if ws, err := s.Workspace(ctx, userID, file.WorkspaceID); err == nil {
				workspaces[file.WorkspaceID] = true
				panel.Workspaces = append(panel.Workspaces, ws)
			} else {
				// A worktree that was merged or thrown away (DA10): its
				// files are no longer anywhere to open or undo.
				gone[file.WorkspaceID] = true
			}
		}
		if gone[file.WorkspaceID] {
			continue
		}
		panel.Files = append(panel.Files, file)
		panel.Added += file.Added
		panel.Removed += file.Removed
	}
	// Workspaces the conversation opened or read, before anything changed.
	if used, err := s.ConversationWorkspaces(ctx, userID, conversationID); err == nil {
		for _, ws := range used {
			if !workspaces[ws.ID] {
				workspaces[ws.ID] = true
				panel.Workspaces = append(panel.Workspaces, ws)
			}
		}
	}
	// Edits waiting for review (DA7), and their workspaces.
	if stagedRows, err := s.db.QueryContext(ctx, `SELECT workspace_id, COUNT(*) FROM ai_staged_changes WHERE user_id=? AND conversation_id=? AND status=? GROUP BY workspace_id`, userID, conversationID, StagedPending); err == nil {
		stagedIn := map[string]int{}
		for stagedRows.Next() {
			var workspaceID string
			var count int
			if stagedRows.Scan(&workspaceID, &count) == nil {
				stagedIn[workspaceID] = count
			}
		}
		stagedRows.Close()
		for workspaceID, count := range stagedIn {
			panel.Staged += count
			if !workspaces[workspaceID] {
				if ws, err := s.Workspace(ctx, userID, workspaceID); err == nil {
					workspaces[workspaceID] = true
					panel.Workspaces = append(panel.Workspaces, ws)
				}
			}
		}
	}
	return panel, nil
}

// foldChanges makes one row per file from changes in time order: a file
// created and later deleted again is gone from the list, a moved file is
// listed under its old path with where it went.
func foldChanges(changes []WorkspaceChange) []PanelFile {
	type key struct{ workspace, path string }
	files := map[key]*PanelFile{}
	created := map[key]bool{}
	order := []key{}
	for _, change := range changes {
		k := key{change.WorkspaceID, change.Path}
		file, ok := files[k]
		if !ok {
			file = &PanelFile{WorkspaceID: change.WorkspaceID, Path: change.Path, Kind: "M", ChangeIDs: []string{}}
			files[k] = file
			order = append(order, k)
			created[k] = change.Kind == "create"
		}
		file.Added += change.Added
		file.Removed += change.Removed
		file.ChangeIDs = append(file.ChangeIDs, change.ID)
		file.UpdatedAt = change.CreatedAt
		switch change.Kind {
		case "create":
			if created[k] {
				file.Kind = "A"
			} else {
				file.Kind = "M"
			}
		case "delete":
			file.Kind = "D"
		case "move":
			file.Kind, file.ToPath = "R", change.ToPath
		default:
			if created[k] {
				file.Kind = "A"
			} else {
				file.Kind = "M"
			}
		}
	}
	out := []PanelFile{}
	for _, k := range order {
		file := files[k]
		if created[k] && file.Kind == "D" {
			continue // created and deleted again: nothing changed
		}
		out = append(out, *file)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].UpdatedAt > out[j].UpdatedAt })
	return out
}
