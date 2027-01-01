package aitools

import (
	"context"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/ai"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/netguard"
)

// verifyLoopbackForTests lets tests probe their local servers.
var verifyLoopbackForTests = false

// verifyDialer reaches LAN hosts (the hosts the panel manages) but never the
// panel's own loopback services or a cloud metadata address: the AI runs
// this probe without asking, so it must not become a port scanner of the
// panel server.
func verifyDialer(timeout time.Duration) *net.Dialer {
	guard := netguard.Control(true)
	if verifyLoopbackForTests {
		return &net.Dialer{Timeout: timeout}
	}
	return &net.Dialer{Timeout: timeout, Control: func(network, address string, raw syscall.RawConn) error {
		host, _, _ := net.SplitHostPort(address)
		if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
			return netguard.ErrBlocked
		}
		return guard(network, address, raw)
	}}
}

// Post-action verification & durable workflow tools (Stage 1):
// - panel_workflow_manage: persists multi-step execution state & contracts in DB
// - panel_verify_action: runs real post-change verification probes (HTTP/TCP/K8s)
//   and records verification evidence directly onto the workflow step.

type VerificationResult struct {
	Passed              bool   `json:"passed"`
	Category            string `json:"category"` // http | tcp | k8s
	Target              string `json:"target"`
	StatusCode          int    `json:"statusCode,omitempty"`
	LatencyMs           int64  `json:"latencyMs"`
	Summary             string `json:"summary"`
	RetryRecommended    bool   `json:"retryRecommended"`
	RollbackRecommended bool   `json:"rollbackRecommended"`
}

// VerificationPassed lets the plan executor consume a typed result without
// importing this package or serializing the receipt.
func (r VerificationResult) VerificationPassed() bool { return r.Passed }

func (d *Deps) workflowAndVerifierTools() []ai.LocalTool {
	return []ai.LocalTool{
		{
			Name:         "panel_workflow_manage",
			Risk:         "L1",
			NeedsConfirm: func(map[string]any) bool { return false },
			NoVerify:     "只记录本会话的工作流进度，返回保存后的状态。",
			NoUndo:       "可结束流程并撤销其权限，恢复资源需另行操作。",
			Description:  "管理当前会话的持久化工作流。create 创建计划；advance 仅报告当前步骤的进度，不能代替实际操作和验收；get/list 查进度；rollback 仅结束流程并撤销授权，不会恢复资源。暂停或待审批时等待用户操作。",
			Parameters: object(map[string]any{
				"action":     map[string]any{"type": "string", "enum": []string{"create", "advance", "get", "list", "rollback"}},
				"workflowId": str("advance/get/rollback 时的工作流 ID"),
				"goal":       str("create 时的用户目标"),
				"scenario":   str("create 时的场景标识"),
				"steps": map[string]any{
					"type": "array",
					"items": map[string]any{
						"type": "object",
						"properties": map[string]any{
							"title": str("步骤标题"),
							"tool":  str("预计调用的工具名"),
							"risk":  map[string]any{"type": "string", "enum": []string{"read", "L1", "L2", "L3"}},
							"arguments": object(map[string]any{
								"service":  str("仅 host_service_action 填写服务名"),
								"action":   enum("服务操作", "start", "stop", "restart", "reload", "enable", "disable"),
								"engine":   enum("仅 db_backup_now 填写数据库类型", "mysql", "postgresql"),
								"database": str("要备份的数据库名"),
							}),
						},
					},
					"description": "create 时的步骤列表",
				},
				"stepIndex":      integer("advance 时的步骤序号（从 0 开始）"),
				"status":         map[string]any{"type": "string", "enum": []string{"running", "waiting_approval", "verifying", "succeeded", "failed", "skipped"}},
				"idempotencyKey": str("advance 时的幂等键，防止重复执行"),
				"evidence":       str("advance 时的关键输出摘要"),
				"verifyStatus":   map[string]any{"type": "string", "enum": []string{"passed", "failed"}},
				"verifyNote":     str("advance 时的后置验收说明"),
				"error":          str("advance 时的失败原因"),
				"reason":         str("rollback 时的结束原因"),
			}, "action"),
			Run: d.runWorkflowManage,
		},
		{
			Name:     "panel_verify_action",
			ReadOnly: true,
			Description: "强制后置验收探针：在任何配置修改、建站、放行端口或 K8s 发布后自动验证实际生效状态（http 站点状态码与延迟、tcp 端口连通性、k8s 集群高可用/节点健康），" +
				"并可将验收结果直接写回持久化工作流步骤；验收不通过时会明确提示是否需要反思重试或回滚。",
			Parameters: object(map[string]any{
				"category":   map[string]any{"type": "string", "enum": []string{"http", "tcp", "k8s"}},
				"target":     str("验收目标：http 为完整 URL（如 https://example.com）；tcp 为 host:port；k8s 为 clusterId"),
				"namespace":  str("k8s 可选命名空间"),
				"workflowId": str("可选：自动将验收结果写回该工作流 ID"),
				"stepIndex":  integer("关联工作流时必填，当前步骤的序号（从 0 开始）"),
			}, "category", "target"),
			Run: d.runVerifyAction,
		},
	}
}

