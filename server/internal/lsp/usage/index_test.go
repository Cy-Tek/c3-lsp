package usage

import (
	"testing"

	"github.com/pherrymason/c3-lsp/pkg/symbols"
	"github.com/stretchr/testify/assert"
	protocol "github.com/tliron/glsp/protocol_3_16"
)

func TestIndexReplaceDocumentRemovesStaleOccurrences(t *testing.T) {
	index := NewIndex()
	key := testSymbolKey("value", "app", "app.c3", symbols.NewRange(1, 4, 1, 9))
	oldOccurrence := testOccurrence(key, "app.c3", symbols.NewRange(3, 9, 3, 14), ValueReference)
	newOccurrence := testOccurrence(key, "app.c3", symbols.NewRange(4, 9, 4, 14), ValueReference)

	index.ReplaceDocument("app.c3", []Occurrence{oldOccurrence})
	index.ReplaceDocument("app.c3", []Occurrence{newOccurrence})

	assert.Equal(t, []Occurrence{newOccurrence}, index.ReferencesTo(key, false))
	assert.Equal(t, []Occurrence{newOccurrence}, index.OccurrencesInDocument("app.c3", key))
}

func TestIndexDeleteDocumentRemovesReverseAndSymbolEntries(t *testing.T) {
	index := NewIndex()
	key := testSymbolKey("value", "app", "app.c3", symbols.NewRange(1, 4, 1, 9))
	appOccurrence := testOccurrence(key, "app.c3", symbols.NewRange(3, 9, 3, 14), ValueReference)
	otherOccurrence := testOccurrence(key, "other.c3", symbols.NewRange(2, 9, 2, 14), ValueReference)

	index.ReplaceDocument("app.c3", []Occurrence{appOccurrence})
	index.ReplaceDocument("other.c3", []Occurrence{otherOccurrence})
	index.DeleteDocument("app.c3")

	assert.Equal(t, []Occurrence{otherOccurrence}, index.ReferencesTo(key, false))
	assert.Empty(t, index.OccurrencesInDocument("app.c3", key))
}

func TestIndexRenameDocumentUpdatesDocumentIDs(t *testing.T) {
	index := NewIndex()
	key := testSymbolKey("value", "app", "old.c3", symbols.NewRange(1, 4, 1, 9))
	occurrence := testOccurrence(key, "old.c3", symbols.NewRange(3, 9, 3, 14), ValueReference)

	index.ReplaceDocument("old.c3", []Occurrence{occurrence})
	index.RenameDocument("old.c3", "new.c3")

	renamedKey := key
	renamedKey.DocumentURI = "new.c3"
	renamedOccurrence := occurrence
	renamedOccurrence.DocID = "new.c3"
	renamedOccurrence.Symbol = renamedKey

	assert.Empty(t, index.OccurrencesInDocument("old.c3", key))
	assert.Equal(t, []Occurrence{renamedOccurrence}, index.OccurrencesInDocument("new.c3", renamedKey))
	assert.Equal(t, []Occurrence{renamedOccurrence}, index.ReferencesTo(renamedKey, false))
}

func TestIndexReferencesAreSortedDeduplicatedAndDeclarationAware(t *testing.T) {
	index := NewIndex()
	key := testSymbolKey("value", "app", "app.c3", symbols.NewRange(1, 4, 1, 9))
	declaration := testOccurrence(key, "app.c3", symbols.NewRange(1, 4, 1, 9), Declaration)
	declaration.IsDeclaration = true
	later := testOccurrence(key, "b.c3", symbols.NewRange(8, 2, 8, 7), ValueReference)
	earlier := testOccurrence(key, "a.c3", symbols.NewRange(2, 2, 2, 7), ValueReference)

	index.ReplaceDocument("b.c3", []Occurrence{later, later})
	index.ReplaceDocument("app.c3", []Occurrence{declaration})
	index.ReplaceDocument("a.c3", []Occurrence{earlier})

	assert.Equal(t, []Occurrence{earlier, later}, index.ReferencesTo(key, false))
	assert.Equal(t, []Occurrence{earlier, declaration, later}, index.ReferencesTo(key, true))
}

func TestIndexResolvedInDocumentReturnsAllResolvedDocumentOccurrences(t *testing.T) {
	index := NewIndex()
	key := testSymbolKey("value", "app", "app.c3", symbols.NewRange(1, 4, 1, 9))
	resolved := testOccurrence(key, "app.c3", symbols.NewRange(2, 9, 2, 14), ValueReference)
	unresolved := Occurrence{DocID: "app.c3", Range: symbols.NewRange(3, 9, 3, 14), Role: UnresolvedCandidate}

	index.ReplaceDocument("app.c3", []Occurrence{resolved, unresolved})

	assert.Equal(t, []Occurrence{resolved}, index.ResolvedInDocument("app.c3"))
}

func testSymbolKey(name string, module string, docID string, range_ symbols.Range) SymbolKey {
	return SymbolKey{
		Kind:        protocol.CompletionItemKindVariable,
		Name:        name,
		Module:      module,
		DocumentURI: docID,
		IDRange:     range_,
	}
}

func testOccurrence(key SymbolKey, docID string, range_ symbols.Range, role Role) Occurrence {
	return Occurrence{
		Symbol:     key,
		DocID:      docID,
		Range:      range_,
		Role:       role,
		IsResolved: true,
	}
}
