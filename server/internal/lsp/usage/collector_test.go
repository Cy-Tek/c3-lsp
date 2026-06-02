package usage

import (
	"testing"

	"github.com/pherrymason/c3-lsp/pkg/document"
	"github.com/pherrymason/c3-lsp/pkg/parser"
	"github.com/pherrymason/c3-lsp/pkg/symbols_table"
	"github.com/stretchr/testify/assert"
	"github.com/tliron/commonlog"
)

func TestCollectDocumentOccurrencesIncludesDeclarationsAndCandidates(t *testing.T) {
	doc, unitModules := parseUsageDoc(t, "app.c3", `module app;

int value = 1;

fn int read()
{
	return value;
}`)

	occurrences := CollectDocumentOccurrences(&doc, unitModules)

	assert.Contains(t, occurrenceNames(occurrences, Declaration), "app")
	assert.Contains(t, occurrenceNames(occurrences, Declaration), "value")
	assert.Contains(t, occurrenceNames(occurrences, Declaration), "read")
	assert.Contains(t, candidateTexts(doc, occurrences), "value")
}

func TestCollectDocumentOccurrencesIgnoresCommentsStringsAndChars(t *testing.T) {
	doc, unitModules := parseUsageDoc(t, "app.c3", `module app;

fn void noise()
{
	// value in a line comment
	/* value in a block comment */
	<* value in a contract comment *>
	char* text = "value in a string";
	char ch = 'v';
	value;
}`)

	occurrences := CollectDocumentOccurrences(&doc, unitModules)

	assert.Equal(t, 1, countCandidateText(doc, occurrences, "value"))
}

func occurrenceNames(occurrences []Occurrence, role Role) []string {
	names := make([]string, 0)
	for _, occurrence := range occurrences {
		if occurrence.Role == role {
			names = append(names, occurrence.Symbol.Name)
		}
	}

	return names
}

func candidateTexts(doc document.Document, occurrences []Occurrence) []string {
	texts := make([]string, 0)
	for _, occurrence := range occurrences {
		if occurrence.Role != UnresolvedCandidate {
			continue
		}
		start := occurrence.Range.Start.IndexIn(doc.SourceCode.Text)
		end := occurrence.Range.End.IndexIn(doc.SourceCode.Text)
		texts = append(texts, doc.SourceCode.Text[start:end])
	}

	return texts
}

func countCandidateText(doc document.Document, occurrences []Occurrence, text string) int {
	count := 0
	for _, candidate := range candidateTexts(doc, occurrences) {
		if candidate == text {
			count++
		}
	}

	return count
}

func parseUsageDoc(t *testing.T, docID string, source string) (document.Document, symbols_table.UnitModules) {
	t.Helper()

	tParser := parser.NewParser(commonlog.MockLogger{})
	doc := document.NewDocument(docID, source)
	unitModules, _ := tParser.ParseSymbols(&doc)

	return doc, unitModules
}
