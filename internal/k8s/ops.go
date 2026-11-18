package k8s

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/goccy/go-yaml"
)

// ParseYAML reads one or more YAML (or JSON) documents into objects. A
// "List" document is expanded into its items.
func ParseYAML(text string) ([]map[string]any, error) {
	if len(text) > 1<<20 {
		return nil, fmt.Errorf("%w: YAML is larger than 1 MB", ErrInvalid)
	}
	var out []map[string]any
	for index, part := range splitDocuments(text) {
		var document any
		if err := yaml.Unmarshal([]byte(part), &document); err != nil {
			return nil, fmt.Errorf("%w: document %d: %v", ErrInvalid, index+1, err)
		}
		if document == nil {
			continue
		}
		data, err := json.Marshal(document)
		if err != nil {
			return nil, fmt.Errorf("%w: document %d cannot be read", ErrInvalid, index+1)
		}
		var object map[string]any
		if err := json.Unmarshal(data, &object); err != nil {
			return nil, fmt.Errorf("%w: document %d is not an object", ErrInvalid, index+1)
		}
		if object["kind"] == "List" {
			items, _ := object["items"].([]any)
			for _, item := range items {
				if child, ok := item.(map[string]any); ok {
					out = append(out, child)
				}
			}
			continue
		}
		if str(object, "kind") == "" || str(object, "apiVersion") == "" {
			return nil, fmt.Errorf("%w: document %d needs apiVersion and kind", ErrInvalid, index+1)
		}
		out = append(out, object)
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("%w: no objects in the YAML", ErrInvalid)
	}
	return out, nil
}

// splitDocuments splits on "---" separator lines (a document may be empty
// or hold only comments).
func splitDocuments(text string) []string {
	var parts []string
	var current strings.Builder
	for _, line := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "---" || strings.HasPrefix(trimmed, "--- ") {
			parts = append(parts, current.String())
			current.Reset()
			continue
		}
		current.WriteString(line)
		current.WriteByte('\n')
	}
	return append(parts, current.String())
}

// RenderYAML renders objects as one multi-document YAML.
func RenderYAML(objects []map[string]any) string {
	var out bytes.Buffer
	for index, object := range objects {
		if index > 0 {
			out.WriteString("---\n")
		}
		out.WriteString(ToYAML(object))
	}
	return out.String()
}

// Target names one object.
type Target struct {
	Resource  string
	Namespace string
	Name      string
}

// ActionInput is a quick edit: scale, set image, restart, rollback, suspend.
type ActionInput struct {
	Target
	Action    string // scale | image | restart | rollback | suspend | resume | cordon | uncordon
	Replicas  int
	Container string
	Image     string
	Revision  int64
	// Preview returns the plan instead of applying it.
	Preview   bool
	Digest    string
	Confirmed []string
	TakeOver  bool
}

// ActionResult is a plan (preview) or the applied result.
type ActionResult struct {
	Plan    *Plan    `json:"plan,omitempty"`
	Results []Result `json:"results,omitempty"`
}

