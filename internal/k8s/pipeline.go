package k8s

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"sort"
	"strings"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

// Every write — forms, YAML, edits, rollbacks, confirmed AI/MCP changes and
// the steps of long tasks — goes through Plan and then Apply:
//
//	1 parse      typed input or YAML → objects
//	2 panel role the route's permission (gateway)
//	3 policy     kinds, projects, system namespaces, managed objects, Pod risks
//	4 build      done by the caller (builder) before Plan
//	5 checks     storage access modes vs replicas, HPA, etc.
//	6 dry-run    server-side apply as the user, dryRun=All
//	7 diff       current vs dry-run result, redacted
//	8 apply      server-side apply as the user, field manager server-panel
//	9 track      the watch hub shows the rollout
//	10 audit     redacted summary + the cluster's answer

var ErrConflict = errors.New("kubernetes field conflict")

// ObjectPlan is what one object will become.
type ObjectPlan struct {
	Kind      string `json:"kind"`
	Namespace string `json:"namespace,omitempty"`
	Name      string `json:"name"`
	Action    string `json:"action"` // create | update | unchanged
	Diff      string `json:"diff,omitempty"`
	// ChangedSecretKeys lists Secret keys whose values change (values are
	// never shown).
	ChangedSecretKeys []string `json:"changedSecretKeys,omitempty"`
	// Conflicts names fields owned by another manager (kubectl, a
	// controller); applying would take them over.
	Conflicts []string `json:"conflicts,omitempty"`
}

// Plan is the result of a dry run. Applying requires the same objects
// (Digest) and every confirmation the plan lists.
type Plan struct {
	Decision Decision     `json:"decision"`
	Checks   []Finding    `json:"checks,omitempty"`
	Objects  []ObjectPlan `json:"objects"`
	Digest   string       `json:"digest"`
	// Blocked is true when a denial or a blocking check stops the change.
	Blocked bool `json:"blocked"`
}

// ApplyInput is a confirmed change.
type ApplyInput struct {
	Objects []map[string]any
	Digest  string
	// Confirmed lists "index:code" for each confirmation the user accepted.
	Confirmed []string
	// TakeOver applies even when another manager owns some fields.
	TakeOver bool
	// Action names the change for the audit log ("k8s.apply", "k8s.scale" …).
	Action string
	// PanelSystem marks a change the panel itself builds for its own
	// components (monitoring): it may write server-panel-system.
	PanelSystem bool
	// HelmRelease and MaxObjects are set by the Helm module only.
	HelmRelease string
	MaxObjects  int
	// ReplaceTemplate writes the workload's whole pod template instead of
	// merging it (a rollback): fields other tools added since are dropped.
	ReplaceTemplate bool
	// Merge writes the objects as strategic merge patches (quick actions:
	// scale, image, restart): only the fields given change. An apply by
	// the panel's own field manager would instead drop every field the
	// panel set before and leaves out now (selector, ports, env …).
	Merge bool
}

// Result is what the cluster answered for one object.
type Result struct {
	Kind      string `json:"kind"`
	Namespace string `json:"namespace,omitempty"`
	Name      string `json:"name"`
	Action    string `json:"action"`
	Error     string `json:"error,omitempty"`
}

