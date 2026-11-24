package database

import (
	"regexp"
	"strings"
)

// SQLRiskInspection evaluates SQL statements before execution to prevent
// accidental production data loss (e.g., UPDATE/DELETE without WHERE, DROP
// DATABASE/TABLE, TRUNCATE, ALTER DROP COLUMN).

type SQLRiskFinding struct {
	Code     string `json:"code"`
	Severity string `json:"severity"` // high | medium
	MessageZh string `json:"messageZh"`
	MessageEn string `json:"messageEn"`
}

type SQLRiskReport struct {
	Safe                bool             `json:"safe"`
	RequiresConfirm     bool             `json:"requiresConfirm"`
	HighestSeverity     string           `json:"highestSeverity"` // none | medium | high
	StatementCount      int              `json:"statementCount"`
	Findings            []SQLRiskFinding `json:"findings"`
}

var (
	sqlBlockCommentRe = regexp.MustCompile(`(?s)/\*.*?\*/`)
	sqlLineCommentRe  = regexp.MustCompile(`(?m)--[^\n]*$`)
	sqlDropDBRe       = regexp.MustCompile(`(?i)\bDROP\s+(DATABASE|SCHEMA)\b`)
	sqlDropTableRe    = regexp.MustCompile(`(?i)\bDROP\s+TABLE\b`)
	sqlTruncateRe     = regexp.MustCompile(`(?i)\bTRUNCATE\s+(TABLE\s+)?[A-Za-z0-9_.\"` + "`" + `]+`)
	sqlDeleteRe       = regexp.MustCompile(`(?i)^\s*DELETE\s+FROM\b`)
	sqlUpdateRe       = regexp.MustCompile(`(?i)^\s*UPDATE\s+\S+\s+SET\b`)
	sqlWhereRe        = regexp.MustCompile(`(?i)\bWHERE\b`)
	sqlDropColRe      = regexp.MustCompile(`(?i)\bALTER\s+TABLE\b[\s\S]*\bDROP\s+COLUMN\b`)
)

// InspectSQLRisk analyzes one or more semicolon-separated SQL statements.
func InspectSQLRisk(raw string) SQLRiskReport {
	cleaned := sqlBlockCommentRe.ReplaceAllString(raw, " ")
	cleaned = sqlLineCommentRe.ReplaceAllString(cleaned, " ")
	parts := strings.Split(cleaned, ";")

	report := SQLRiskReport{
		Safe:            true,
		HighestSeverity: "none",
		Findings:        []SQLRiskFinding{},
	}
	for _, part := range parts {
		stmt := strings.TrimSpace(part)
		if stmt == "" {
			continue
		}
		report.StatementCount++
		switch {
		case sqlDropDBRe.MatchString(stmt):
			report.Findings = append(report.Findings, SQLRiskFinding{
				Code: "DROP_DATABASE", Severity: "high",
				MessageZh: "检测到 DROP DATABASE/SCHEMA，将永久删除整个数据库。",
				MessageEn: "DROP DATABASE/SCHEMA detected; permanently destroys the entire database.",
			})
		case sqlDropTableRe.MatchString(stmt):
			report.Findings = append(report.Findings, SQLRiskFinding{
				Code: "DROP_TABLE", Severity: "high",
				MessageZh: "检测到 DROP TABLE，将永久删除表结构与全部数据。",
				MessageEn: "DROP TABLE detected; permanently destroys table schema and data.",
			})
		case sqlTruncateRe.MatchString(stmt):
			report.Findings = append(report.Findings, SQLRiskFinding{
				Code: "TRUNCATE_TABLE", Severity: "high",
				MessageZh: "检测到 TRUNCATE，将不可逆清空整表数据。",
				MessageEn: "TRUNCATE detected; irreversibly empties the entire table.",
			})
		case sqlDeleteRe.MatchString(stmt) && !sqlWhereRe.MatchString(stmt):
			report.Findings = append(report.Findings, SQLRiskFinding{
				Code: "DELETE_WITHOUT_WHERE", Severity: "high",
				MessageZh: "检测到无 WHERE 条件的 DELETE 语句，将删除整表所有记录！",
				MessageEn: "DELETE without WHERE clause detected; deletes every row in the table!",
			})
		case sqlUpdateRe.MatchString(stmt) && !sqlWhereRe.MatchString(stmt):
			report.Findings = append(report.Findings, SQLRiskFinding{
				Code: "UPDATE_WITHOUT_WHERE", Severity: "high",
				MessageZh: "检测到无 WHERE 条件的 UPDATE 语句，将覆盖整表所有记录！",
				MessageEn: "UPDATE without WHERE clause detected; overwrites every row in the table!",
			})
		case sqlDropColRe.MatchString(stmt):
			report.Findings = append(report.Findings, SQLRiskFinding{
				Code: "ALTER_DROP_COLUMN", Severity: "medium",
				MessageZh: "检测到 ALTER TABLE ... DROP COLUMN，将丢弃该列历史数据。",
				MessageEn: "ALTER TABLE ... DROP COLUMN detected; discards column data.",
			})
		}
	}
	for _, f := range report.Findings {
		report.Safe = false
		report.RequiresConfirm = true
		if f.Severity == "high" {
			report.HighestSeverity = "high"
		} else if report.HighestSeverity != "high" {
			report.HighestSeverity = "medium"
		}
	}
	return report
}
