package settings

type Panel struct {
	DefaultDir                       string `json:"defaultDir"`
	TerminalFontSize                 int    `json:"terminalFontSize"`
	ToastDuration                    int    `json:"toastDuration"`
	MonitorInterval                  int    `json:"monitorInterval"`
	MonitorSampleIntervalSeconds     int    `json:"monitorSampleIntervalSeconds"`
	MonitorRetentionDays             int    `json:"monitorRetentionDays"`
	MonitorMaxConcurrency            int    `json:"monitorMaxConcurrency"`
	AlertHistoryRetentionDays        int    `json:"alertHistoryRetentionDays"`
	NotificationHistoryRetentionDays int    `json:"notificationHistoryRetentionDays"`
	AuditHistoryRetentionDays        int    `json:"auditHistoryRetentionDays"`
	SoftwareTaskMaxConcurrency       int    `json:"softwareTaskMaxConcurrency"`
	SoftwareTaskTimeoutSeconds       int    `json:"softwareTaskTimeoutSeconds"`
	SoftwareTaskRetentionDays        int    `json:"softwareTaskRetentionDays"`
	SoftwareTaskLogRetentionDays     int    `json:"softwareTaskLogRetentionDays"`
}
