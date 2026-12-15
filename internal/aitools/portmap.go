package aitools

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/dapenginfo/server-panel-v4/internal/ai"
	"github.com/dapenginfo/server-panel-v4/internal/portmap"
)

// portMapTools exposes intranet port forwarding: list and test mappings for
// everyone with host access; creating one is an admin action that needs a
// confirmation and an explicit client allowlist.
func (d *Deps) portMapTools(admin bool) []ai.LocalTool {
	if !d.definitions && (d.PortMap == nil) {
		return nil
	}
	tools := []ai.LocalTool{
		{Name: "port_mappings_list", ReadOnly: true, Description: "列出内网穿透（端口映射）规则：面板监听端口 → 主机本机或内网服务，含监听状态、连接数、流量、最近错误、允许的来源。", Parameters: object(map[string]any{"hostId": str("可选，按主机过滤")}), Run: d.listPortMappings},
		{Name: "port_mapping_test", ReadOnly: true, Description: "测试一条端口映射的目标是否可达：经 Agent 隧道或 SSH 连到目标，返回延迟和服务的欢迎信息（如 SSH/Redis/MySQL 版本）。", Parameters: object(map[string]any{"mappingId": str("映射 ID（port_mappings_list 返回的 id）")}, "mappingId"), Run: d.testPortMapping},
	}
	portRange := "面板设置里的端口范围"
	if d.PortMap != nil {
		low, high := d.PortMap.PortRange()
		portRange = fmt.Sprintf("%d–%d", low, high)
	}
	if admin {
		tools = append(tools, ai.LocalTool{Name: "port_mapping_create", ReadOnly: false, Risk: "L2", Description: "新建内网穿透：面板监听一个端口，把连接转发到主机本机（127.0.0.1）或其内网私有 IP 上的服务。必须提供允许访问的来源 IP/CIDR（向用户确认，不要自行使用 0.0.0.0/0）。需要用户确认。", Parameters: object(map[string]any{"hostId": str(hostIDHelp), "targetHost": str("目标地址：127.0.0.1 或主机内网中的私有 IP"), "targetPort": integer("目标端口"), "protocol": str("tcp（默认）或 udp；UDP 仅支持 Agent 主机"), "name": str("名称，可选"), "allowFrom": str("允许连接的来源 IP 或 CIDR，多个用逗号分隔"), "listenPort": integer("面板监听端口，可选，默认在 " + portRange + " 里自动分配；指定时也必须在这个范围内")}, "targetPort", "allowFrom"), Summary: func(arguments map[string]any) string {
			target := arg(arguments, "targetHost")
			if target == "" {
				target = "127.0.0.1"
			}
			return fmt.Sprintf("新建端口映射：%s:%v（主机 %s），仅允许 %s", target, arguments["targetPort"], arg(arguments, "hostId"), arg(arguments, "allowFrom"))
		}, Prepare: d.preparePortMapping, Run: d.createPortMapping})
	}
	return tools
}

func (d *Deps) listPortMappings(ctx context.Context, call ai.LocalCall) (any, error) {
	hostID := arg(call.Arguments, "hostId")
	items := []portmap.Status{}
	for _, item := range d.PortMap.List(d.user(call)) {
		if hostID == "" || item.HostID == hostID {
			items = append(items, item)
		}
	}
	return map[string]any{"mappings": items, "listenHost": d.PortMap.BindHost}, nil
}

func (d *Deps) testPortMapping(ctx context.Context, call ai.LocalCall) (any, error) {
	result, err := d.PortMap.Test(ctx, d.user(call), arg(call.Arguments, "mappingId"))
	if err != nil {
		return nil, err
	}
	return result, nil
}

func (d *Deps) createPortMapping(ctx context.Context, call ai.LocalCall) (any, error) {
	hostID, err := hostArg(call)
	if err != nil {
		return nil, err
	}
	allow := []string{}
	for _, item := range strings.FieldsFunc(arg(call.Arguments, "allowFrom"), func(r rune) bool { return r == ',' || r == ' ' || r == '，' }) {
		allow = append(allow, strings.TrimSpace(item))
	}
	if len(allow) == 0 {
		return nil, errors.New("allowFrom is required: ask the user which client IP or CIDR may connect")
	}
	status, err := d.PortMap.Create(d.user(call), portmap.Input{HostID: hostID, Name: arg(call.Arguments, "name"), TargetHost: arg(call.Arguments, "targetHost"), TargetPort: intArg(call.Arguments, "targetPort", 0, 0, 65535), Protocol: arg(call.Arguments, "protocol"), ListenPort: intArg(call.Arguments, "listenPort", 0, 0, 65535), AllowFrom: allow})
	if errors.Is(err, portmap.ErrPortRange) {
		low, high := d.PortMap.PortRange()
		return nil, fmt.Errorf("监听端口需要在 %d–%d 之间（面板设置的端口映射范围）；不指定 listenPort 会自动分配", low, high)
	}
	if err != nil {
		return nil, err
	}
	return map[string]any{"created": true, "mapping": status, "connect": fmt.Sprintf("<面板地址>:%d", status.ListenPort)}, nil
}

// preparePortMapping checks the listen port and renders the card with the
// host's name and where the panel listens.
func (d *Deps) preparePortMapping(ctx context.Context, call ai.LocalCall) (string, map[string]any, error) {
	hostID, err := hostArg(call)
	if err != nil {
		return "", nil, err
	}
	hostName := hostID
	if d.Hosts != nil {
		host, err := d.Hosts.AuthorizeHost(d.user(call), hostID)
		if err != nil {
			return "", nil, err
		}
		if host.Name != "" {
			hostName = host.Name
		}
	}
	listen := "自动分配"
	if port := intArg(call.Arguments, "listenPort", 0, 0, 65535); port > 0 {
		if d.PortMap != nil {
			low, high := d.PortMap.PortRange()
			if port < low || port > high {
				return "", nil, fmt.Errorf("监听端口需要在 %d–%d 之间（面板设置的端口映射范围）；不指定 listenPort 会自动分配", low, high)
			}
		}
		listen = fmt.Sprint(port)
	}
	target := arg(call.Arguments, "targetHost")
	if target == "" {
		target = "127.0.0.1"
	}
	protocol := strings.ToUpper(firstNonEmpty(arg(call.Arguments, "protocol"), "tcp"))
	return fmt.Sprintf("新建端口映射（%s）：面板端口 %s → 主机「%s」的 %s:%v\n仅允许来源：%s", protocol, listen, hostName, target, call.Arguments["targetPort"], arg(call.Arguments, "allowFrom")), nil, nil
}
