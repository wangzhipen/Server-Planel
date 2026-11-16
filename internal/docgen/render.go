package docgen

import (
	"html"
	"strings"
)

// Markdown renders the document as Markdown.
func Markdown(document Document) string {
	var out strings.Builder
	out.WriteString("# " + oneLine(document.Title) + "\n\n")
	if document.Subtitle != "" {
		out.WriteString(oneLine(document.Subtitle) + "\n\n")
	}
	out.WriteString("_" + generatedLabel(document) + "_\n\n")
	for _, section := range document.Sections {
		out.WriteString("## " + oneLine(section.Title) + "\n\n")
		if section.Summary != "" {
			out.WriteString("> " + oneLine(section.Summary) + "\n\n")
		}
		if section.Note != "" {
			out.WriteString("_" + oneLine(section.Note) + "_\n\n")
		}
		for _, block := range section.Blocks {
			if block.Heading != "" {
				out.WriteString("### " + oneLine(block.Heading) + "\n\n")
			}
			switch block.Kind {
			case BlockParagraph:
				out.WriteString(block.Text + "\n\n")
			case BlockList:
				for _, item := range block.Items {
					out.WriteString("- " + oneLine(item) + "\n")
				}
				out.WriteString("\n")
			case BlockFacts:
				for _, fact := range block.Facts {
					out.WriteString("- **" + oneLine(fact.Name) + "**: " + oneLine(fact.Value) + "\n")
				}
				out.WriteString("\n")
			case BlockTable:
				out.WriteString(markdownRow(block.Columns))
				separators := make([]string, len(block.Columns))
				for index := range separators {
					separators[index] = "---"
				}
				out.WriteString(markdownRow(separators))
				for _, row := range block.Rows {
					out.WriteString(markdownRow(row))
				}
				out.WriteString("\n")
			}
		}
	}
	return out.String()
}

func markdownRow(cells []string) string {
	escaped := make([]string, len(cells))
	for index, cell := range cells {
		escaped[index] = strings.ReplaceAll(oneLine(cell), "|", "\\|")
	}
	return "| " + strings.Join(escaped, " | ") + " |\n"
}

func oneLine(text string) string {
	return strings.Join(strings.Fields(text), " ")
}

func generatedLabel(document Document) string {
	stamp := document.GeneratedAt.Format("2006-01-02 15:04")
	if document.Language == English {
		return "Generated " + stamp + " by the panel. Passwords and keys are never included; credentials are named by their vault entry."
	}
	return "面板于 " + stamp + " 生成。文档不含任何口令或密钥，凭据只写凭据库中的名称。"
}

// HTML renders a self-contained page made for printing (or saving as PDF
// from the browser).
func HTML(document Document) string {
	escape := html.EscapeString
	var out strings.Builder
	lang := "zh-CN"
	if document.Language == English {
		lang = "en"
	}
	out.WriteString(`<!doctype html><html lang="` + lang + `"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1"><title>` + escape(document.Title) + `</title><style>` + printStyle + `</style></head><body><main>`)
	out.WriteString("<h1>" + escape(document.Title) + "</h1>")
	if document.Subtitle != "" {
		out.WriteString(`<p class="subtitle">` + escape(document.Subtitle) + "</p>")
	}
	out.WriteString(`<p class="meta">` + escape(generatedLabel(document)) + "</p>")
	for _, section := range document.Sections {
		out.WriteString(`<section id="` + escape(section.ID) + `"><h2>` + escape(section.Title) + "</h2>")
		if section.Summary != "" {
			out.WriteString(`<p class="summary">` + escape(section.Summary) + "</p>")
		}
		if section.Note != "" {
			out.WriteString(`<p class="note">` + escape(section.Note) + "</p>")
		}
		for _, block := range section.Blocks {
			if block.Heading != "" {
				out.WriteString("<h3>" + escape(block.Heading) + "</h3>")
			}
			switch block.Kind {
			case BlockParagraph:
				out.WriteString("<p>" + escape(block.Text) + "</p>")
			case BlockList:
				out.WriteString("<ul>")
				for _, item := range block.Items {
					out.WriteString("<li>" + escape(item) + "</li>")
				}
				out.WriteString("</ul>")
			case BlockFacts:
				out.WriteString(`<dl>`)
				for _, fact := range block.Facts {
					out.WriteString("<dt>" + escape(fact.Name) + "</dt><dd>" + escape(fact.Value) + "</dd>")
				}
				out.WriteString("</dl>")
			case BlockTable:
				out.WriteString("<table><thead><tr>")
				for _, column := range block.Columns {
					out.WriteString("<th>" + escape(column) + "</th>")
				}
				out.WriteString("</tr></thead><tbody>")
				for _, row := range block.Rows {
					out.WriteString("<tr>")
					for _, cell := range row {
						out.WriteString("<td>" + escape(cell) + "</td>")
					}
					out.WriteString("</tr>")
				}
				out.WriteString("</tbody></table>")
			}
		}
		out.WriteString("</section>")
	}
	out.WriteString("</main></body></html>")
	return out.String()
}

const printStyle = `
:root{color-scheme:light}
body{margin:0;background:#fff;color:#1f2328;font:14px/1.6 -apple-system,"Segoe UI","PingFang SC","Microsoft YaHei",sans-serif}
main{max-width:860px;margin:0 auto;padding:32px 16px}
h1{font-size:24px;margin:0 0 4px}
h2{font-size:18px;margin:28px 0 8px;padding-bottom:4px;border-bottom:1px solid #d0d7de}
h3{font-size:15px;margin:16px 0 6px}
.subtitle{margin:0;color:#57606a}
.meta,.note{color:#57606a;font-size:12px}
.summary{margin:0 0 8px;padding:6px 10px;background:#f6f8fa;border-left:3px solid #8c959f}
table{width:100%;border-collapse:collapse;margin:6px 0 12px;font-size:13px}
th,td{border:1px solid #d0d7de;padding:4px 8px;text-align:left;vertical-align:top;word-break:break-word}
th{background:#f6f8fa}
dl{display:grid;grid-template-columns:max-content 1fr;gap:2px 16px;margin:6px 0 12px}
dt{color:#57606a}dd{margin:0}
@media print{main{padding:0;max-width:none}section{break-inside:avoid-page}h2{break-after:avoid}a{color:inherit}}
`
