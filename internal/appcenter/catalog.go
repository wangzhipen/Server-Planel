// Package appcenter provides the server-owned application template catalog.
// Deployment deliberately delegates to the existing Docker Compose executor;
// this package never accepts shell text or stores application secrets.
package appcenter

import (
	_ "embed"
	"encoding/json"
	"errors"
	"strings"
)

var ErrUnknownTemplate = errors.New("application template does not exist")

type Template struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Description string   `json:"description"`
	ComposePath string   `json:"composePath"`
	Services    []string `json:"services"`
	Requires    []string `json:"requires,omitempty"`
}

//go:embed catalog.json
var catalogJSON []byte

var catalog = loadCatalog()

func loadCatalog() []Template {
	var items []Template
	if err := json.Unmarshal(catalogJSON, &items); err != nil || len(items) == 0 {
		panic("invalid app center catalog")
	}
	return items
}

func Catalog() []Template {
	result := make([]Template, len(catalog))
	copy(result, catalog)
	for i := range result {
		result[i].Services = append([]string(nil), result[i].Services...)
		result[i].Requires = append([]string(nil), result[i].Requires...)
	}
	return result
}

func Get(id string) (Template, error) {
	id = strings.ToLower(strings.TrimSpace(id))
	for _, item := range catalog {
		if item.ID == id {
			item.Services = append([]string(nil), item.Services...)
			item.Requires = append([]string(nil), item.Requires...)
			return item, nil
		}
	}
	return Template{}, ErrUnknownTemplate
}
