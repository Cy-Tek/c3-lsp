package usage

import (
	"fmt"

	"github.com/pherrymason/c3-lsp/pkg/option"
	"github.com/pherrymason/c3-lsp/pkg/symbols"
)

// DeclarationResolver resolves an occurrence candidate to the declaration that
// the active search implementation would use for go-to-definition.
type DeclarationResolver func(docID string, position symbols.Position) option.Option[symbols.Indexable]

// ResolveOccurrences splits document-local candidates into resolved and
// unresolved occurrences.
//
// Declaration occurrences pass through unchanged. Candidate occurrences are
// resolved through the caller-provided declaration resolver, which keeps this
// package independent from project_state and search implementation details.
func ResolveOccurrences(occurrences []Occurrence, resolver DeclarationResolver) ([]Occurrence, []Occurrence) {
	resolved := make([]Occurrence, 0, len(occurrences))
	unresolved := make([]Occurrence, 0)
	declarationRanges := make(map[string]bool)
	for _, occurrence := range occurrences {
		if occurrence.IsDeclaration {
			declarationRanges[occurrenceLocationKey(occurrence)] = true
		}
	}

	for _, occurrence := range occurrences {
		if occurrence.IsResolved {
			resolved = append(resolved, occurrence)
			continue
		}
		if declarationRanges[occurrenceLocationKey(occurrence)] {
			continue
		}

		symbolOption := resolver(occurrence.DocID, occurrence.Range.Start)
		if symbolOption.IsNone() {
			unresolved = append(unresolved, occurrence)
			continue
		}

		occurrence.Symbol = SymbolKeyFromIndexable(symbolOption.Get())
		occurrence.Role = ValueReference
		occurrence.IsResolved = true
		resolved = append(resolved, occurrence)
	}

	return resolved, unresolved
}

func occurrenceLocationKey(occurrence Occurrence) string {
	return fmt.Sprintf(
		"%s:%d:%d-%d:%d",
		occurrence.DocID,
		occurrence.Range.Start.Line,
		occurrence.Range.Start.Character,
		occurrence.Range.End.Line,
		occurrence.Range.End.Character,
	)
}
