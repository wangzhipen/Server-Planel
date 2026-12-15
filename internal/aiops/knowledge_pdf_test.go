package aiops

import (
	"bytes"
	"fmt"
	"strings"
	"testing"
)

// minimalPDF builds a one-page PDF that shows text, with a correct xref.
func minimalPDF(text string) []byte {
	stream := fmt.Sprintf("BT /F1 12 Tf 72 720 Td (%s) Tj ET", text)
	objects := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Contents 4 0 R /Resources << /Font << /F1 5 0 R >> >> >>",
		fmt.Sprintf("<< /Length %d >>\nstream\n%s\nendstream", len(stream), stream),
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>",
	}
	var out bytes.Buffer
	out.WriteString("%PDF-1.4\n")
	offsets := []int{}
	for index, object := range objects {
		offsets = append(offsets, out.Len())
		fmt.Fprintf(&out, "%d 0 obj\n%s\nendobj\n", index+1, object)
	}
	xref := out.Len()
	fmt.Fprintf(&out, "xref\n0 %d\n0000000000 65535 f \n", len(objects)+1)
	for _, offset := range offsets {
		fmt.Fprintf(&out, "%010d 00000 n \n", offset)
	}
	fmt.Fprintf(&out, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(objects)+1, xref)
	return out.Bytes()
}

func TestPDFToMarkdown(t *testing.T) {
	text, err := PDFToMarkdown(minimalPDF("Restart nginx after editing the config"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(text, "## Page 1\n") || !strings.Contains(strings.ReplaceAll(text, " ", ""), "Restartnginx") {
		t.Fatalf("text %q", text)
	}
	sections := ParseMarkdownSections("Runbook", text)
	if len(sections) != 1 || sections[0].Heading != "Page 1" {
		t.Fatalf("sections %+v", sections)
	}
	if _, err := PDFToMarkdown([]byte("not a pdf")); err == nil {
		t.Fatal("garbage accepted")
	}
}