func digest(objects []map[string]any) string {
	data, _ := json.Marshal(objects)
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// PolicyFor builds the policy context of a user in a cluster.
func (s *Service) PolicyFor(ctx context.Context, user hosts.User, cluster Cluster, client *Client) PolicyContext {
	return PolicyContext{
		Role:     user.Role,
		Projects: s.projectsOf(ctx, user, cluster),
		Unlocked: s.unlocked(cluster.ID),
		Now:      s.now(),
		Current: func(object map[string]any) map[string]any {
			current, _ := s.current(ctx, client, object)
			return current
		},
	}
}

// projectsOf lists the namespaces a member may change: of the projects it
// was added to, those where the cluster lets it update deployments (an
// operator member, not a viewer).
func (s *Service) projectsOf(ctx context.Context, user hosts.User, cluster Cluster) []string {
	if user.Role != RoleMember {
		return nil
	}
	deployments, _ := LookupResource("deployments")
	var out []string
	for _, name := range s.memberNamespaces(ctx, cluster, s.username(ctx, user)) {
		if SystemNamespaces[name] {
			continue
		}
		if allowed, err := s.Can(ctx, user, cluster, "update", deployments, name); err == nil && allowed {
			out = append(out, name)
		}
	}
	return out
}

// current reads an object as the panel account (nil when it does not exist).
func (s *Service) current(ctx context.Context, client *Client, object map[string]any) (map[string]any, error) {
	resource, namespace, name, err := locate(object)
	if err != nil {
		return nil, err
	}
	var out map[string]any
	if err := client.Do(ctx, Request{Path: resource.Path(namespace, name)}, &out); err != nil {
		if IsStatus(err, 404) {
			return nil, nil
		}
		return nil, err
	}
	out["kind"], out["apiVersion"] = resource.Kind, resource.APIVersion()
	return out, nil
}

func locate(object map[string]any) (Resource, string, string, error) {
	apiVersion, _ := object["apiVersion"].(string)
	kind, _ := object["kind"].(string)
	resource, ok := ResourceForKind(apiVersion, kind)
	if !ok {
		return Resource{}, "", "", fmt.Errorf("%w: unsupported kind %s %s", ErrInvalid, apiVersion, kind)
	}
	name := str(object, "metadata", "name")
	namespace := str(object, "metadata", "namespace")
	if !segment.MatchString(name) || (resource.Namespaced && !segment.MatchString(namespace)) {
		return Resource{}, "", "", fmt.Errorf("%w: %s needs a valid name and namespace", ErrInvalid, kind)
	}
	if !resource.Namespaced {
		namespace = ""
	}
	return resource, namespace, name, nil
}

// Plan runs steps 3 to 7 without changing anything.
func (s *Service) Plan(ctx context.Context, user hosts.User, clusterID string, objects []map[string]any) (Plan, error) {
	return s.plan(ctx, user, clusterID, objects, false)
}

func (s *Service) plan(ctx context.Context, user hosts.User, clusterID string, objects []map[string]any, panelSystem bool) (Plan, error) {
	return s.planWith(ctx, user, clusterID, objects, planOptions{PanelSystem: panelSystem})
}

// planOptions widen a plan for changes the panel builds itself.
type planOptions struct {
	PanelSystem bool
	// HelmRelease ("namespace/name") lets a Helm change write the objects
	// of that release, which are otherwise read-only.
	HelmRelease string
	// Max objects in one change (50 when zero).
	Max int
	// ReplaceTemplate and Merge: see ApplyInput.
	ReplaceTemplate bool
	Merge           bool
}

func (s *Service) planWith(ctx context.Context, user hosts.User, clusterID string, objects []map[string]any, options planOptions) (Plan, error) {
	cluster, err := s.Cluster(ctx, user, clusterID)
	if err != nil {
		return Plan{}, err
	}
	limit := options.Max
	if limit <= 0 {
		limit = 50
	}
	if len(objects) == 0 || len(objects) > limit {
		return Plan{}, fmt.Errorf("%w: submit between 1 and %d objects", ErrInvalid, limit)
	}
	client, err := s.client(ctx, cluster)
	if err != nil {
		return Plan{}, err
	}
	discoverKinds(ctx, client, objects)
	for _, object := range objects {
		if _, _, _, err := locate(object); err != nil {
			return Plan{}, err
		}
		// YAML copied from the panel shows hidden values as a placeholder;
		// writing it back would replace the real value with the text.
		if path := placeholderPath(object, ""); path != "" {
			return Plan{}, fmt.Errorf("%w: %s %s still contains the hidden-value placeholder %s at %s; enter the real value or remove that field", ErrInvalid, str(object, "kind"), str(object, "metadata", "name"), Hidden, path)
		}
	}
	plan := Plan{Digest: digest(objects), Objects: []ObjectPlan{}}
	// Every object's current state and dry run are independent reads: they
	// run side by side (a cluster behind a remote Agent answers each a
	// round trip later, so one after another a 14-object change took a
	// minute to preview).
	currents := make([]map[string]any, len(objects))
	forEach(len(objects), planParallel, func(i int) { currents[i], _ = s.current(ctx, client, objects[i]) })
	known := map[string]map[string]any{}
	for i, object := range objects {
		known[objectKey(object)] = currents[i]
	}
	policy := s.PolicyFor(ctx, user, cluster, client)
	policy.PanelSystem, policy.HelmRelease = options.PanelSystem, options.HelmRelease
	lookup := policy.Current
	policy.Current = func(object map[string]any) map[string]any {
		if current, ok := known[objectKey(object)]; ok {
			return current
		}
		return lookup(object)
	}
	plan.Decision = Evaluate(policy, objects)
	plan.Checks = s.businessChecks(ctx, client, cluster, objects, currents)
	if imgWarnings := s.checkImageScanWarnings(ctx, cluster.ID, objects); len(imgWarnings) > 0 {
		plan.Checks = append(plan.Checks, imgWarnings...)
	}
	for _, check := range plan.Checks {
		if strings.HasPrefix(check.Code, "BLOCK_") {
			plan.Blocked = true
		}
	}
	if !plan.Decision.Allowed {
		plan.Blocked = true
		return plan, nil
	}
	// Namespaces this change creates: a dry run of an object inside one
	// fails (the namespace is not stored by a dry run), so those objects
	// are previewed as written and checked when they are applied.
	creating := map[string]bool{}
	for i, object := range objects {
		if str(object, "kind") == "Namespace" && currents[i] == nil {
			creating[str(object, "metadata", "name")] = true
		}
	}
	as := s.Identity(ctx, user)
	items := make([]ObjectPlan, len(objects))
	errs := make([]error, len(objects))
	forEach(len(objects), planParallel, func(i int) {
		object := objects[i]
		item := ObjectPlan{Kind: str(object, "kind"), Namespace: str(object, "metadata", "namespace"), Name: str(object, "metadata", "name"), Action: "create"}
		if currents[i] != nil {
			item.Action = "update"
		}
		defer func() { items[i] = item }()
		if currents[i] == nil && creating[item.Namespace] {
			item.Diff, item.ChangedSecretKeys = diffObjects(nil, object)
			return
		}
		if options.ReplaceTemplate {
			result, err := replaceTemplate(ctx, client, as, object, true)
			if err != nil {
				errs[i] = fmt.Errorf("%s %s: %w", item.Kind, item.Name, translate(err))
				return
			}
			item.Diff, item.ChangedSecretKeys = diffObjects(currents[i], result)
			if item.Diff == "" {
				item.Action = "unchanged"
			}
			return
		}
		if options.Merge {
			result, err := mergeObject(ctx, client, as, object, true)
			if err != nil {
				errs[i] = fmt.Errorf("%s %s: %w", item.Kind, item.Name, translate(err))
				return
			}
			item.Diff, item.ChangedSecretKeys = diffObjects(currents[i], result)
			if currents[i] != nil && item.Diff == "" {
				item.Action = "unchanged"
			}
			return
		}
		result, err := applyObject(ctx, client, as, object, true, false)
		if err != nil {
			if conflicts := conflictFields(err); len(conflicts) > 0 {
				item.Conflicts = conflicts
				result, err = applyObject(ctx, client, as, object, true, true)
			}
		}
		if err != nil {
			errs[i] = fmt.Errorf("%s %s: %w", item.Kind, item.Name, translate(err))
			return
		}
		item.Diff, item.ChangedSecretKeys = diffObjects(currents[i], result)
		if currents[i] != nil && item.Diff == "" && len(item.ChangedSecretKeys) == 0 {
			item.Action = "unchanged"
		}
	})
	for i := range objects {
		if errs[i] != nil {
			plan.Objects = items[:i]
			return plan, errs[i]
		}
	}
	plan.Objects = items
	return plan, nil
}

// planParallel bounds how many reads one preview sends to a cluster at once.
const planParallel = 8

func objectKey(object map[string]any) string {
	return str(object, "apiVersion") + "|" + str(object, "kind") + "|" + str(object, "metadata", "namespace") + "|" + str(object, "metadata", "name")
}

// Apply re-checks everything and then writes (steps 3 to 10).
func (s *Service) Apply(ctx context.Context, user hosts.User, clusterID string, input ApplyInput) ([]Result, error) {
	plan, err := s.planWith(ctx, user, clusterID, input.Objects, planOptions{PanelSystem: input.PanelSystem, HelmRelease: input.HelmRelease, Max: input.MaxObjects, ReplaceTemplate: input.ReplaceTemplate, Merge: input.Merge})
	if err != nil {
		return nil, err
	}
	if err := checkApply(plan, input); err != nil {
		return nil, err
	}
	cluster, _ := s.Cluster(ctx, user, clusterID)
	client, err := s.client(ctx, cluster)
	if err != nil {
		return nil, err
	}
	return s.write(ctx, user, cluster, client, plan, input, 0, len(input.Objects))
}

// checkApply verifies a confirmed change against its fresh plan: the same
// objects as previewed, nothing blocked, every confirmation given and no
// field conflict unless taking over.
func checkApply(plan Plan, input ApplyInput) error {
	if input.Digest != "" && input.Digest != plan.Digest {
		return fmt.Errorf("%w: the change differs from the one that was previewed", ErrInvalid)
	}
	if plan.Blocked {
		return fmt.Errorf("%w: %s", ErrDenied, blockedReason(plan))
	}
	confirmed := map[string]bool{}
	for _, item := range input.Confirmed {
		confirmed[item] = true
	}
	for _, need := range plan.Decision.Confirmations {
		if !confirmed[fmt.Sprintf("%d:%s", need.Index, need.Code)] {
			return fmt.Errorf("%w: confirm %s on %s %s first", ErrInvalid, need.Code, need.Kind, need.Name)
		}
	}
	for _, item := range plan.Objects {
		if len(item.Conflicts) > 0 && !input.TakeOver {
			return fmt.Errorf("%w: %s %s has fields managed elsewhere (%s)", ErrConflict, item.Kind, item.Name, strings.Join(item.Conflicts, ", "))
		}
	}
	return nil
}

// write applies input.Objects[from:to] of a checked plan as the user, one
// audit entry per object, stopping at the first failure.
func (s *Service) write(ctx context.Context, user hosts.User, cluster Cluster, client *Client, plan Plan, input ApplyInput, from, to int) ([]Result, error) {
	as := s.Identity(ctx, user)
	action := input.Action
	if action == "" {
		action = "k8s.apply"
	}
	var results []Result
	var failed error
	// Namespaces go first: the objects inside one cannot be written before
	// it exists, whatever order the YAML lists them in.
	order := make([]int, 0, to-from)
	for i := from; i < to; i++ {
		if str(input.Objects[i], "kind") == "Namespace" {
			order = append(order, i)
		}
	}
	for i := from; i < to; i++ {
		if str(input.Objects[i], "kind") != "Namespace" {
			order = append(order, i)
		}
	}
	for _, i := range order {
		object := input.Objects[i]
		item := plan.Objects[i]
		result := Result{Kind: item.Kind, Namespace: item.Namespace, Name: item.Name, Action: item.Action}
		if item.Action != "unchanged" {
			write := func() error { _, err := applyObject(ctx, client, as, object, false, input.TakeOver); return err }
			if input.ReplaceTemplate {
				write = func() error { _, err := replaceTemplate(ctx, client, as, object, false); return err }
			} else if input.Merge {
				write = func() error { _, err := mergeObject(ctx, client, as, object, false); return err }
			}
			if err := write(); err != nil {
				result.Error = translate(err).Error()
				failed = err
			}
			if item.Kind == "RoleBinding" {
				forgetMembers(cluster.ID) // a project's members may have changed
			}
		}
		results = append(results, result)
		outcome, message := "success", fmt.Sprintf("%s %s/%s %s", item.Action, item.Namespace, item.Name, item.Kind)
		if result.Error != "" {
			outcome, message = "failed", message+": "+result.Error
		} else if len(item.ChangedSecretKeys) > 0 {
			message += " (secret keys changed: " + strings.Join(item.ChangedSecretKeys, ", ") + ")"
		}
		s.audit(ctx, user, action, cluster, outcome, message)
		if result.Error == "" {
			s.recordChange(ctx, s.username(ctx, user), cluster, action, item)
		}
		if failed != nil {
			break // later objects may depend on this one
		}
	}
	if failed != nil {
		return results, translate(failed)
	}
	return results, nil
}

func blockedReason(plan Plan) string {
	var parts []string
	for _, denial := range plan.Decision.Denials {
		parts = append(parts, fmt.Sprintf("%s %s: %s", denial.Kind, denial.Name, denial.En))
	}
	for _, check := range plan.Checks {
		if strings.HasPrefix(check.Code, "BLOCK_") {
			parts = append(parts, fmt.Sprintf("%s %s: %s", check.Kind, check.Name, check.En))
		}
	}
	return strings.Join(parts, "; ")
}

// applyObject server-side-applies one object as the user. Without force a
// field owned by another manager is a 409 conflict.
func applyObject(ctx context.Context, client *Client, as *Identity, object map[string]any, dryRun, force bool) (map[string]any, error) {
	resource, namespace, name, err := locate(object)
	if err != nil {
		return nil, err
	}
	body, err := json.Marshal(object)
	if err != nil {
		return nil, err
	}
	query := url.Values{"fieldManager": {FieldManager}}
	if force {
		query.Set("force", "true")
	}
	if dryRun {
		query.Set("dryRun", "All")
	}
	var out map[string]any
	err = client.Do(ctx, Request{Method: "PATCH", Path: resource.Path(namespace, name), Query: query, Body: body, ContentType: "application/apply-patch+yaml", As: as}, &out)
	if out != nil {
		out["kind"], out["apiVersion"] = resource.Kind, resource.APIVersion()
	}
	return out, err
}

// mergeObject writes one object as a strategic merge patch, the way
// kubectl scale and set image do: lists such as containers merge by name.
func mergeObject(ctx context.Context, client *Client, as *Identity, object map[string]any, dryRun bool) (map[string]any, error) {
	resource, namespace, name, err := locate(object)
	if err != nil {
		return nil, err
	}
	body, err := json.Marshal(object)
	if err != nil {
		return nil, err
	}
	query := url.Values{"fieldManager": {FieldManager}}
	if dryRun {
		query.Set("dryRun", "All")
	}
	var out map[string]any
	err = client.Do(ctx, Request{Method: "PATCH", Path: resource.Path(namespace, name), Query: query, Body: body, ContentType: "application/strategic-merge-patch+json", As: as}, &out)
	if out != nil {
		out["kind"], out["apiVersion"] = resource.Kind, resource.APIVersion()
	}
	return out, err
}

// replaceTemplate replaces a workload's spec.template as a whole (JSON
// patch), the way "kubectl rollout undo" does: unlike an apply, it also
// drops fields other managers added after that revision.
func replaceTemplate(ctx context.Context, client *Client, as *Identity, object map[string]any, dryRun bool) (map[string]any, error) {
	resource, namespace, name, err := locate(object)
	if err != nil {
		return nil, err
	}
	template := dig(object, "spec", "template")
	if template == nil {
		return nil, fmt.Errorf("%w: no pod template to restore", ErrInvalid)
	}
	body, err := json.Marshal([]any{map[string]any{"op": "replace", "path": "/spec/template", "value": template}})
	if err != nil {
		return nil, err
	}
	query := url.Values{"fieldManager": {FieldManager}}
	if dryRun {
		query.Set("dryRun", "All")
	}
	var out map[string]any
	err = client.Do(ctx, Request{Method: "PATCH", Path: resource.Path(namespace, name), Query: query, Body: body, ContentType: "application/json-patch+json", As: as}, &out)
	if out != nil {
		out["kind"], out["apiVersion"] = resource.Kind, resource.APIVersion()
	}
	return out, err
}

// conflictFields reads the fields named in a 409 apply conflict.
func conflictFields(err error) []string {
	var status *StatusError
	if !errors.As(err, &status) || status.Code != 409 {
		return nil
	}
	// "Apply failed with 2 conflicts: conflicts with \"kubectl\" using apps/v1:\n- .spec.replicas\n- …"
	var fields []string
	for _, line := range strings.Split(status.Message, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "- .") {
			fields = append(fields, strings.TrimPrefix(line, "- "))
		} else if strings.Contains(line, "conflict with") || strings.Contains(line, "conflicts with") {
			fields = append(fields, line)
		}
	}
	if len(fields) == 0 {
		fields = []string{status.Message}
	}
	return fields
}

