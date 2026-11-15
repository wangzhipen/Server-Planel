package fileops

import (
	"errors"
	"strings"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/fileaccess"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

// levelHosts grants view and operate, and manage only to "boss".
type levelHosts struct{}

func (levelHosts) AuthorizeLevel(user hosts.User, hostID string, need hosts.Level) (hosts.Host, error) {
	if need >= hosts.LevelManage && user.ID != "boss" {
		return hosts.Host{}, hosts.ErrLevel
	}
	return hosts.Host{ID: hostID, OS: "linux"}, nil
}

func TestSearchHidesSensitiveFilesFromMembers(t *testing.T) {
	s := &Service{Hosts: levelHosts{}}
	hits := func() []GrepHit {
		return []GrepHit{{Path: "/etc/hosts", Line: 1}, {Path: "/etc/shadow", Line: 1}, {Path: "/etc/server-panel.env", Line: 2}}
	}
	member := s.visibleHits(hosts.User{ID: "m"}, "h", hits())
	if len(member) != 1 || member[0].Path != "/etc/hosts" {
		t.Fatalf("member sees %+v", member)
	}
	boss := s.visibleHits(hosts.User{ID: "boss"}, "h", hits())
	if len(boss) != 2 || boss[1].Path != "/etc/shadow" {
		t.Fatalf("manager sees %+v", boss)
	}
}

func TestArchiveLeavesSensitiveFilesOut(t *testing.T) {
	s := &Service{Hosts: levelHosts{}}
	member := hosts.User{ID: "m"}
	if err := s.checkArchiveSources(member, "h", &ArchiveRequest{Mode: "create", Dir: "/etc", Items: []string{"shadow"}}); !errors.Is(err, fileaccess.ErrSensitive) {
		t.Fatalf("archiving shadow by name: %v", err)
	}
	request := ArchiveRequest{Mode: "create", Dir: "/", Items: []string{"etc"}, Name: "etc", Format: "tar.gz"}
	if err := s.checkArchiveSources(member, "h", &request); err != nil {
		t.Fatal(err)
	}
	command, err := ArchiveCommand(request)
	if err != nil || !strings.Contains(command, "--exclude='shadow'") || !strings.Contains(command, "--exclude='server-panel*.env'") {
		t.Fatalf("tar command %q %v", command, err)
	}
	request.Format = "zip"
	command, err = ArchiveCommand(request)
	if err != nil || !strings.Contains(command, `find './etc' \( -name 'shadow' -o`) || !strings.Contains(command, "-prune -o -print | zip -qy 'etc.zip' -@") {
		t.Fatalf("zip command %q %v", command, err)
	}
	boss := ArchiveRequest{Mode: "create", Dir: "/etc", Items: []string{"shadow"}, Name: "s", Format: "zip"}
	if err := s.checkArchiveSources(hosts.User{ID: "boss"}, "h", &boss); err != nil {
		t.Fatal(err)
	}
	if command, _ = ArchiveCommand(boss); !strings.Contains(command, "-name 'server-panel.env'") {
		t.Fatalf("manager archive must still leave the panel key file out: %q", command)
	}
}