// Act turns a quick edit into the smallest apply patch and runs it through
// the pipeline: only the fields the panel sets are owned by it.
func (s *Service) Act(ctx context.Context, user hosts.User, clusterID string, input ActionInput) (ActionResult, error) {
	cluster, resource, client, err := s.resolve(ctx, user, clusterID, input.Resource)
	if err != nil {
		return ActionResult{}, err
	}
	if !segment.MatchString(input.Name) || (resource.Namespaced && !segment.MatchString(input.Namespace)) {
		return ActionResult{}, ErrInvalid
	}
	patch := map[string]any{"apiVersion": resource.APIVersion(), "kind": resource.Kind, "metadata": map[string]any{"name": input.Name, "namespace": input.Namespace}}
	if !resource.Namespaced {
		patch["metadata"] = map[string]any{"name": input.Name}
	}
	scalable := resource.Kind == "Deployment" || resource.Kind == "StatefulSet" || resource.Kind == "ReplicaSet"
	templated := scalable || resource.Kind == "DaemonSet"
	restartKey := strings.Join([]string{user.ID, cluster.ID, resource.Kind, input.Namespace, input.Name}, "/")
	switch input.Action {
	case "scale":
		if !scalable || input.Replicas < 0 || input.Replicas > 1000 {
			return ActionResult{}, fmt.Errorf("%w: cannot scale %s to %d", ErrInvalid, resource.Kind, input.Replicas)
		}
		patch["spec"] = map[string]any{"replicas": input.Replicas}
	case "image":
		if !templated && resource.Kind != "CronJob" || !segment.MatchString(input.Container) || !validImage(input.Image) {
			return ActionResult{}, fmt.Errorf("%w: invalid container or image", ErrInvalid)
		}
		container := map[string]any{"name": input.Container, "image": input.Image}
		template := map[string]any{"spec": map[string]any{"containers": []any{container}}}
		if resource.Kind == "CronJob" {
			patch["spec"] = map[string]any{"jobTemplate": map[string]any{"spec": map[string]any{"template": template}}}
		} else {
			patch["spec"] = map[string]any{"template": template}
		}
	case "restart":
		if !templated {
			return ActionResult{}, fmt.Errorf("%w: %s cannot be restarted", ErrInvalid, resource.Kind)
		}
		// The same annotation kubectl rollout restart sets.
		patch["spec"] = map[string]any{"template": map[string]any{"metadata": map[string]any{"annotations": map[string]any{"kubectl.kubernetes.io/restartedAt": s.restartStamp(restartKey)}}}}
	case "suspend", "resume":
		if resource.Kind != "CronJob" {
			return ActionResult{}, fmt.Errorf("%w: only CronJobs can be suspended", ErrInvalid)
		}
		patch["spec"] = map[string]any{"suspend": input.Action == "suspend"}
	case "cordon", "uncordon":
		// The same field kubectl cordon sets: no new pods land on the node.
		if resource.Kind != "Node" {
			return ActionResult{}, fmt.Errorf("%w: only nodes can be cordoned", ErrInvalid)
		}
		patch["spec"] = map[string]any{"unschedulable": input.Action == "cordon"}
	case "rollback":
		template, err := s.revisionTemplate(ctx, client, resource, input.Namespace, input.Name, input.Revision)
		if err != nil {
			return ActionResult{}, err
		}
		patch["spec"] = map[string]any{"template": template}
	default:
		return ActionResult{}, fmt.Errorf("%w: unknown action %q", ErrInvalid, input.Action)
	}
	objects := []map[string]any{patch}
	replace := input.Action == "rollback"
	if input.Preview {
		plan, err := s.planWith(ctx, user, cluster.ID, objects, planOptions{ReplaceTemplate: replace, Merge: !replace})
		if err != nil {
			return ActionResult{}, err
		}
		return ActionResult{Plan: &plan}, nil
	}
	results, err := s.Apply(ctx, user, cluster.ID, ApplyInput{Objects: objects, Digest: input.Digest, Confirmed: input.Confirmed, TakeOver: input.TakeOver, Action: "k8s." + input.Action, ReplaceTemplate: replace, Merge: !replace})
	if err == nil && input.Action == "restart" {
		s.restartStamps.Delete(restartKey)
	}
	return ActionResult{Results: results}, err
}

// restartStampTTL is how long a reviewed restart stays valid.
const restartStampTTL = 30 * time.Minute

// restartStamp is the time a restart patch carries. The reviewed digest covers
// the patch, so the preview and the apply must use the same time: it is kept
// until the restart is applied or the review goes stale.
func (s *Service) restartStamp(key string) string {
	now := s.now()
	if value, ok := s.restartStamps.Load(key); ok {
		if at := value.(time.Time); now.Sub(at) < restartStampTTL {
			return at.Format(time.RFC3339)
		}
	}
	s.restartStamps.Store(key, now)
	return now.Format(time.RFC3339)
}

