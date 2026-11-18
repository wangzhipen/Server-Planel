package k8s

import (
	"context"
	"fmt"
	"strings"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

// Deletion protection (log-audit design LA7): before the panel deletes an
// object it exports it as it is, and a namespace with everything a
// namespace backup keeps. The objects come back through the same pipeline
// as any apply. Volume data is not part of the export.

// RecoveryHook is told before a delete with what to keep; done is told the
// delete's outcome. An error refuses the delete.
type RecoveryHook func(ctx context.Context, user hosts.User, cluster Cluster, label string, objects []map[string]any) (done func(error), err error)

// exportForRecovery reads what a delete is about to remove.
func (s *Service) exportForRecovery(ctx context.Context, client *Client, as *Identity, resource Resource, namespace, name string) ([]map[string]any, error) {
	var object map[string]any
	if err := client.Do(ctx, Request{Path: resource.Path(namespace, name), As: as}, &object); err != nil {
		return nil, translate(err)
	}
	object["apiVersion"], object["kind"] = resource.APIVersion(), resource.Kind
	objects := []map[string]any{cleanForBackup(object)}
	if resource.Kind != "Namespace" {
		return objects, nil
	}
	for _, kind := range backupKinds {
		item, ok := LookupResource(kind)
		if !ok {
			continue
		}
		var items list
		if err := client.Do(ctx, Request{Path: item.Path(name, ""), As: as}, &items); err != nil {
			if IsStatus(err, 404) {
				continue
			}
			return nil, fmt.Errorf("%s: %w", item.Kind, translate(err))
		}
		for _, entry := range items.Items {
			if keepInBackup(item.Kind, entry) {
				entry["apiVersion"], entry["kind"] = item.APIVersion(), item.Kind
				objects = append(objects, cleanForBackup(entry))
			}
		}
	}
	return objects, nil
}

// RecoveryState says which of the objects exist now ("exists") or not
// ("missing"), keyed "Kind namespace/name".
func (s *Service) RecoveryState(ctx context.Context, user hosts.User, clusterID string, objects []map[string]any) (map[string]string, error) {
	cluster, err := s.Cluster(ctx, user, clusterID)
	if err != nil {
		return nil, err
	}
	client, err := s.client(ctx, cluster)
	if err != nil {
		return nil, err
	}
	as := s.Identity(ctx, user)
	out := map[string]string{}
	for _, object := range objects {
		resource, ok := ResourceForKind(str(object, "apiVersion"), str(object, "kind"))
		if !ok {
			continue
		}
		namespace := str(object, "metadata", "namespace")
		if !resource.Namespaced {
			namespace = ""
		}
		state := "missing"
		var current map[string]any
		if client.Do(ctx, Request{Path: resource.Path(namespace, str(object, "metadata", "name")), As: as}, &current) == nil {
			state = "exists"
		}
		out[RecoveryKey(object)] = state
	}
	return out, nil
}

// RecoveryKey names an exported object.
func RecoveryKey(object map[string]any) string {
	namespace := str(object, "metadata", "namespace")
	if namespace != "" {
		namespace += "/"
	}
	return str(object, "kind") + " " + namespace + str(object, "metadata", "name")
}

// RestoreObjects applies exported objects as the user: a namespace first,
// then what was in it. The user confirmed the restore, which covers the
// policy's confirmations; denials still stop it.
func (s *Service) RestoreObjects(ctx context.Context, user hosts.User, clusterID string, objects []map[string]any) ([]Result, error) {
	if len(objects) == 0 {
		return nil, fmt.Errorf("%w: nothing to restore", ErrInvalid)
	}
	ordered := make([]map[string]any, 0, len(objects))
	for _, object := range objects {
		if str(object, "kind") == "Namespace" {
			ordered = append([]map[string]any{object}, ordered...)
		} else {
			ordered = append(ordered, object)
		}
	}
	plan, err := s.planWith(ctx, user, clusterID, ordered, planOptions{Max: len(ordered) + 1})
	if err != nil {
		return nil, err
	}
	input := ApplyInput{Objects: ordered, Digest: plan.Digest, Action: "k8s.recovery_restore", MaxObjects: len(ordered) + 1}
	for _, need := range plan.Decision.Confirmations {
		input.Confirmed = append(input.Confirmed, fmt.Sprintf("%d:%s", need.Index, need.Code))
	}
	return s.Apply(ctx, user, clusterID, input)
}

// RemoveRestored deletes objects a restore created (the restore's revert).
func (s *Service) RemoveRestored(ctx context.Context, user hosts.User, clusterID string, keys []string, objects []map[string]any) error {
	wanted := map[string]bool{}
	for _, key := range keys {
		wanted[key] = true
	}
	var failures []string
	// Namespaced objects first, the namespace last.
	for pass := 0; pass < 2; pass++ {
		for _, object := range objects {
			if !wanted[RecoveryKey(object)] || (str(object, "kind") == "Namespace") != (pass == 1) {
				continue
			}
			resource, ok := ResourceForKind(str(object, "apiVersion"), str(object, "kind"))
			if !ok {
				continue
			}
			target := Target{Resource: resource.Name, Namespace: str(object, "metadata", "namespace"), Name: str(object, "metadata", "name")}
			ctx := withoutRecovery(ctx)
			if err := s.Delete(ctx, user, clusterID, target, DeleteConfirm{DataLoss: true, Name: target.Name}); err != nil {
				failures = append(failures, RecoveryKey(object)+": "+err.Error())
			}
		}
	}
	if len(failures) > 0 {
		return fmt.Errorf("%s", strings.Join(failures, "; "))
	}
	return nil
}

type noRecoveryKey struct{}

// withoutRecovery marks deletes that undo a restore: they keep no new
// recovery point.
func withoutRecovery(ctx context.Context) context.Context {
	return context.WithValue(ctx, noRecoveryKey{}, true)
}

func skipRecovery(ctx context.Context) bool {
	skip, _ := ctx.Value(noRecoveryKey{}).(bool)
	return skip
}