// volatile fields never shown in a diff.
func cleanForDiff(object map[string]any) map[string]any {
	if object == nil {
		return nil
	}
	out := Redact(object)
	delete(out, "status")
	if metadata, ok := out["metadata"].(map[string]any); ok {
		for _, key := range []string{"resourceVersion", "generation", "uid", "creationTimestamp", "selfLink"} {
			delete(metadata, key)
		}
		if annotations, ok := metadata["annotations"].(map[string]any); ok {
			delete(annotations, "deployment.kubernetes.io/revision")
			if len(annotations) == 0 {
				delete(metadata, "annotations")
			}
		}
	}
	return out
}

// diffObjects returns a unified line diff of the redacted YAML and, for
// Secrets, which keys change (compared before redaction, never shown).
func diffObjects(before, after map[string]any) (string, []string) {
	var secretKeys []string
	if str(after, "kind") == "Secret" {
		old := secretValues(before)
		next := secretValues(after)
		for key, value := range next {
			if old[key] != value {
				secretKeys = append(secretKeys, key)
			}
		}
		for key := range old {
			if _, ok := next[key]; !ok {
				secretKeys = append(secretKeys, key)
			}
		}
		sort.Strings(secretKeys)
	}
	left, right := "", ToYAML(cleanForDiff(after))
	if before != nil {
		left = ToYAML(cleanForDiff(before))
	}
	if left == right {
		return "", secretKeys
	}
	return lineDiff(left, right), secretKeys
}