// Workflow IDs and arguments supplied by the model never define its session.
func (d *Deps) scopedWorkflow(ctx context.Context, call ai.LocalCall, write bool) (ai.AgentWorkflow, error) {
	if d.AI == nil || strings.TrimSpace(call.ConversationID) == "" || (write && hosts.RoleCap(call.Role) < hosts.LevelOperate) {
		return ai.AgentWorkflow{}, ai.ErrWorkflowInvalid
	}
	if id := arg(call.Arguments, "conversationId"); id != "" && id != call.ConversationID {
		return ai.AgentWorkflow{}, ai.ErrWorkflowInvalid
	}
	id := arg(call.Arguments, "workflowId")
	if id == "" {
		return ai.AgentWorkflow{}, ai.ErrWorkflowInvalid
	}
	wf, err := d.AI.GetWorkflow(ctx, call.UserID, id)
	if err != nil {
		return ai.AgentWorkflow{}, err
	}
	if wf.ConversationID != call.ConversationID {
		return ai.AgentWorkflow{}, ai.ErrWorkflowNotFound
	}
	return wf, nil
}

func workflowStepIndex(raw any, wf ai.AgentWorkflow) (int, error) {
	// Never coerce missing, fractional or out-of-range arguments to step 0.
	var index int
	switch n := raw.(type) {
	case int:
		index = n
	case float64:
		if n < 0 || n >= float64(len(wf.Steps)) || n != float64(int(n)) {
			return 0, ai.ErrWorkflowInvalid
		}
		index = int(n)
	default:
		return 0, ai.ErrWorkflowInvalid
	}
	if index < 0 || index >= len(wf.Steps) {
		return 0, ai.ErrWorkflowInvalid
	}
	return index, nil
}

