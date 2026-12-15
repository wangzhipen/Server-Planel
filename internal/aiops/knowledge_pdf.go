package aiops

import (
	"bytes"
	"errors"
	"fmt"
	"strings"

	"github.com/ledongthuc/pdf"
)

// maxKnowledgePDFBytes bounds an uploaded PDF.
const maxKnowledgePDFBytes = 8 << 20

// PDFToMarkdown turns a PDF's text into Markdown with one "## Page N"
// section per page that has text, so an import splits it by page. A
// scanned PDF (images only) has no text and is refused.
func PDFToMarkdown(data []byte) (text string, err error) {
	if len(data) == 0 || len(data) > maxKnowledgePDFBytes {
		return "", ErrKnowledgeInvalid
	}
	defer func() {
		// The parser panics on some malformed files.
		if recovered := recover(); recovered != nil {
			text, err = "", fmt.Errorf("%w: unreadable PDF", ErrKnowledgeInvalid)
		}
	}()
	reader, err := pdf.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return "", fmt.Errorf("%w: %v", ErrKnowledgeInvalid, err)
	}
	var out strings.Builder
	for number := 1; number <= reader.NumPage() && out.Len() < maxKnowledgeImportBytes; number++ {
		page := reader.Page(number)
		if page.V.IsNull() {
			continue
		}
		content, pageErr := page.GetPlainText(nil)
		if pageErr != nil {
			continue
		}
		content = strings.Join(strings.Fields(content), " ")
		if content == "" {
			continue
		}
		fmt.Fprintf(&out, "## Page %d\n%s\n\n", number, content)
	}
	if out.Len() == 0 {
		return "", errors.New("this PDF has no text (a scan?)")
	}
	return truncateUTF8(out.String(), maxKnowledgeImportBytes), nil
}