func secretValues(object map[string]any) map[string]string {
	out := map[string]string{}
	for _, field := range []string{"data", "stringData"} {
		values, _ := object[field].(map[string]any)
		for key, value := range values {
			sum := sha256.Sum256([]byte(fmt.Sprint(value)))
			out[key] = hex.EncodeToString(sum[:8])
		}
	}
	return out
}

// lineDiff is a small LCS diff with three lines of context.
func lineDiff(a, b string) string {
	x, y := strings.Split(strings.TrimRight(a, "\n"), "\n"), strings.Split(strings.TrimRight(b, "\n"), "\n")
	if a == "" {
		x = nil
	}
	if len(x)*len(y) > 4_000_000 {
		return "- (previous version)\n+ (new version, too large to compare)"
	}
	lcs := make([][]int, len(x)+1)
	for i := range lcs {
		lcs[i] = make([]int, len(y)+1)
	}
	for i := len(x) - 1; i >= 0; i-- {
		for j := len(y) - 1; j >= 0; j-- {
			if x[i] == y[j] {
				lcs[i][j] = lcs[i+1][j+1] + 1
			} else if lcs[i+1][j] >= lcs[i][j+1] {
				lcs[i][j] = lcs[i+1][j]
			} else {
				lcs[i][j] = lcs[i][j+1]
			}
		}
	}
	type line struct {
		op   byte
		text string
	}
	var lines []line
	i, j := 0, 0
	for i < len(x) || j < len(y) {
		switch {
		case i < len(x) && j < len(y) && x[i] == y[j]:
			lines = append(lines, line{' ', x[i]})
			i++
			j++
		case i < len(x) && (j == len(y) || lcs[i+1][j] >= lcs[i][j+1]):
			lines = append(lines, line{'-', x[i]})
			i++
		default:
			lines = append(lines, line{'+', y[j]})
			j++
		}
	}
	const context = 3
	keep := make([]bool, len(lines))
	for index, l := range lines {
		if l.op != ' ' {
			for k := max(0, index-context); k <= min(len(lines)-1, index+context); k++ {
				keep[k] = true
			}
		}
	}
	var out strings.Builder
	skipped := false
	for index, l := range lines {
		if !keep[index] {
			skipped = true
			continue
		}
		if skipped {
			out.WriteString("@@\n")
			skipped = false
		}
		out.WriteByte(l.op)
		out.WriteByte(' ')
		out.WriteString(l.text)
		out.WriteByte('\n')
	}
	return out.String()
}

// placeholderPath finds a value equal to the redaction placeholder.
func placeholderPath(node any, path string) string {
	switch value := node.(type) {
	case string:
		if value == Hidden {
			return path
		}
	case map[string]any:
		keys := make([]string, 0, len(value))
		for key := range value {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		for _, key := range keys {
			if found := placeholderPath(value[key], path+"."+key); found != "" {
				return found
			}
		}
	case []any:
		for index, child := range value {
			if found := placeholderPath(child, fmt.Sprintf("%s[%d]", path, index)); found != "" {
				return found
			}
		}
	}
	return ""
}
