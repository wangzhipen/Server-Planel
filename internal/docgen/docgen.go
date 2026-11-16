// Package docgen builds documents about the panel's machines from section
// providers (design F4): host overview, sites, databases, backups,
// certificates, scheduled jobs, open ports, recent incidents, where the
// credentials are kept, clusters. A handover document, a monthly report
// and a cluster page are just different sets of providers.
//
// Everything is generated from records, deterministically. AI may add one
// sentence per section; with it off the document is still complete.
// Passwords and keys never enter a document: every value passes the
// panel's single redaction rule (audit.Redact / audit.SensitiveKey), and
// credentials are named by their vault entry only.
package docgen

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/audit"
)

// Language of a document.
const (
	Chinese = "zh"
	English = "en"
)

// Scope is what a document covers.
type Scope struct {
	HostIDs    []string  `json:"hostIds,omitempty"` // empty means every host
	ClusterIDs []string  `json:"clusterIds,omitempty"`
	Language   string    `json:"language"`
	Now        time.Time `json:"now"`
}

// Words picks the Chinese or English text for the scope's language.
func (s Scope) Words(zh, en string) string {
	if s.Language == English {
		return en
	}
	return zh
}

// Block kinds.
const (
	BlockParagraph = "paragraph"
	BlockList      = "list"
	BlockTable     = "table"
	BlockFacts     = "facts"
)

// Fact is one name–value line.
type Fact struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// Block is one piece of a section.
type Block struct {
	Kind    string     `json:"kind"`
	Heading string     `json:"heading,omitempty"`
	Text    string     `json:"text,omitempty"`
	Items   []string   `json:"items,omitempty"`
	Columns []string   `json:"columns,omitempty"`
	Rows    [][]string `json:"rows,omitempty"`
	Facts   []Fact     `json:"facts,omitempty"`
}

func Paragraph(text string) Block { return Block{Kind: BlockParagraph, Text: text} }
func List(items ...string) Block  { return Block{Kind: BlockList, Items: items} }
func Facts(facts ...Fact) Block   { return Block{Kind: BlockFacts, Facts: facts} }
func Table(columns []string, rows [][]string) Block {
	return Block{Kind: BlockTable, Columns: columns, Rows: rows}
}

// Section is one chapter.
type Section struct {
	ID      string  `json:"id"`
	Title   string  `json:"title"`
	Summary string  `json:"summary,omitempty"` // the optional AI sentence
	Blocks  []Block `json:"blocks"`
	// Note says why the section is short (could not be read, nothing there).
	Note string `json:"note,omitempty"`
}

// Document is the generated document before rendering.
type Document struct {
	Title       string    `json:"title"`
	Subtitle    string    `json:"subtitle,omitempty"`
	Language    string    `json:"language"`
	GeneratedAt time.Time `json:"generatedAt"`
	Sections    []Section `json:"sections"`
}

// Provider writes one section.
type Provider struct {
	ID    string
	Title [2]string // Chinese, English
	Build func(ctx context.Context, scope Scope) ([]Block, error)
}

// Summarizer writes the one-sentence summary of a section; it sees only
// the redacted section.
type Summarizer func(ctx context.Context, scope Scope, section Section) (string, error)

// Generator holds the known providers.
type Generator struct {
	providers map[string]Provider
	order     []string
	// Summarize is optional; nil or failing leaves the summaries out.
	Summarize Summarizer
}

func (g *Generator) Register(provider Provider) {
	if g.providers == nil {
		g.providers = map[string]Provider{}
	}
	if _, ok := g.providers[provider.ID]; !ok {
		g.order = append(g.order, provider.ID)
	}
	g.providers[provider.ID] = provider
}

// Providers lists the registered section ids in registration order.
func (g *Generator) Providers() []string { return append([]string(nil), g.order...) }

// Generate builds a document from the named sections (all registered ones
// when ids is empty). A section that cannot be read stays in, with a note,
// so the reader knows it is missing rather than empty.
func (g *Generator) Generate(ctx context.Context, title string, scope Scope, ids []string) (Document, error) {
	if scope.Language != English {
		scope.Language = Chinese
	}
	if scope.Now.IsZero() {
		scope.Now = time.Now()
	}
	if len(ids) == 0 {
		ids = g.order
	}
	document := Document{Title: title, Language: scope.Language, GeneratedAt: scope.Now, Sections: []Section{}}
	for _, id := range ids {
		provider, ok := g.providers[id]
		if !ok {
			return Document{}, fmt.Errorf("unknown section %q", id)
		}
		section := Section{ID: id, Title: scope.Words(provider.Title[0], provider.Title[1]), Blocks: []Block{}}
		blocks, err := provider.Build(ctx, scope)
		switch {
		case err != nil:
			section.Note = scope.Words("这一章读不到：", "This section could not be read: ") + audit.Redact(err.Error())
		case len(blocks) == 0:
			section.Note = scope.Words("没有内容。", "Nothing to list.")
		default:
			section.Blocks = RedactBlocks(blocks)
		}
		if g.Summarize != nil && len(section.Blocks) > 0 {
			if summary, err := g.Summarize(ctx, scope, section); err == nil {
				section.Summary = strings.TrimSpace(audit.Redact(summary))
			}
		}
		document.Sections = append(document.Sections, section)
	}
	return document, nil
}

// RedactBlocks returns copies with every secret replaced: values under a
// credential-like name or column, and anything that looks like a secret in
// any text.
func RedactBlocks(blocks []Block) []Block {
	out := make([]Block, 0, len(blocks))
	for _, block := range blocks {
		copyBlock := Block{Kind: block.Kind, Heading: audit.Redact(block.Heading), Text: audit.Redact(block.Text)}
		for _, item := range block.Items {
			copyBlock.Items = append(copyBlock.Items, audit.Redact(item))
		}
		for _, fact := range block.Facts {
			value := audit.Redact(fact.Value)
			if audit.SensitiveKey(fact.Name) && value != "" {
				value = audit.Placeholder
			}
			copyBlock.Facts = append(copyBlock.Facts, Fact{Name: fact.Name, Value: value})
		}
		hidden := make([]bool, len(block.Columns))
		for index, column := range block.Columns {
			copyBlock.Columns = append(copyBlock.Columns, column)
			hidden[index] = audit.SensitiveKey(column)
		}
		for _, row := range block.Rows {
			cells := make([]string, len(row))
			for index, cell := range row {
				if index < len(hidden) && hidden[index] && cell != "" {
					cells[index] = audit.Placeholder
					continue
				}
				cells[index] = audit.Redact(cell)
			}
			copyBlock.Rows = append(copyBlock.Rows, cells)
		}
		out = append(out, copyBlock)
	}
	return out
}
