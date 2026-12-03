package aitools

import (
	"context"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"syscall"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/ai"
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

func (d *Deps) workflowAndVerifierTools() []ai.LocalTool {
	return []ai.LocalTool{
		{
			Name:     "panel_workflow_manage",
			ReadOnly: true,
			Description: "管理持久化的多步骤 AI 自动化工作流（落库保存进度、幂等键、验收状态与授权合同，重启或长审批不丢步）：" +
				"create 创建计划并落库；advance 更新某一步状态与验收结果；get/list 读取当前进度；rollback 标记整单回滚。",
			Parameters: object(map[string]any{
				"action":         map[string]any{"type": "string", "enum": []string{"create", "advance", "get", "list", "rollback"}},
				"workflowId":     str("advance/get/rollback 时的工作流 ID"),
				"conversationId": str("create/list 时可选的会话 ID"),
				"goal":           str("create 时的用户目标"),
				"scenario":       str("create 时的场景标识"),
				"steps": map[string]any{
					"type": "array",
					"items": map[string]any{
						"type": "object",
						"properties": map[string]any{
							"title": str("步骤标题"),
							"tool":  str("预计调用的工具名"),
							"risk":  map[string]any{"type": "string", "enum": []string{"read", "L1", "L2", "L3"}},
						},
					},
					"description": "create 时的步骤列表",
				},
				"stepIndex":      integer("advance 时的步骤序号（从 0 开始）"),
				"status":         map[string]any{"type": "string", "enum": []string{"pending", "running", "waiting_approval", "verifying", "succeeded", "failed", "skipped", "rolled_back"}},
				"idempotencyKey": str("advance 时的幂等键，防止重复执行"),
				"evidence":       str("advance 时的关键输出摘要"),
				"verifyStatus":   map[string]any{"type": "string", "enum": []string{"passed", "failed"}},
				"verifyNote":     str("advance 时的后置验收说明"),
				"reason":         str("rollback 时的回滚原因"),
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
				"stepIndex":  integer("可选：配合 workflowId 指定步骤序号"),
			}, "category", "target"),
			Run: d.runVerifyAction,
		},
	}
}

func (d *Deps) runWorkflowManage(ctx context.Context, call ai.LocalCall) (any, error) {
	if d.AI == nil {
		return nil, fmt.Errorf("ai workflow service unavailable")
	}
	userID := call.UserID
	switch arg(call.Arguments, "action") {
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
			steps = append(steps, ai.WorkflowStepSpec{Title: title, Tool: tool, Risk: risk})
		}
		return d.AI.CreateWorkflow(ctx, userID, ai.WorkflowCreateInput{
			ConversationID: arg(call.Arguments, "conversationId"),
			Goal:           arg(call.Arguments, "goal"),
			Scenario:       arg(call.Arguments, "scenario"),
			Steps:          steps,
			AutoRollback:   true,
		})
	case "advance":
		return d.AI.UpdateWorkflowStep(ctx, userID, arg(call.Arguments, "workflowId"), ai.WorkflowStepUpdateInput{
			StepIndex:      intArg(call.Arguments, "stepIndex", 0, 0, 100),
			Status:         arg(call.Arguments, "status"),
			IdempotencyKey: arg(call.Arguments, "idempotencyKey"),
			Evidence:       arg(call.Arguments, "evidence"),
			VerifyStatus:   arg(call.Arguments, "verifyStatus"),
			VerifyNote:     arg(call.Arguments, "verifyNote"),
			Error:          arg(call.Arguments, "error"),
		})
	case "get":
		return d.AI.GetWorkflow(ctx, userID, arg(call.Arguments, "workflowId"))
	case "list":
		list, err := d.AI.ListWorkflows(ctx, userID, arg(call.Arguments, "conversationId"), 20)
		if err != nil {
			return nil, err
		}
		return map[string]any{"workflows": list}, nil
	case "rollback":
		return d.AI.RollbackWorkflow(ctx, userID, arg(call.Arguments, "workflowId"), arg(call.Arguments, "reason"))
	default:
		return nil, ai.ErrWorkflowInvalid
	}
}

func (d *Deps) runVerifyAction(ctx context.Context, call ai.LocalCall) (any, error) {
	category := strings.ToLower(strings.TrimSpace(arg(call.Arguments, "category")))
	target := strings.TrimSpace(arg(call.Arguments, "target"))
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

	if wfID := arg(call.Arguments, "workflowId"); wfID != "" && d.AI != nil {
		vStatus := "passed"
		st := ai.StepSucceeded
		if !res.Passed {
			vStatus = "failed"
			st = ai.StepFailed
		}
		_, _ = d.AI.UpdateWorkflowStep(ctx, call.UserID, wfID, ai.WorkflowStepUpdateInput{
			StepIndex:    intArg(call.Arguments, "stepIndex", 0, 0, 100),
			Status:       st,
			VerifyStatus: vStatus,
			VerifyNote:   res.Summary,
		})
	}
	return res, nil
}
