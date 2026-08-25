package deployment

import (
	"embed"
	"io/fs"
	"sort"
)

//go:embed manifests/*/deployment.yaml
var manifestFS embed.FS

func Catalog() []Manifest {
	paths, err := fs.Glob(manifestFS, "manifests/*/deployment.yaml")
	if err != nil {
		return nil
	}
	sort.Strings(paths)
	items := make([]Manifest, 0, len(paths))
	for _, path := range paths {
		data, readErr := manifestFS.ReadFile(path)
		if readErr != nil {
			continue
		}
		item, parseErr := ParseManifest(data)
		if parseErr == nil {
			items = append(items, item)
		}
	}
	return items
}

func Find(id string) (Manifest, bool) {
	for _, item := range Catalog() {
		if item.ID == id {
			return item, true
		}
	}
	return Manifest{}, false
}
