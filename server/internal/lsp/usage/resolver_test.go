package usage

import (
	"testing"

	"github.com/pherrymason/c3-lsp/pkg/option"
	"github.com/pherrymason/c3-lsp/pkg/symbols"
	"github.com/stretchr/testify/assert"
)

func TestResolveOccurrencesStoresResolvedCandidatesUnderTargetSymbol(t *testing.T) {
	key := testSymbolKey("value", "app", "app.c3", symbols.NewRange(1, 4, 1, 9))
	declaration := testOccurrence(key, "app.c3", key.IDRange, Declaration)
	declaration.IsDeclaration = true
	candidate := Occurrence{
		DocID: "app.c3",
		Range: symbols.NewRange(4, 9, 4, 14),
		Role:  UnresolvedCandidate,
	}
	resolver := func(docID string, position symbols.Position) option.Option[symbols.Indexable] {
		assert.Equal(t, "app.c3", docID)
		assert.Equal(t, candidate.Range.Start, position)
		return option.Some[symbols.Indexable](testIndexableFromKey(key))
	}

	resolved, unresolved := ResolveOccurrences([]Occurrence{declaration, candidate}, resolver)

	expectedReference := candidate
	expectedReference.Symbol = key
	expectedReference.Role = ValueReference
	expectedReference.IsResolved = true

	assert.Equal(t, []Occurrence{declaration, expectedReference}, resolved)
	assert.Empty(t, unresolved)
}

func TestResolveOccurrencesKeepsUnresolvedCandidatesSeparate(t *testing.T) {
	candidate := Occurrence{
		DocID: "app.c3",
		Range: symbols.NewRange(4, 9, 4, 14),
		Role:  UnresolvedCandidate,
	}
	resolver := func(docID string, position symbols.Position) option.Option[symbols.Indexable] {
		return option.None[symbols.Indexable]()
	}

	resolved, unresolved := ResolveOccurrences([]Occurrence{candidate}, resolver)

	assert.Empty(t, resolved)
	assert.Equal(t, []Occurrence{candidate}, unresolved)
}

func TestResolveOccurrencesDoesNotTurnDeclarationCandidateIntoReference(t *testing.T) {
	key := testSymbolKey("value", "app", "app.c3", symbols.NewRange(1, 4, 1, 9))
	declaration := testOccurrence(key, "app.c3", key.IDRange, Declaration)
	declaration.IsDeclaration = true
	candidateAtDeclaration := Occurrence{
		DocID: "app.c3",
		Range: key.IDRange,
		Role:  UnresolvedCandidate,
	}
	resolver := func(docID string, position symbols.Position) option.Option[symbols.Indexable] {
		return option.Some[symbols.Indexable](testIndexableFromKey(key))
	}

	resolved, unresolved := ResolveOccurrences([]Occurrence{declaration, candidateAtDeclaration}, resolver)

	assert.Equal(t, []Occurrence{declaration}, resolved)
	assert.Empty(t, unresolved)
}

func testIndexableFromKey(key SymbolKey) symbols.Indexable {
	variable := symbols.NewVariable(key.Name, symbols.Type{}, key.Module, key.DocumentURI, key.IDRange, key.IDRange)
	return &variable
}