func (d *Deps) runWorkflowManage(ctx context.Context, call ai.LocalCall) (any, error) {
	if d.AI == nil || strings.TrimSpace(call.ConversationID) == "" {
		return nil, ai.ErrWorkflowInvalid
	}
	if id := arg(call.Arguments, "conversationId"); id != "" && id != call.ConversationID {
		return nil, ai.ErrWorkflowInvalid
	}
	userID := call.UserID
	action := arg(call.Arguments, "action")
	if action != "get" && action != "list" && hosts.RoleCap(call.Role) < hosts.LevelOperate {
		return nil, ai.ErrWorkflowInvalid
	}
	switch action {
	case "create":
		rawSteps, _ := call.Arguments["steps"].([]any)
		steps := make([]ai.WorkflowStepSpec, 0, len(rawSteps))
		for _, item := range rawSteps {
			m, ok := item.(map[string]any)
			if !ok {
				continue
			}
			title, _ := m["title"].(string)
			tool, _ := m["tool"].(string)
			risk, _ := m["risk"].(string)
			var arguments map[string]string
			if raw, exists := m["arguments"]; exists {
				values, ok := raw.(map[string]any)
				if !ok || len(values) > 2 {
					return nil, ai.ErrWorkflowInvalid
				}
				arguments = make(map[string]string, len(values))
				for name, value := range values {
					text, ok := value.(string)
					if !ok {
						return nil, ai.ErrWorkflowInvalid
					}
					arguments[name] = text
				}
			}
			steps = append(steps, ai.WorkflowStepSpec{Title: title, Tool: tool, Risk: risk, Arguments: arguments})
		}
		return d.AI.CreateWorkflow(ctx, userID, ai.WorkflowCreateInput{
			ConversationID: call.ConversationID,
			Goal:           arg(call.Arguments, "goal"),
			Scenario:       arg(call.Arguments, "scenario"),
			Steps:          steps,
		})
	case "advance":
		wf, err := d.scopedWorkflow(ctx, call, true)
		if err != nil {
			return nil, err
		}
		index, err := workflowStepIndex(call.Arguments["stepIndex"], wf)
		if err != nil {
			return nil, err
		}
		return d.AI.UpdateWorkflowStep(ctx, userID, wf.ID, ai.WorkflowStepUpdateInput{
			StepIndex:      index,
			Status:         arg(call.Arguments, "status"),
			IdempotencyKey: arg(call.Arguments, "idempotencyKey"),
			Evidence:       arg(call.Arguments, "evidence"),
			VerifyStatus:   arg(call.Arguments, "verifyStatus"),
			VerifyNote:     arg(call.Arguments, "verifyNote"),
			Error:          arg(call.Arguments, "error"),
		})
	case "get":
		return d.scopedWorkflow(ctx, call, false)
	case "list":
		list, err := d.AI.ListWorkflows(ctx, userID, call.ConversationID, 20)
		if err != nil {
			return nil, err
		}
		return map[string]any{"workflows": list}, nil
	case "rollback":
		wf, err := d.scopedWorkflow(ctx, call, true)
		if err != nil {
			return nil, err
		}
		return d.AI.RollbackWorkflow(ctx, userID, wf.ID, arg(call.Arguments, "reason"))
	default:
		return nil, ai.ErrWorkflowInvalid
	}
}

