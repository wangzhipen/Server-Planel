package market

// ComposeApp is a Docker app's Compose definition, for converting it to
// Kubernetes objects (the K8s module's "deploy to K8s").
type ComposeApp struct {
	ID      string
	Name    string
	YAML    string // with the $SP_* placeholders described in entries_docker.go
	Ports   []ComposePort
	Secrets int
	// Owners: data subdirectory -> uid:gid the image runs as.
	Owners map[string]string
	// HostSetup is true when the app changes the host before it starts
	// (sysctl and the like), which a cluster node does not get.
	HostSetup bool
	DiskMB    int
	Path      string
	NotesZh   []string
	NotesEn   []string
}

type ComposePort struct {
	Default int
	Zh, En  string
	Web     bool
}

// ComposeApps lists the Docker apps of the market.
func ComposeApps() []ComposeApp {
	out := make([]ComposeApp, 0, len(dockerApps))
	for _, app := range dockerApps {
		out = append(out, app.compose())
	}
	return out
}

// ComposeAppByID finds one Docker app.
func ComposeAppByID(id string) (ComposeApp, bool) {
	for _, app := range dockerApps {
		if app.id == id {
			return app.compose(), true
		}
	}
	return ComposeApp{}, false
}

func (d dockerApp) compose() ComposeApp {
	ports := make([]ComposePort, 0, len(d.spec.Ports))
	for _, port := range d.spec.Ports {
		ports = append(ports, ComposePort{Default: port.Default, Zh: port.Zh, En: port.En, Web: port.Web})
	}
	disk := d.disk
	if disk == 0 {
		disk = 1024
	}
	return ComposeApp{ID: d.id, Name: d.name, YAML: d.spec.YAML, Ports: ports, Secrets: d.spec.Secrets, Owners: d.spec.Owners,
		HostSetup: d.spec.Prepare != "", DiskMB: disk, Path: d.spec.Path, NotesZh: d.notesZh, NotesEn: d.notesEn}
}
