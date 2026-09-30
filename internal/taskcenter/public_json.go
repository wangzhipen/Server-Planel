package taskcenter

import "encoding/json"

// MarshalJSON is the public task projection used by API, WS and tool replies.
// Durable source inputs remain unchanged in the repository for execution and
// retry; reading a task must not disclose project files or environment secrets.
func (t Task) MarshalJSON() ([]byte, error) {
	type publicTask Task
	public := publicTask(t)
	if t.Source == SourceDocker {
		public.SourceID = ""
		if source, err := DecodeDockerSource(t.SourceID); err == nil {
			metadata, err := json.Marshal(struct {
				HostID      string `json:"hostId"`
				AccessMode  string `json:"accessMode,omitempty"`
				Action      string `json:"action"`
				ProjectName string `json:"projectName,omitempty"`
			}{source.HostID, source.AccessMode, source.Request.Action, source.Request.ProjectName})
			if err != nil {
				return nil, err
			}
			public.SourceID = string(metadata)
		}
	}
	return json.Marshal(public)
}
