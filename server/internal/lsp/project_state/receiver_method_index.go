package project_state

import (
	"sort"
	"strings"

	"github.com/pherrymason/c3-lsp/pkg/symbols"
)

// receiverMethodIndex stores type-bound functions by their parsed receiver
// identifier so member completion can ask for methods on a receiver without
// walking every symbol visible from the current scope.
//
// Receiver identifiers are intentionally raw parser strings for now. A method
// declared as `fn void Thing.draw(...)` is indexed under `Thing`, while a method
// declared as `fn void app::Thing.draw(...)` is indexed under `app::Thing`.
// Completion still performs module-visibility and receiver-relationship checks
// after querying this index because the raw receiver text is not yet a canonical
// resolved type identity.
type receiverMethodIndex struct {
	// byReceiver stores the primary lookup path for completion: receiver text to
	// method FQN to parsed function. The FQN key deduplicates declarations that may
	// be discovered through both leaf-name and qualified-name receiver queries.
	byReceiver map[string]map[string]*symbols.Function

	// byDocument stores the reverse lookup path for refresh, delete, and rename.
	// Entries are tagged with the document ID passed to Insert rather than the
	// Function's embedded DocumentURI so renamed documents can be cleared even when
	// the parsed symbol still carries its original URI.
	byDocument map[string]map[string]map[string]bool
}

// newReceiverMethodIndex creates an empty receiver-method index.
func newReceiverMethodIndex() *receiverMethodIndex {
	return &receiverMethodIndex{
		byReceiver: make(map[string]map[string]*symbols.Function),
		byDocument: make(map[string]map[string]map[string]bool),
	}
}

// ClearByDocument removes every method tagged with docId. It is called when a
// document is refreshed, deleted, or renamed so stale method pointers are not
// retained after the symbols table changes. Clearing is bounded to the touched
// document's indexed methods rather than scanning every receiver bucket.
func (idx *receiverMethodIndex) ClearByDocument(docId string) {
	documentEntries := idx.byDocument[docId]
	if len(documentEntries) == 0 {
		return
	}

	for receiver, fqns := range documentEntries {
		methods := idx.byReceiver[receiver]
		for fqn := range fqns {
			delete(methods, fqn)
		}
		if len(methods) == 0 {
			delete(idx.byReceiver, receiver)
		}
	}
	delete(idx.byDocument, docId)
}

// Insert records fn when it is a receiver-bound method or type macro. Plain
// functions and macros without a receiver are ignored because they cannot be
// offered by member completion. docId is the owning document tag used for later
// refresh/delete cleanup.
func (idx *receiverMethodIndex) Insert(fn *symbols.Function, docId string) {
	if fn == nil || fn.GetTypeIdentifier() == "" {
		return
	}

	receiver := fn.GetTypeIdentifier()
	fqn := fn.GetFQN()
	if idx.byReceiver[receiver] == nil {
		idx.byReceiver[receiver] = make(map[string]*symbols.Function)
	}
	idx.byReceiver[receiver][fqn] = fn

	if idx.byDocument[docId] == nil {
		idx.byDocument[docId] = make(map[string]map[string]bool)
	}
	if idx.byDocument[docId][receiver] == nil {
		idx.byDocument[docId][receiver] = make(map[string]bool)
	}
	idx.byDocument[docId][receiver][fqn] = true
}

// Search returns methods indexed for receiver whose method name starts with
// prefix. The returned slice is newly allocated and sorted by FQN so completion
// order remains deterministic despite the map-backed index.
func (idx *receiverMethodIndex) Search(receiver string, prefix string) []*symbols.Function {
	methodsByFQN := idx.byReceiver[receiver]
	if len(methodsByFQN) == 0 {
		return nil
	}

	methods := make([]*symbols.Function, 0, len(methodsByFQN))
	for _, fn := range methodsByFQN {
		if prefix == "" || strings.HasPrefix(fn.GetMethodName(), prefix) {
			methods = append(methods, fn)
		}
	}
	sort.Slice(methods, func(i int, j int) bool {
		return methods[i].GetFQN() < methods[j].GetFQN()
	})

	return methods
}
