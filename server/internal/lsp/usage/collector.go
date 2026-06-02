package usage

import (
	"github.com/pherrymason/c3-lsp/pkg/document"
	"github.com/pherrymason/c3-lsp/pkg/symbols"
	"github.com/pherrymason/c3-lsp/pkg/symbols_table"
)

// CollectDocumentOccurrences gathers declaration occurrences and conservative
// lexical usage candidates for one parsed document.
//
// The collector does not attempt semantic resolution. It preserves a clean
// boundary: ProjectState can refresh cheap document-local candidates during
// normal parse/index updates, while the search layer resolves candidates using
// whichever declaration resolver is active.
func CollectDocumentOccurrences(doc *document.Document, unitModules symbols_table.UnitModules) []Occurrence {
	occurrences := make([]Occurrence, 0)
	for _, module := range unitModules.Modules() {
		occurrences = append(occurrences, collectDeclarationOccurrences(module)...)
	}
	occurrences = append(occurrences, scanIdentifierCandidates(doc.SourceCode.Text, doc.URI)...)

	return occurrences
}

func collectDeclarationOccurrences(symbol symbols.Indexable) []Occurrence {
	occurrences := make([]Occurrence, 0)
	if symbol.GetName() != "" && symbol.HasSourceCode() {
		occurrences = append(occurrences, Occurrence{
			Symbol:        SymbolKeyFromIndexable(symbol),
			DocID:         symbol.GetDocumentURI(),
			Range:         symbol.GetIdRange(),
			Role:          Declaration,
			IsDeclaration: true,
			IsResolved:    true,
		})
	}

	for _, child := range symbol.Children() {
		occurrences = append(occurrences, collectDeclarationOccurrences(child)...)
	}
	for _, nested := range symbol.NestedScopes() {
		occurrences = append(occurrences, collectDeclarationOccurrences(nested)...)
	}

	return occurrences
}

func scanIdentifierCandidates(source string, docID string) []Occurrence {
	sourceCode := document.NewDocumentFromString(docID, source).SourceCode
	candidates := make([]Occurrence, 0)

	for _, token := range sourceCode.IdentifierTokens() {
		candidates = append(candidates, Occurrence{
			DocID:      docID,
			Range:      token.Range,
			Text:       token.Text,
			Role:       UnresolvedCandidate,
			IsResolved: false,
		})
	}

	return candidates
}