func (d *Deps) runVerifyAction(ctx context.Context, call ai.LocalCall) (any, error) {
	category := strings.ToLower(strings.TrimSpace(arg(call.Arguments, "category")))
	target := strings.TrimSpace(arg(call.Arguments, "target"))
	wfID := arg(call.Arguments, "workflowId")
	var index int
	if wfID != "" {
		wf, err := d.scopedWorkflow(ctx, call, true)
		if err != nil {
			return nil, err
		}
		index, err = workflowStepIndex(call.Arguments["stepIndex"], wf)
		if err != nil || index != wf.CurrentStep || (wf.Status != ai.WorkflowRunning && wf.Status != ai.WorkflowVerifying) ||
			wf.Steps[index].ClaimedAt != nil || slices.Contains(wf.Contract.AutoStepIDs, wf.Steps[index].ID) {
			return nil, ai.ErrWorkflowInvalid
		}
	}
	started := time.Now()
	var res VerificationResult
	res.Category = category
	res.Target = target

	switch category {
	case "http":
		parsed, err := url.Parse(target)
		if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
			return nil, fmt.Errorf("invalid http verification target %q", target)
		}
		httpCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
		defer cancel()
		req, err := http.NewRequestWithContext(httpCtx, http.MethodGet, parsed.String(), nil)
		if err != nil {
			return nil, err
		}
		client := &http.Client{Timeout: 8 * time.Second, Transport: &http.Transport{Proxy: http.ProxyFromEnvironment, DialContext: verifyDialer(5 * time.Second).DialContext, TLSHandshakeTimeout: 5 * time.Second}}
		resp, err := client.Do(req)
		res.LatencyMs = time.Since(started).Milliseconds()
		var unknownAuthority x509.UnknownAuthorityError
		var invalidCertificate x509.CertificateInvalidError
		var wrongHost x509.HostnameError
		if err != nil && (errors.As(err, &unknownAuthority) || errors.As(err, &invalidCertificate) || errors.As(err, &wrongHost)) {
			// The site answers; its certificate is the problem (not issued
			// yet, self-signed, expired): fixing it is not a rollback.
			res.Summary = "HTTPS 证书不受信任：" + err.Error()
			res.RetryRecommended = true
		} else if err != nil {
			res.Passed = false
			res.Summary = "HTTP 探针连接失败：" + err.Error()
			res.RetryRecommended = true
			res.RollbackRecommended = true
		} else {
			_ = resp.Body.Close()
			res.StatusCode = resp.StatusCode
			// A protected page (401/403) is up; 404 and other errors are
			// not what a change should leave behind.
			res.Passed = resp.StatusCode < 400 || resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden
			if res.Passed {
				res.Summary = fmt.Sprintf("HTTP %d 正常响应（%dms）", resp.StatusCode, res.LatencyMs)
			} else {
				res.Summary = fmt.Sprintf("HTTP %d 异常响应（%dms）", resp.StatusCode, res.LatencyMs)
				res.RetryRecommended = true
				res.RollbackRecommended = true
			}
		}
	case "tcp":
		host, port, err := net.SplitHostPort(target)
		if err != nil || host == "" || port == "" {
			return nil, fmt.Errorf("invalid tcp verification target %q (expected host:port)", target)
		}
		dialer := verifyDialer(5 * time.Second)
		conn, err := dialer.DialContext(ctx, "tcp", net.JoinHostPort(host, port))
		res.LatencyMs = time.Since(started).Milliseconds()
		if err != nil {
			res.Passed = false
			res.Summary = "TCP 端口不可达：" + err.Error()
			res.RetryRecommended = true
			res.RollbackRecommended = true
		} else {
			_ = conn.Close()
			res.Passed = true
			res.Summary = fmt.Sprintf("TCP %s 连通正常（%dms）", target, res.LatencyMs)
		}
	case "k8s":
		if d.K8s == nil {
			return nil, fmt.Errorf("kubernetes service unavailable")
		}
		if err := k8sAllows(ctx, target, arg(call.Arguments, "namespace"), false); err != nil {
			return nil, err
		}
		user := d.k8sUser(ctx, call)
		report, err := d.K8s.NodeHealthLinks(ctx, user, target)
		res.LatencyMs = time.Since(started).Milliseconds()
		if err != nil {
			res.Passed = false
			res.Summary = "K8s 集群状态读取失败：" + err.Error()
			res.RetryRecommended = true
		} else if len(report.Nodes) == 0 {
			res.Summary = "未获取到集群节点，无法确认就绪状态"
			res.RetryRecommended = true
		} else if report.NotReadyCount > 0 {
			res.Passed = false
			res.Summary = fmt.Sprintf("检测到 %d 个节点未就绪", report.NotReadyCount)
			res.RollbackRecommended = true
		} else {
			res.Passed = true
			res.Summary = fmt.Sprintf("集群 %d 个节点全部 Ready（%dms）", len(report.Nodes), res.LatencyMs)
		}
	default:
		return nil, fmt.Errorf("unsupported verification category %q", category)
	}

	if wfID != "" {
		vStatus := "passed"
		st := ai.StepSucceeded
		if !res.Passed {
			vStatus = "failed"
			st = ai.StepFailed
		}
		_, err := d.AI.UpdateWorkflowStep(ctx, call.UserID, wfID, ai.WorkflowStepUpdateInput{
			StepIndex:    index,
			VerifySource: "probe",
			Status:       st,
			VerifyStatus: vStatus,
			VerifyNote:   res.Summary,
		})
		if err != nil {
			return res, fmt.Errorf("探针已执行（%s），工作流未更新，请先核对进度，勿重复执行变更: %w", res.Summary, err)
		}
	}
	return res, nil
}
