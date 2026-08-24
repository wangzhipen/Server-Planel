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
	ID               string            `json:"id"`
	Name             string            `json:"name"`
	Version          string            `json:"version"`
	Author           string            `json:"author,omitempty"`
	Category         string            `json:"category,omitempty"`
	Rating           float64           `json:"rating,omitempty"`
	Repository       string            `json:"repository,omitempty"`
	Description      string            `json:"description"`
	ComposePath      string            `json:"composePath"`
	Images           []string          `json:"images,omitempty"`
	Ports            []string          `json:"ports,omitempty"`
	Environment      []string          `json:"environment,omitempty"`
	Volumes          []string          `json:"volumes,omitempty"`
	Dependencies     []string          `json:"dependencies,omitempty"`
	Services         []string          `json:"services"`
	Requires         []string          `json:"requires,omitempty"`
	Icon             string            `json:"icon,omitempty"`
	MinimumResources map[string]string `json:"minimumResources,omitempty"`
	HealthCheck      map[string]string `json:"healthCheck,omitempty"`
	UpgradePolicy    string            `json:"upgradePolicy,omitempty"`
	BackupPolicy     string            `json:"backupPolicy,omitempty"`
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
		result[i].Images = append([]string(nil), result[i].Images...)
		result[i].Ports = append([]string(nil), result[i].Ports...)
		result[i].Environment = append([]string(nil), result[i].Environment...)
		result[i].Volumes = append([]string(nil), result[i].Volumes...)
		result[i].Dependencies = append([]string(nil), result[i].Dependencies...)
		result[i].Services = append([]string(nil), result[i].Services...)
		result[i].Requires = append([]string(nil), result[i].Requires...)
		result[i].MinimumResources = cloneMap(result[i].MinimumResources)
		result[i].HealthCheck = cloneMap(result[i].HealthCheck)
	}
	return result
}

func Search(query, category string) []Template {
	query, category = strings.ToLower(strings.TrimSpace(query)), strings.ToLower(strings.TrimSpace(category))
	items := Catalog()
	if query == "" && category == "" {
		return items
	}
	result := make([]Template, 0, len(items))
	for _, item := range items {
		text := strings.ToLower(strings.Join([]string{item.ID, item.Name, item.Description, item.Author}, " "))
		if query != "" && !strings.Contains(text, query) {
			continue
		}
		if category != "" && strings.ToLower(item.Category) != category {
			continue
		}
		result = append(result, item)
	}
	return result
}

func Get(id string) (Template, error) {
	id = strings.ToLower(strings.TrimSpace(id))
	for _, item := range catalog {
		if item.ID == id {
			item.Images = append([]string(nil), item.Images...)
			item.Ports = append([]string(nil), item.Ports...)
			item.Environment = append([]string(nil), item.Environment...)
			item.Volumes = append([]string(nil), item.Volumes...)
			item.Dependencies = append([]string(nil), item.Dependencies...)
			item.Services = append([]string(nil), item.Services...)
			item.Requires = append([]string(nil), item.Requires...)
			item.MinimumResources = cloneMap(item.MinimumResources)
			item.HealthCheck = cloneMap(item.HealthCheck)
			return item, nil
		}
	}
	return Template{}, ErrUnknownTemplate
}

func cloneMap(value map[string]string) map[string]string {
	if len(value) == 0 {
		return nil
	}
	result := make(map[string]string, len(value))
	for key, item := range value {
		result[key] = item
	}
	return result
}