func validImage(image string) bool {
	return image != "" && len(image) <= 512 && !strings.ContainsAny(image, " \t\n\r\"'`$;")
}

// Revision is one entry of a workload's history.
type Revision struct {
	Revision int64     `json:"revision"`
	Created  time.Time `json:"created"`
	Images   []string  `json:"images"`
	Current  bool      `json:"current"`
	Cause    string    `json:"cause,omitempty"`
	Replicas int       `json:"replicas"`
}

// History lists a workload's revisions from the cluster's own records:
// ReplicaSets for Deployments, ControllerRevisions for StatefulSets and
// DaemonSets.
func (s *Service) History(ctx context.Context, user hosts.User, clusterID string, target Target) ([]Revision, error) {
	_, resource, client, err := s.resolve(ctx, user, clusterID, target.Resource)
	if err != nil {
		return nil, err
	}
	items, current, err := s.revisions(ctx, client, s.Identity(ctx, user), resource, target.Namespace, target.Name)
	if err != nil {
		return nil, translate(err)
	}
	out := []Revision{}
	for number, item := range items {
		revision := Revision{Revision: number, Current: number == current, Cause: str(item.object, "metadata", "annotations", "kubernetes.io/change-cause"), Replicas: intOf(dig(item.object, "status", "replicas"), 0)}
		revision.Created, _ = time.Parse(time.RFC3339, str(item.object, "metadata", "creationTimestamp"))
		containers, _ := dig(item.template, "spec", "containers").([]any)
		for _, entry := range containers {
			container, _ := entry.(map[string]any)
			revision.Images = append(revision.Images, str(container, "image"))
		}
		out = append(out, revision)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Revision > out[j].Revision })
	return out, nil
}

type revisionRecord struct {
	object   map[string]any
	template map[string]any
}

func (s *Service) revisions(ctx context.Context, client *Client, as *Identity, resource Resource, namespace, name string) (map[int64]revisionRecord, int64, error) {
	var owner map[string]any
	if err := client.Do(ctx, Request{Path: resource.Path(namespace, name), As: as}, &owner); err != nil {
		return nil, 0, err
	}
	uid := str(owner, "metadata", "uid")
	out := map[int64]revisionRecord{}
	var current int64
	switch resource.Kind {
	case "Deployment":
		replicasets, _ := LookupResource("replicasets")
		var l list
		if err := client.Do(ctx, Request{Path: replicasets.Path(namespace, ""), Query: url.Values{"limit": {"500"}}, As: as}, &l); err != nil {
			return nil, 0, err
		}
		current, _ = strconv.ParseInt(str(owner, "metadata", "annotations", "deployment.kubernetes.io/revision"), 10, 64)
		for _, item := range l.Items {
			if !ownedBy(item, uid) {
				continue
			}
			number, err := strconv.ParseInt(str(item, "metadata", "annotations", "deployment.kubernetes.io/revision"), 10, 64)
			if err != nil {
				continue
			}
			template, _ := dig(item, "spec", "template").(map[string]any)
			out[number] = revisionRecord{object: item, template: template}
		}
	case "StatefulSet", "DaemonSet":
		var l list
		if err := client.Do(ctx, Request{Path: "/apis/apps/v1/namespaces/" + namespace + "/controllerrevisions", Query: url.Values{"limit": {"500"}}, As: as}, &l); err != nil {
			return nil, 0, err
		}
		currentName := str(owner, "status", "currentRevision")
		if resource.Kind == "DaemonSet" {
			currentName = ""
		}
		var newest int64
		for _, item := range l.Items {
			if !ownedBy(item, uid) {
				continue
			}
			number := int64(intOf(item["revision"], 0))
			template, _ := dig(item, "data", "spec", "template").(map[string]any)
			out[number] = revisionRecord{object: item, template: template}
			if str(item, "metadata", "name") == currentName || (currentName == "" && number > newest) {
				current = number
			}
			if number > newest {
				newest = number
			}
		}
	default:
		return nil, 0, fmt.Errorf("%w: %s has no revision history", ErrInvalid, resource.Kind)
	}
	return out, current, nil
}

