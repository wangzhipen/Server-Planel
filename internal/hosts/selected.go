package hosts

// Selection is the server-owned result of applying URL, session, and accessible-host precedence.
type Selection struct {
	Host      *Host
	Notice    string
	PersistID string
}

// ResolveSelected applies: authorized URL host, authorized session host, then the first accessible host.
// A URL or session host not in visible is cleared instead of remaining stale in a server session.
func ResolveSelected(visible []Host, requestedID, sessionID string) Selection {
	find := func(id string) *Host {
		for index := range visible {
			if visible[index].ID == id {
				return &visible[index]
			}
		}
		return nil
	}
	if requestedID != "" {
		if selected := find(requestedID); selected != nil {
			return Selection{Host: selected, PersistID: selected.ID}
		}
		return Selection{Notice: "该服务器不存在或当前账号无权访问"}
	}
	if sessionID != "" {
		if selected := find(sessionID); selected != nil {
			return Selection{Host: selected}
		}
		return Selection{Notice: "该服务器不存在或当前账号无权访问"}
	}
	if len(visible) == 0 {
		return Selection{Notice: "当前账号尚未分配服务器"}
	}
	return Selection{Host: &visible[0], PersistID: visible[0].ID}
}
