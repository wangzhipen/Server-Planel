package appcenter

import (
	"context"
	"maps"

	coreapp "github.com/dapenginfo/server-panel-v4/internal/appcenter"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

// RestoreConfiguration is exclusively the Backup Center's quiesced restore
// seam. Compose and volumes are restored by its executor before resume. Do
// not launch a deployment here: it could start a writer during volume restore.
// Secret values and references remain owned by the existing vault.
func (s *Service) RestoreConfiguration(ctx context.Context, actor hosts.User, id string, values map[string]any) error {
	if !isAdmin(actor) {
		return coreapp.ErrPermissionDenied
	}
	release, err := s.acquireOperation(ctx, id, "restore_config")
	if err != nil {
		return err
	}
	defer release()
	item, err := s.GetInstance(ctx, actor, id)
	if err != nil {
		return err
	}
	if item.Status != coreapp.InstanceStopped {
		return coreapp.ErrConflict
	}
	if err = s.ensureNoActiveAppAction(ctx, actor, item, nil); err != nil {
		return err
	}
	writer, ok := s.Instances.(coreapp.ConfigurationReplacer)
	if !ok {
		return coreapp.ErrUnsupported
	}
	template, err := s.GetTemplate(ctx, item.TemplateID)
	if err != nil {
		return err
	}
	fields := map[string]coreapp.ConfigField{}
	for _, field := range template.Variables {
		if !coreapp.IsSecretConfigField(field) {
			fields[field.Key] = field
		}
	}
	previous, err := s.Instances.LoadConfig(ctx, id)
	if err != nil {
		return err
	}
	next := previous
	next.Values = maps.Clone(previous.Values)
	if next.Values == nil {
		next.Values = map[string]any{}
	}
	for key, value := range values {
		field, allowed := fields[key]
		if !allowed || containsString(previous.SecretKeys, key) {
			return coreapp.ErrInvalidConfiguration
		}
		if err = coreapp.ValidateConfigField(field, value); err != nil {
			return err
		}
		next.Values[key] = value
	}
	// Production repositories commit all values atomically. Unsupported
	// adapters must fail without writes rather than fall back to partial saves.
	if err = writer.ReplaceConfig(ctx, id, next); err != nil {
		return err
	}
	s.record(ctx, actor, "app.restore_config", id, item.HostID, "success")
	return nil
}