func ownedBy(object map[string]any, uid string) bool {
	owners, _ := dig(object, "metadata", "ownerReferences").([]any)
	for _, entry := range owners {
		owner, _ := entry.(map[string]any)
		if owner["uid"] == uid {
			return true
		}
	}
	return false
}

// revisionTemplate is the pod template of an earlier revision, without the
// hash label the controller adds.
func (s *Service) revisionTemplate(ctx context.Context, client *Client, resource Resource, namespace, name string, revision int64) (map[string]any, error) {
	items, current, err := s.revisions(ctx, client, nil, resource, namespace, name)
	if err != nil {
		return nil, translate(err)
	}
	if revision == current {
		return nil, fmt.Errorf("%w: revision %d is already running", ErrInvalid, revision)
	}
	record, ok := items[revision]
	if !ok || record.template == nil {
		return nil, notFoundf("revision %d not found", revision)
	}
	template := deepCopy(record.template).(map[string]any)
	if labels, ok := dig(template, "metadata", "labels").(map[string]any); ok {
		delete(labels, "pod-template-hash")
		delete(labels, "controller-revision-hash")
	}
	return template, nil
}

// DeleteConfirm is what the user confirmed for a delete.
type DeleteConfirm struct {
	// DataLoss: volumes reclaimed with "Delete" lose their data.
	DataLoss bool
	// Name is the object's name typed again, required for cluster-wide
	// objects and namespaces (the policy's "confirm separately").
	Name string
}

// Delete removes one object as the user after the policy check. Deleting a
// claim whose volume is reclaimed with "Delete" (or a namespace holding
// one) deletes the data: the caller must confirm with DataLoss.
func (s *Service) Delete(ctx context.Context, user hosts.User, clusterID string, target Target, confirm DeleteConfirm) error {
	cluster, resource, client, err := s.resolve(ctx, user, clusterID, target.Resource)
	if err != nil {
		return err
	}
	if !resource.Namespaced {
		target.Namespace = ""
	}
	object := map[string]any{"apiVersion": resource.APIVersion(), "kind": resource.Kind, "metadata": map[string]any{"name": target.Name, "namespace": target.Namespace}}
	if _, _, _, err := locate(object); err != nil {
		return err
	}
	decision := Evaluate(s.PolicyFor(ctx, user, cluster, client), []map[string]any{object})
	if !decision.Allowed {
		return fmt.Errorf("%w: %s", ErrDenied, decision.Denials[0].En)
	}
	if (len(decision.Confirmations) > 0 || resource.Kind == "Namespace") && confirm.Name != target.Name {
		return fmt.Errorf("%w: %s is cluster-wide; type its name to confirm the delete", ErrInvalid, resource.Kind)
	}
	if !confirm.DataLoss {
		var claims []map[string]any
		switch resource.Kind {
		case "PersistentVolumeClaim":
			if claim := s.readClaim(ctx, client, target.Namespace, target.Name); claim != nil {
				claims = append(claims, claim)
			}
		case "Namespace":
			var all list
			_ = client.Do(ctx, Request{Path: "/api/v1/namespaces/" + target.Name + "/persistentvolumeclaims"}, &all)
			claims = all.Items
		}
		pvs, _ := LookupResource("persistentvolumes")
		for _, claim := range claims {
			volume := str(claim, "spec", "volumeName")
			var pv map[string]any
			if volume != "" && client.Do(ctx, Request{Path: pvs.Path("", volume)}, &pv) == nil && str(pv, "spec", "persistentVolumeReclaimPolicy") != "Retain" {
				return fmt.Errorf("%w: deleting this also deletes the data of claim %s (reclaim policy %s); confirm the data loss", ErrInvalid, str(claim, "metadata", "name"), str(pv, "spec", "persistentVolumeReclaimPolicy"))
			}
		}
	}
	var done func(error)
	if s.Recovery != nil && !skipRecovery(ctx) {
		objects, exportErr := s.exportForRecovery(ctx, client, s.Identity(ctx, user), resource, target.Namespace, target.Name)
		if exportErr != nil {
			objects = nil
		}
		label := resource.Kind + " " + strings.TrimPrefix(target.Namespace+"/"+target.Name, "/")
		if done, err = s.Recovery(ctx, user, cluster, label, objects); err != nil {
			return err
		}
	}
	err = client.Do(ctx, Request{Method: "DELETE", Path: resource.Path(target.Namespace, target.Name), Query: url.Values{"propagationPolicy": {"Background"}}, As: s.Identity(ctx, user)}, nil)
	if done != nil {
		done(err)
	}
	outcome := "success"
	if err != nil {
		outcome = "failed"
	}
	s.audit(ctx, user, "k8s.delete", cluster, outcome, fmt.Sprintf("%s %s/%s", resource.Kind, target.Namespace, target.Name))
	return translate(err)
}

