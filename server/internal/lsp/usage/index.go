package usage

import (
	"cmp"
	"slices"
	"sync"
)

// Index stores resolved symbol occurrences and per-document reverse mappings.
//
// ProjectState owns one Index for the lifetime of the server process. Documents
// are replaced atomically from the index's perspective: all old occurrences for
// a document are removed before the new occurrences are inserted.
type Index struct {
	mu                   sync.RWMutex
	bySymbol             map[SymbolKey][]Occurrence
	byDocument           map[string][]Occurrence
	unresolvedByDocument map[string][]Occurrence
	byName               map[string][]Occurrence
}

// NewIndex creates an empty usage index.
func NewIndex() *Index {
	index := &Index{}
	index.ensureMaps()
	return index
}

// ReplaceDocument replaces all usage-index occurrences for one document.
func (i *Index) ReplaceDocument(docID string, occurrences []Occurrence) {
	i.mu.Lock()
	defer i.mu.Unlock()

	i.ensureMaps()
	i.deleteDocumentLocked(docID)

	for _, occurrence := range deduplicateOccurrences(occurrences) {
		occurrence.DocID = docID
		if !occurrence.IsResolved {
			i.unresolvedByDocument[docID] = append(i.unresolvedByDocument[docID], occurrence)
			continue
		}

		i.byDocument[docID] = append(i.byDocument[docID], occurrence)
		i.bySymbol[occurrence.Symbol] = append(i.bySymbol[occurrence.Symbol], occurrence)
		if occurrence.Symbol.Name != "" {
			i.byName[occurrence.Symbol.Name] = append(i.byName[occurrence.Symbol.Name], occurrence)
		}
	}

	sortOccurrenceSlice(i.byDocument[docID])
	sortOccurrenceSlice(i.unresolvedByDocument[docID])
	for symbol := range i.bySymbol {
		sortOccurrenceSlice(i.bySymbol[symbol])
	}
	for name := range i.byName {
		sortOccurrenceSlice(i.byName[name])
	}
}

// DeleteDocument removes all resolved and unresolved occurrences for a document.
func (i *Index) DeleteDocument(docID string) {
	i.mu.Lock()
	defer i.mu.Unlock()

	i.ensureMaps()
	i.deleteDocumentLocked(docID)
}

func (i *Index) deleteDocumentLocked(docID string) {
	for _, occurrence := range i.byDocument[docID] {
		i.bySymbol[occurrence.Symbol] = removeOccurrence(i.bySymbol[occurrence.Symbol], occurrence)
		if len(i.bySymbol[occurrence.Symbol]) == 0 {
			delete(i.bySymbol, occurrence.Symbol)
		}

		if occurrence.Symbol.Name != "" {
			i.byName[occurrence.Symbol.Name] = removeOccurrence(i.byName[occurrence.Symbol.Name], occurrence)
			if len(i.byName[occurrence.Symbol.Name]) == 0 {
				delete(i.byName, occurrence.Symbol.Name)
			}
		}
	}

	delete(i.byDocument, docID)
	delete(i.unresolvedByDocument, docID)
}

// RenameDocument updates indexed occurrences when a file is renamed.
func (i *Index) RenameDocument(oldDocID string, newDocID string) {
	i.mu.Lock()
	defer i.mu.Unlock()

	i.ensureMaps()
	resolved := append([]Occurrence(nil), i.byDocument[oldDocID]...)
	unresolved := append([]Occurrence(nil), i.unresolvedByDocument[oldDocID]...)
	i.deleteDocumentLocked(oldDocID)

	renamed := make([]Occurrence, 0, len(resolved)+len(unresolved))
	for _, occurrence := range resolved {
		occurrence.DocID = newDocID
		if occurrence.Symbol.DocumentURI == oldDocID {
			occurrence.Symbol.DocumentURI = newDocID
		}
		renamed = append(renamed, occurrence)
	}
	for _, occurrence := range unresolved {
		occurrence.DocID = newDocID
		if occurrence.Symbol.DocumentURI == oldDocID {
			occurrence.Symbol.DocumentURI = newDocID
		}
		renamed = append(renamed, occurrence)
	}

	i.replaceDocumentLocked(newDocID, renamed)
}

// MarkResolvedReferencesDirty converts resolved non-declaration occurrences
// back into unresolved candidates.
//
// Project-wide declaration changes can alter reference resolution in other
// files. Keeping declaration occurrences while invalidating references avoids
// rescanning every source file on each parse refresh; search can re-resolve the
// dirty candidates lazily on the next indexed query.
func (i *Index) MarkResolvedReferencesDirty() {
	i.mu.Lock()
	defer i.mu.Unlock()

	i.ensureMaps()
	docs := make(map[string][]Occurrence)
	for docID, occurrences := range i.byDocument {
		for _, occurrence := range occurrences {
			if occurrence.IsDeclaration {
				docs[docID] = append(docs[docID], occurrence)
				continue
			}
			if occurrence.Text == "" {
				occurrence.Text = occurrence.Symbol.Name
			}
			occurrence.Symbol = SymbolKey{}
			occurrence.Role = UnresolvedCandidate
			occurrence.IsResolved = false
			docs[docID] = append(docs[docID], occurrence)
		}
	}
	for docID, occurrences := range i.unresolvedByDocument {
		docs[docID] = append(docs[docID], occurrences...)
	}

	i.bySymbol = make(map[SymbolKey][]Occurrence)
	i.byDocument = make(map[string][]Occurrence)
	i.unresolvedByDocument = make(map[string][]Occurrence)
	i.byName = make(map[string][]Occurrence)
	for docID, occurrences := range docs {
		i.replaceDocumentLocked(docID, occurrences)
	}
}

