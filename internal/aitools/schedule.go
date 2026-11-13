package aitools

import (
	"context"
	"fmt"
	"strings"

	"github.com/dapenginfo/server-panel-v4/internal/ai"
	"github.com/dapenginfo/server-panel-v4/internal/aiauto"
)

var weekdayNames = []string{"周日", "周一", "周二", "周三", "周四", "周五", "周六"}

func taskFromArguments(arguments map[string]any) aiauto.Task {
	enabled := true
	if value, ok := arguments["enabled"].(bool); ok {
		enabled = value
	}
	return aiauto.Task{
		Name: arg(arguments, "name"), Prompt: arg(arguments, "prompt"), HostID: arg(arguments, "hostId"),
		Every: arg(arguments, "every"), EveryHours: intArg(arguments, "everyHours", 6, 1, 168),
		Hour: intArg(arguments, "hour", 9, 0, 23), Minute: intArg(arguments, "minute", 0, 0, 59), Weekday: intArg(arguments, "weekday", 1, 0, 6),
		Notify: arg(arguments, "notify"), Enabled: enabled,
	}
}

// ScheduleText describes when a task runs, for cards and lists.
func ScheduleText(task aiauto.Task) string {
	switch task.Every {
	case "hours":
		return fmt.Sprintf("每 %d 小时", task.EveryHours)
	case "weekly":
		return fmt.Sprintf("每%s %02d:%02d", weekdayNames[task.Weekday%7], task.Hour, task.Minute)
	}
	return fmt.Sprintf("每天 %02d:%02d", task.Hour, task.Minute)
}

func (d *Deps) scheduleTools(admin bool) []ai.LocalTool {
	if !admin || (d.Scheduled == nil && !d.definitions) {
		return nil
	}
	tools := []ai.LocalTool{{
		Name: "scheduled_tasks", ReadOnly: true,
		Description: "列出 AI 定时任务（名称、检查内容、频率、通知方式、最近一次结果）。",
		Parameters:  object(map[string]any{}),
		Run: func(ctx context.Context, call ai.LocalCall) (any, error) {
			rows := []map[string]any{}
			for _, task := range d.Scheduled.Tasks(ctx) {
				rows = append(rows, map[string]any{"id": task.ID, "name": task.Name, "prompt": task.Prompt, "hostId": task.HostID, "schedule": ScheduleText(task), "notify": task.Notify, "enabled": task.Enabled, "lastRunAt": task.LastRunAt, "lastStatus": task.LastStatus, "lastSummary": task.LastSummary})
			}
			return map[string]any{"tasks": rows}, nil
		},
	}}
	if admin {
		tools = append(tools, ai.LocalTool{
			Name: "schedule_task", ReadOnly: false, Risk: "L2",
			Description: "创建一个 AI 定时任务：按计划自动执行一段只读检查（巡检、证书/磁盘/备份检查、日志摘要等），结果保存为报告并按设置推送到通知渠道。用户说「每天/每周/每 N 小时 帮我检查…」时使用。prompt 要写清楚检查哪些内容、什么算异常。",
			Parameters: object(map[string]any{
				"name":       str("任务名称，简短"),
				"prompt":     str("每次运行时交给 AI 的检查要求，写清楚查什么、什么算问题"),
				"hostId":     str("只针对一台主机时填写；检查全部主机时省略"),
				"every":      enum("频率", "daily", "weekly", "hours"),
				"hour":       integer("几点运行（0-23），daily/weekly 用"),
				"minute":     integer("几分运行（0-59）"),
				"weekday":    integer("weekly 时星期几，0=周日，1=周一"),
				"everyHours": integer("hours 时每隔几小时"),
				"notify":     enum("推送方式：always 每次都推送，issues 仅发现问题时推送（默认），never 不推送", "issues", "always", "never"),
			}, "name", "prompt", "every"),
			Summary: func(arguments map[string]any) string {
				task := taskFromArguments(arguments)
				notify := map[string]string{"always": "每次都推送", "never": "不推送"}[task.Notify]
				if notify == "" {
					notify = "仅发现问题时推送"
				}
				scope := "全部主机"
				if task.HostID != "" {
					scope = task.HostID
					if d.Hosts != nil {
						if host, err := d.Hosts.AuthorizeHost(d.user(ai.LocalCall{UserID: "", Role: "admin"}), task.HostID); err == nil && host.Name != "" {
							scope = host.Name
						}
					}
				}
				return strings.Join([]string{"新建定时任务：" + task.Name, "频率：" + ScheduleText(task) + "　·　范围：" + scope + "　·　" + notify, "检查内容：" + task.Prompt, "每次运行只使用只读工具，结果保存在 AI 运维中心 → 报告。"}, "\n")
			},
			Run: func(ctx context.Context, call ai.LocalCall) (any, error) {
				saved, err := d.Scheduled.AddTask(ctx, taskFromArguments(call.Arguments), call.UserID)
				if err != nil {
					return nil, err
				}
				return map[string]any{"created": true, "id": saved.ID, "name": saved.Name, "schedule": ScheduleText(saved), "notify": saved.Notify, "note": "可在 AI 运维中心 → 定时任务 中修改、暂停或立即运行"}, nil
			},
		})
	}
	return tools
}
