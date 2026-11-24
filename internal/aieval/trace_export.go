package aieval

import "github.com/dapenginfo/server-panel-v4/internal/ai"

type TraceExportInput = ai.TraceExportInput
type ExportedEvalScenario = ai.ExportedEvalScenario

func ScrubTraceText(text string) string {
	return ai.ScrubTraceText(text)
}

func ExportTraceToScenario(in TraceExportInput) ExportedEvalScenario {
	return ai.ExportTraceToScenario(in)
}
