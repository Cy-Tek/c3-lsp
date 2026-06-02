package search

import (
	"cmp"
	"fmt"
	"slices"

	"github.com/pherrymason/c3-lsp/internal/lsp/project_state"
	"github.com/pherrymason/c3-lsp/internal/lsp/usage"
	"github.com/pherrymason/c3-lsp/pkg/document/sourcecode"
	"github.com/pherrymason/c3-lsp/pkg/option"
	"github.com/pherrymason/c3-lsp/pkg/symbols"
)

// ReferenceLocation identifies one source range that semantically references a symbol.
//
// The search layer keeps document ids as normalized local paths. Server handlers
// convert them to LSP URIs later, where stdlib path expansion and editor-facing
// URI rules already live.
type ReferenceLocation struct {
	DocID         string
	Range         symbols.Range
	IsDeclaration bool
}

// FindReferencesInWorkspace finds semantic references to the symbol at position.
//
// This implementation scans identifier-like tokens as candidates, resolves each
// candidate through the existing declaration search, and keeps only candidates
// that resolve to the same declaration as the original cursor symbol. That keeps
// this initial implementation correct for shadowing while leaving room to swap
// the scanner for an incremental usage index in ProjectState later.
func (s Search) FindReferencesInWorkspace(
	docId string,
	position symbols.Position,
	includeDeclaration bool,
	state *project_state.ProjectState,
) []ReferenceLocation {
	targetOption := s.FindSymbolDeclarationInWorkspace(docId, position, state)
	if targetOption.IsNone() {
		return []ReferenceLocation{}
	}

	target := targetOption.Get()
	candidateNames := referenceCandidateNames(target)
	s.resolveDirtyUsageDocumentsForNames(state, candidateNames)

	indexedReferences := state.GetUsageIndex().ReferencesTo(usage.SymbolKeyFromIndexable(target), includeDeclaration)
	if len(indexedReferences) > 0 {
		return referenceLocationsFromOccurrences(indexedReferences)
	}

	seen := make(map[string]bool)
	references := make([]ReferenceLocation, 0)

	if includeDeclaration && target.HasSourceCode() {
		references = appendReferenceLocation(references, seen, ReferenceLocation{
			DocID:         target.GetDocumentURI(),
			Range:         target.GetIdRange(),
			IsDeclaration: true,
		})
	}

	for currentDocID := range state.GetAllUnitModules() {
		doc := state.GetDocument(currentDocID)
		if doc == nil {
			continue
		}

		for _, candidateRange := range scanReferenceCandidates(doc.SourceCode.Text, candidateNames) {
			if sameReferenceLocation(currentDocID, candidateRange, target.GetDocumentURI(), target.GetIdRange()) && !includeDeclaration {
				continue
			}

			candidateOption := s.FindSymbolDeclarationInWorkspace(currentDocID, candidateRange.Start, state)
			if candidateOption.IsNone() {
				continue
			}

			if !sameReferenceTarget(candidateOption.Get(), target) {
				continue
			}

			references = appendReferenceLocation(references, seen, ReferenceLocation{
				DocID: currentDocID,
				Range: candidateRange,
			})
		}
	}

	slices.SortFunc(references, func(a, b ReferenceLocation) int {
		if byDoc := cmp.Compare(a.DocID, b.DocID); byDoc != 0 {
			return byDoc
		}
		if byLine := cmp.Compare(a.Range.Start.Line, b.Range.Start.Line); byLine != 0 {
			return byLine
		}
		return cmp.Compare(a.Range.Start.Character, b.Range.Start.Character)
	})

	return references
}

func (s Search) resolveDirtyUsageDocumentsForNames(state *project_state.ProjectState, names map[string]bool) {
	for docID := range state.GetAllUnitModules() {
		unresolved := state.GetUsageIndex().UnresolvedInDocument(docID)
		if len(unresolved) == 0 {
			continue
		}

		matchingUnresolved := make([]usage.Occurrence, 0)
		keptUnresolved := make([]usage.Occurrence, 0)
		for _, occurrence := range unresolved {
			if names[occurrence.Text] || occurrence.Text == "" {
				matchingUnresolved = append(matchingUnresolved, occurrence)
				continue
			}
			keptUnresolved = append(keptUnresolved, occurrence)
		}
		if len(matchingUnresolved) == 0 {
			continue
		}

		existingResolved := state.GetUsageIndex().ResolvedInDocument(docID)
		resolveInput := make([]usage.Occurrence, 0, len(existingResolved)+len(matchingUnresolved))
		resolveInput = append(resolveInput, existingResolved...)
		resolveInput = append(resolveInput, matchingUnresolved...)
		newlyResolved, stillUnresolved := usage.ResolveOccurrences(
			resolveInput,
			func(candidateDocID string, position symbols.Position) option.Option[symbols.Indexable] {
				return s.FindSymbolDeclarationInWorkspace(candidateDocID, position, state)
			},
		)

		replacement := make([]usage.Occurrence, 0, len(newlyResolved)+len(stillUnresolved)+len(keptUnresolved))
		replacement = append(replacement, newlyResolved...)
		replacement = append(replacement, stillUnresolved...)
		replacement = append(replacement, keptUnresolved...)
		state.GetUsageIndex().ReplaceDocument(docID, replacement)
	}
}

func referenceLocationsFromOccurrences(occurrences []usage.Occurrence) []ReferenceLocation {
	references := make([]ReferenceLocation, 0, len(occurrences))
	for _, occurrence := range occurrences {
		references = append(references, ReferenceLocation{
			DocID:         occurrence.DocID,
			Range:         occurrence.Range,
			IsDeclaration: occurrence.IsDeclaration,
		})
	}

	return references
}

func appendReferenceLocation(references []ReferenceLocation, seen map[string]bool, reference ReferenceLocation) []ReferenceLocation {
	key := referenceLocationKey(reference.DocID, reference.Range)
	if seen[key] {
		return references
	}

	seen[key] = true
	return append(references, reference)
}

func referenceLocationKey(docID string, range_ symbols.Range) string {
	return fmt.Sprintf(
		"%s:%d:%d-%d:%d",
		docID,
		range_.Start.Line,
		range_.Start.Character,
		range_.End.Line,
		range_.End.Character,
	)
}

func sameReferenceLocation(docA string, rangeA symbols.Range, docB string, rangeB symbols.Range) bool {
	return docA == docB && rangeA == rangeB
}

func sameReferenceTarget(candidate symbols.Indexable, target symbols.Indexable) bool {
	return candidate.GetKind() == target.GetKind() &&
		candidate.GetName() == target.GetName() &&
		candidate.GetDocumentURI() == target.GetDocumentURI() &&
		candidate.GetIdRange() == target.GetIdRange()
}

func referenceCandidateNames(symbol symbols.Indexable) map[string]bool {
	names := map[string]bool{
		symbol.GetName(): true,
	}

	if function, ok := symbol.(*symbols.Function); ok {
		names[function.GetMethodName()] = true
	}

	return names
}

func scanReferenceCandidates(source string, names map[string]bool) []symbols.Range {
	candidates := make([]symbols.Range, 0)
	for _, token := range sourcecode.NewSourceCode(source).IdentifierTokens() {
		if names[token.Text] {
			candidates = append(candidates, token.Range)
		}
	}

	return candidates
}