// ReferencesTo returns sorted resolved occurrences for a symbol.
func (i *Index) ReferencesTo(key SymbolKey, includeDeclaration bool) []Occurrence {
	i.mu.RLock()
	defer i.mu.RUnlock()

	occurrences := make([]Occurrence, 0, len(i.bySymbol[key]))
	for _, occurrence := range i.bySymbol[key] {
		if occurrence.IsDeclaration && !includeDeclaration {
			continue
		}
		occurrences = append(occurrences, occurrence)
	}

	sortOccurrenceSlice(occurrences)
	return occurrences
}

// OccurrencesInDocument returns sorted resolved occurrences for a symbol in one document.
func (i *Index) OccurrencesInDocument(docID string, key SymbolKey) []Occurrence {
	i.mu.RLock()
	defer i.mu.RUnlock()

	occurrences := make([]Occurrence, 0)
	for _, occurrence := range i.byDocument[docID] {
		if occurrence.Symbol == key {
			occurrences = append(occurrences, occurrence)
		}
	}

	sortOccurrenceSlice(occurrences)
	return occurrences
}

// ResolvedInDocument returns every resolved occurrence currently indexed for a document.
func (i *Index) ResolvedInDocument(docID string) []Occurrence {
	i.mu.RLock()
	defer i.mu.RUnlock()

	occurrences := append([]Occurrence(nil), i.byDocument[docID]...)
	sortOccurrenceSlice(occurrences)
	return occurrences
}

// UnresolvedInDocument returns sorted unresolved candidate occurrences for a document.
func (i *Index) UnresolvedInDocument(docID string) []Occurrence {
	i.mu.RLock()
	defer i.mu.RUnlock()

	occurrences := append([]Occurrence(nil), i.unresolvedByDocument[docID]...)
	sortOccurrenceSlice(occurrences)
	return occurrences
}

// OccurrencesNamed returns sorted resolved occurrences with a matching symbol name.
func (i *Index) OccurrencesNamed(name string) []Occurrence {
	i.mu.RLock()
	defer i.mu.RUnlock()

	occurrences := append([]Occurrence(nil), i.byName[name]...)
	sortOccurrenceSlice(occurrences)
	return occurrences
}

func (i *Index) replaceDocumentLocked(docID string, occurrences []Occurrence) {
	i.deleteDocumentLocked(docID)

	for _, occurrence := range deduplicateOccurrences(occurrences) {
		occurrence.DocID = docID
		if !occurrence.IsResolved {
			i.unresolvedByDocument[docID] = append(i.unresolvedByDocument[docID], occurrence)
			continue
		}

		i.byDocument[docID] = append(i.byDocument[docID], occurrence)
		i.bySymbol[occurrence.Symbol] = append(i.bySymbol[occurrence.Symbol], occurrence)
		if occurrence.Symbol.Name != "" {
			i.byName[occurrence.Symbol.Name] = append(i.byName[occurrence.Symbol.Name], occurrence)
		}
	}

	sortOccurrenceSlice(i.byDocument[docID])
	sortOccurrenceSlice(i.unresolvedByDocument[docID])
	for symbol := range i.bySymbol {
		sortOccurrenceSlice(i.bySymbol[symbol])
	}
	for name := range i.byName {
		sortOccurrenceSlice(i.byName[name])
	}
}

func (i *Index) ensureMaps() {
	if i.bySymbol == nil {
		i.bySymbol = make(map[SymbolKey][]Occurrence)
	}
	if i.byDocument == nil {
		i.byDocument = make(map[string][]Occurrence)
	}
	if i.unresolvedByDocument == nil {
		i.unresolvedByDocument = make(map[string][]Occurrence)
	}
	if i.byName == nil {
		i.byName = make(map[string][]Occurrence)
	}
}

func deduplicateOccurrences(occurrences []Occurrence) []Occurrence {
	seen := make(map[occurrenceIdentity]bool)
	result := make([]Occurrence, 0, len(occurrences))
	for _, occurrence := range occurrences {
		key := occurrenceKey(occurrence)
		if seen[key] {
			continue
		}
		seen[key] = true
		result = append(result, occurrence)
	}

	return result
}

func removeOccurrence(occurrences []Occurrence, target Occurrence) []Occurrence {
	result := occurrences[:0]
	for _, occurrence := range occurrences {
		if occurrenceKey(occurrence) == occurrenceKey(target) {
			continue
		}
		result = append(result, occurrence)
	}

	return result
}

type occurrenceIdentity struct {
	DocID          string
	StartLine      uint
	StartCharacter uint
	EndLine        uint
	EndCharacter   uint
	Text           string
	Role           Role
	Symbol         SymbolKey
}

func occurrenceKey(occurrence Occurrence) occurrenceIdentity {
	return occurrenceIdentity{
		DocID:          occurrence.DocID,
		StartLine:      occurrence.Range.Start.Line,
		StartCharacter: occurrence.Range.Start.Character,
		EndLine:        occurrence.Range.End.Line,
		EndCharacter:   occurrence.Range.End.Character,
		Text:           occurrence.Text,
		Role:           occurrence.Role,
		Symbol:         occurrence.Symbol,
	}
}

func sortOccurrenceSlice(occurrences []Occurrence) {
	slices.SortFunc(occurrences, func(a, b Occurrence) int {
		if byDoc := cmp.Compare(a.DocID, b.DocID); byDoc != 0 {
			return byDoc
		}
		if byLine := cmp.Compare(a.Range.Start.Line, b.Range.Start.Line); byLine != 0 {
			return byLine
		}
		if byCharacter := cmp.Compare(a.Range.Start.Character, b.Range.Start.Character); byCharacter != 0 {
			return byCharacter
		}
		return cmp.Compare(a.Symbol.Name, b.Symbol.Name)
	})
}