// DrainResult is what happened to each pod when a node was drained.
type DrainResult struct {
	Evicted []string `json:"evicted"`
	Skipped []string `json:"skipped"`
	Failed  []string `json:"failed"`
}

// Drain cordons a node and evicts its pods through the Eviction API, the
// way kubectl drain does: DaemonSet and static pods stay, and a pod whose
// disruption budget forbids leaving now is reported instead of forced.
func (s *Service) Drain(ctx context.Context, user hosts.User, clusterID, node string) (DrainResult, error) {
	out := DrainResult{Evicted: []string{}, Skipped: []string{}, Failed: []string{}}
	if user.Role != RoleAdmin {
		return out, fmt.Errorf("%w: only administrators can drain nodes", ErrDenied)
	}
	cluster, resource, client, err := s.resolve(ctx, user, clusterID, "nodes")
	if err != nil {
		return out, err
	}
	if !segment.MatchString(node) {
		return out, ErrInvalid
	}
	as := s.Identity(ctx, user)
	cordon := map[string]any{"apiVersion": "v1", "kind": "Node", "metadata": map[string]any{"name": node}, "spec": map[string]any{"unschedulable": true}}
	if _, err := mergeObject(ctx, client, as, cordon, false); err != nil {
		return out, translate(err)
	}
	pods, _ := LookupResource("pods")
	var list struct {
		Items []map[string]any `json:"items"`
	}
	if err := client.Do(ctx, Request{Path: pods.Path("", ""), Query: url.Values{"fieldSelector": {"spec.nodeName=" + node}, "limit": {"500"}}, As: as}, &list); err != nil {
		return out, translate(err)
	}
	for _, pod := range list.Items {
		namespace, name := str(pod, "metadata", "namespace"), str(pod, "metadata", "name")
		label := namespace + "/" + name
		owners, _ := dig(pod, "metadata", "ownerReferences").([]any)
		daemon := false
		for _, entry := range owners {
			owner, _ := entry.(map[string]any)
			if owner["kind"] == "DaemonSet" {
				daemon = true
			}
		}
		phase := str(pod, "status", "phase")
		switch {
		case daemon:
			out.Skipped = append(out.Skipped, label+" (DaemonSet)")
			continue
		case str(pod, "metadata", "annotations", "kubernetes.io/config.mirror") != "":
			out.Skipped = append(out.Skipped, label+" (static)")
			continue
		case phase == "Succeeded" || phase == "Failed":
			out.Skipped = append(out.Skipped, label+" ("+phase+")")
			continue
		}
		body, _ := json.Marshal(map[string]any{"apiVersion": "policy/v1", "kind": "Eviction", "metadata": map[string]any{"name": name, "namespace": namespace}})
		err := client.Do(ctx, Request{Method: "POST", Path: pods.Path(namespace, name) + "/eviction", Body: body, ContentType: "application/json", As: as}, nil)
		var status *StatusError
		switch {
		case err == nil:
			out.Evicted = append(out.Evicted, label)
		case errors.As(err, &status) && status.Code == 429:
			out.Failed = append(out.Failed, label+": disruption budget does not allow it now")
		default:
			out.Failed = append(out.Failed, label+": "+translate(err).Error())
		}
	}
	outcome := "success"
	if len(out.Failed) > 0 {
		outcome = "failed"
	}
	s.audit(ctx, user, "k8s.node.drain", cluster, outcome, fmt.Sprintf("%s %s: %d evicted, %d skipped, %d failed", resource.Kind, node, len(out.Evicted), len(out.Skipped), len(out.Failed)))
	return out, nil
}

