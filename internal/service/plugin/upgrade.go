package plugin

import (
	"context"
	"errors"
	"strconv"
	"strings"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	pluginregistry "github.com/dapenginfo/server-panel-v4/internal/plugin"
)

// Preview is what installing a manifest would do, worked out without
// changing anything: a new plugin, or an update of one already installed.
type Preview struct {
	Plugin             pluginregistry.Plugin
	Existing           *pluginregistry.Plugin
	Change             string // new | upgrade | downgrade | same
	AddedPermissions   []string
	RemovedPermissions []string
	AddedTools         []string
	RemovedTools       []string
}

// ErrBuiltIn means a built-in plugin cannot be replaced by a manifest.
var ErrBuiltIn = errors.New("built-in plugins cannot be replaced")

// Preview compares an already validated manifest with what is installed.
func (s *Service) Preview(ctx context.Context, actor hosts.User, m pluginregistry.Manifest) (Preview, error) {
	if !s.admin(actor) {
		return Preview{}, ErrPermissionDenied
	}
	item, err := m.Plugin("", "v8")
	if err != nil {
		return Preview{}, err
	}
	preview := Preview{Plugin: item, Change: "new", AddedPermissions: []string{}, RemovedPermissions: []string{}, AddedTools: []string{}, RemovedTools: []string{}}
	existing, err := s.Get(ctx, item.ID)
	if errors.Is(err, pluginregistry.ErrMissing) {
		preview.AddedPermissions = append(preview.AddedPermissions, item.Permissions...)
		preview.AddedTools = toolNames(item.MCPTools)
		return preview, nil
	}
	if err != nil {
		return Preview{}, err
	}
	preview.Existing = &existing
	switch compareVersions(item.Version, existing.Version) {
	case 1:
		preview.Change = "upgrade"
	case -1:
		preview.Change = "downgrade"
	default:
		preview.Change = "same"
	}
	preview.AddedPermissions, preview.RemovedPermissions = difference(item.Permissions, existing.Permissions)
	preview.AddedTools, preview.RemovedTools = difference(toolNames(item.MCPTools), toolNames(existing.MCPTools))
	return preview, nil
}

// Replace installs a manifest over the plugin of the same id. The old one is
// removed first and put back if the new one cannot be installed. A plugin
// that was enabled stays enabled unless the new version asks for more
// permissions or tools; then it waits, disabled, for the admin to enable it.
func (s *Service) Replace(ctx context.Context, actor hosts.User, m pluginregistry.Manifest) (pluginregistry.Plugin, bool, error) {
	preview, err := s.Preview(ctx, actor, m)
	if err != nil {
		return pluginregistry.Plugin{}, false, err
	}
	if preview.Existing == nil {
		item, err := s.Install(ctx, actor, m)
		return item, false, err
	}
	old := *preview.Existing
	if old.BuiltIn {
		return pluginregistry.Plugin{}, false, ErrBuiltIn
	}
	if err := s.Uninstall(ctx, actor, old.ID); err != nil {
		return pluginregistry.Plugin{}, false, err
	}
	item, err := s.Install(ctx, actor, m)
	if err != nil {
		if _, restoreErr := s.Install(ctx, actor, manifestOf(old)); restoreErr != nil {
			return pluginregistry.Plugin{}, false, errors.Join(err, errors.New("the previous version could not be put back: "+restoreErr.Error()))
		}
		if old.Enabled {
			_, _ = s.SetEnabled(ctx, actor, old.ID, true)
		}
		return pluginregistry.Plugin{}, false, err
	}
	held := len(preview.AddedPermissions) > 0 || len(preview.AddedTools) > 0
	if old.Enabled && !held {
		if enabled, err := s.SetEnabled(ctx, actor, item.ID, true); err == nil {
			item = enabled
		}
	}
	return item, old.Enabled && held, nil
}

// manifestOf rebuilds the manifest an installed plugin came from.
func manifestOf(item pluginregistry.Plugin) pluginregistry.Manifest {
	return pluginregistry.Manifest{ID: item.ID, Name: item.Name, Version: item.Version, Description: item.Description, Type: item.Type, Frontend: item.Frontend, Backend: item.Backend, Permissions: append([]string(nil), item.Permissions...), MCPTools: append([]pluginregistry.ToolManifest(nil), item.MCPTools...)}
}

func toolNames(tools []pluginregistry.ToolManifest) []string {
	names := make([]string, 0, len(tools))
	for _, tool := range tools {
		names = append(names, tool.Name)
	}
	return names
}

// difference is what next has that previous lacks, and the other way round.
func difference(next, previous []string) (added, removed []string) {
	in := func(list []string, value string) bool {
		for _, item := range list {
			if item == value {
				return true
			}
		}
		return false
	}
	added, removed = []string{}, []string{}
	for _, value := range next {
		if !in(previous, value) {
			added = append(added, value)
		}
	}
	for _, value := range previous {
		if !in(next, value) {
			removed = append(removed, value)
		}
	}
	return added, removed
}

// compareVersions orders dotted versions numerically ("1.10.0" > "1.9.2"),
// ignoring a leading v; parts that are not numbers compare as text.
func compareVersions(a, b string) int {
	split := func(value string) []string {
		value = strings.TrimPrefix(strings.ToLower(strings.TrimSpace(value)), "v")
		return strings.FieldsFunc(value, func(r rune) bool { return r == '.' || r == '-' || r == '+' })
	}
	left, right := split(a), split(b)
	for i := 0; i < len(left) || i < len(right); i++ {
		var x, y string
		if i < len(left) {
			x = left[i]
		}
		if i < len(right) {
			y = right[i]
		}
		if x == y {
			continue
		}
		nx, errX := strconv.Atoi(x)
		ny, errY := strconv.Atoi(y)
		switch {
		case x == "" && errY == nil && ny == 0, y == "" && errX == nil && nx == 0:
			continue // "1.0" is "1.0.0"
		case x == "":
			return compareMissing(y, errY)
		case y == "":
			return -compareMissing(x, errX)
		case errX == nil && errY == nil:
			if nx < ny {
				return -1
			}
			if nx > ny {
				return 1
			}
		default:
			if x < y {
				return -1
			}
			return 1
		}
	}
	return 0
}

// compareMissing: "1.0" < "1.0.1", but "1.0" > "1.0-beta" (a pre-release).
func compareMissing(_ string, err error) int {
	if err == nil {
		return -1
	}
	return 1
}
