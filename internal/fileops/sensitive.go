package fileops

import (
	"path"

	"github.com/dapenginfo/server-panel-v4/internal/fileaccess"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

// canManage reports manage permission on the host, which reading
// credentials (fileaccess.Sensitive) needs.
func (s *Service) canManage(user hosts.User, hostID string) bool {
	if s == nil || s.Hosts == nil {
		return false
	}
	_, err := s.Hosts.AuthorizeLevel(user, hostID, hosts.LevelManage)
	return err == nil
}

// visibleHits drops search hits inside sensitive files for members without
// manage permission, so a content search cannot read them line by line.
func (s *Service) visibleHits(user hosts.User, hostID string, hits []GrepHit) []GrepHit {
	manage := -1
	kept := hits[:0]
	for _, hit := range hits {
		if fileaccess.Forbidden(hit.Path) {
			continue
		}
		if fileaccess.Sensitive(hit.Path) {
			if manage < 0 {
				manage = 0
				if s.canManage(user, hostID) {
					manage = 1
				}
			}
			if manage == 0 {
				continue
			}
		}
		kept = append(kept, hit)
	}
	return kept
}

// checkArchiveSources refuses archiving a sensitive file by name, and for
// members without manage permission leaves sensitive names out of folders.
func (s *Service) checkArchiveSources(user hosts.User, hostID string, request *ArchiveRequest) error {
	sources := make([]string, 0, len(request.Items))
	for _, item := range request.Items {
		sources = append(sources, path.Join(request.Dir, item))
	}
	manage := func() bool { return s.canManage(user, hostID) }
	if err := fileaccess.CheckRead(manage, sources...); err != nil {
		return err
	}
	if !manage() {
		request.Exclude = append([]string(nil), fileaccess.SensitiveArchiveExcludes...)
	} else {
		request.Exclude = []string{"server-panel.env"}
	}
	return nil
}