// Trigger runs a CronJob once now, the way "kubectl create job --from"
// does: a Job from its template, owned by the CronJob so its history limits
// and the cascade on delete cover it. It goes through the same plan and
// policy as any other write.
func (s *Service) Trigger(ctx context.Context, user hosts.User, clusterID, namespace, name string) (string, error) {
	cluster, resource, client, err := s.resolve(ctx, user, clusterID, "cronjobs")
	if err != nil {
		return "", err
	}
	if !segment.MatchString(namespace) || !segment.MatchString(name) {
		return "", ErrInvalid
	}
	var cron map[string]any
	if err := client.Do(ctx, Request{Path: resource.Path(namespace, name), As: s.Identity(ctx, user)}, &cron); err != nil {
		return "", translate(err)
	}
	spec, _ := deepCopy(dig(cron, "spec", "jobTemplate", "spec")).(map[string]any)
	if spec == nil {
		return "", fmt.Errorf("%w: %s has no job template", ErrInvalid, name)
	}
	suffix := fmt.Sprintf("-manual-%d", s.now().Unix()%100000000)
	jobName := name
	if len(jobName)+len(suffix) > 63 {
		jobName = strings.TrimRight(jobName[:63-len(suffix)], "-.")
	}
	jobName += suffix
	metadata := map[string]any{
		"name": jobName, "namespace": namespace,
		"annotations":     map[string]any{"cronjob.kubernetes.io/instantiate": "manual"},
		"ownerReferences": []any{map[string]any{"apiVersion": "batch/v1", "kind": "CronJob", "name": name, "uid": str(cron, "metadata", "uid"), "controller": true, "blockOwnerDeletion": true}},
	}
	if labels, ok := deepCopy(dig(cron, "spec", "jobTemplate", "metadata", "labels")).(map[string]any); ok {
		metadata["labels"] = labels
	}
	objects := []map[string]any{{"apiVersion": "batch/v1", "kind": "Job", "metadata": metadata, "spec": spec}}
	plan, err := s.planWith(ctx, user, cluster.ID, objects, planOptions{})
	if err != nil {
		return "", err
	}
	if plan.Blocked {
		return "", fmt.Errorf("%w: %s", ErrDenied, planReason(plan))
	}
	if _, err := s.Apply(ctx, user, cluster.ID, ApplyInput{Objects: objects, Digest: plan.Digest, Action: "k8s.cronjob.trigger"}); err != nil {
		return "", err
	}
	return jobName, nil
}

// planReason is the first denial or blocking check of a plan, for an error.
func planReason(plan Plan) string {
	for _, finding := range plan.Decision.Denials {
		return finding.En
	}
	for _, check := range plan.Checks {
		if strings.HasPrefix(check.Code, "BLOCK_") {
			return check.En
		}
	}
	return "blocked by policy"
}
