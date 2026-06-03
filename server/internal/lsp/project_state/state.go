package project_state

import (
	"fmt"
	"sort"
	"strings"
	"sync"

	trie "github.com/pherrymason/c3-lsp/internal/lsp/symbol_trie"
	"github.com/pherrymason/c3-lsp/internal/lsp/usage"
	"github.com/pherrymason/c3-lsp/pkg/document"
	"github.com/pherrymason/c3-lsp/pkg/fs"
	"github.com/pherrymason/c3-lsp/pkg/option"
	"github.com/pherrymason/c3-lsp/pkg/parser"
	"github.com/pherrymason/c3-lsp/pkg/symbols"
	"github.com/pherrymason/c3-lsp/pkg/symbols_table"
	"github.com/pherrymason/c3-lsp/pkg/utils"
	"github.com/tliron/commonlog"
	protocol "github.com/tliron/glsp/protocol_3_16"
)

// ProjectState is the central state manager that holds all parsed information.
type ProjectState struct {
	documents           *document.DocumentStore    // Active documents store
	symbolsTable        symbols_table.SymbolsTable // Source of truth - hierarchical storage (Document → Module → Symbols)
	fqnIndex            *trie.Trie                 // Fast lookup index - trie-based Full Qualified Name search (module::symbol)
	receiverMethodIndex *receiverMethodIndex       // Fast lookup index for receiver-bound methods used by member completion
	usageIndex          *usage.Index               // Fast lookup index for declarations and resolved usage occurrences
	declarationSurfaces map[string]string          // Stable declaration fingerprint per document for lazy usage-reference invalidation
	speculativeBase     *ProjectState              // Optional immutable lookup parent for document-local speculative completion state
	speculativeDocs     map[string]bool            // Documents shadowed by this speculative state and hidden from speculativeBase lookups

	diagnostics map[string][]protocol.Diagnostic

	logger       commonlog.Logger
	debugEnabled bool

	documentLocksMu sync.Mutex
	documentLocks   map[string]*sync.Mutex
}

func NewProjectState(logger commonlog.Logger, languageVersion option.Option[string], debug bool) ProjectState {
	projectState := ProjectState{
		documents:           document.NewDocumentStore(fs.FileStorage{}),
		symbolsTable:        symbols_table.NewSymbolsTable(),
		fqnIndex:            trie.NewTrie(),
		receiverMethodIndex: newReceiverMethodIndex(),
		usageIndex:          usage.NewIndex(),
		declarationSurfaces: make(map[string]string),
		diagnostics:         make(map[string][]protocol.Diagnostic),
		documentLocks:       make(map[string]*sync.Mutex),

		logger:       logger,
		debugEnabled: debug,
	}

	return projectState
}

func (s ProjectState) GetProjectRootURI() string {
	return s.documents.RootURI
}
func (s *ProjectState) SetProjectRootURI(rootURI string) {
	s.documents.RootURI = rootURI
}

func (s *ProjectState) GetDocument(docId string) *document.Document {
	doc, _ := s.documents.Get(docId)
	return doc
}

func (s *ProjectState) GetUnitModulesByDoc(docId string) *symbols_table.UnitModules {
	value := s.symbolsTable.GetByDoc(docId)
	return value
}

func (s *ProjectState) GetAllUnitModules() map[protocol.DocumentUri]symbols_table.UnitModules {
	return s.symbolsTable.All()
}

func (s *ProjectState) SearchByFQN(query string) []symbols.Indexable {
	localResults := s.fqnIndex.Search(query)
	if s.speculativeBase == nil {
		return localResults
	}

	return mergeSpeculativeIndexables(localResults, s.speculativeBase.SearchByFQN(query), s.speculativeDocs)
}

// SearchReceiverMethods returns receiver-bound methods indexed for receiver and
// optionally filtered by method-name prefix. The receiver string is the parsed
// receiver identifier, not a canonical resolved type ID, so callers must still
// apply visibility and receiver-relationship checks before surfacing results.
func (s *ProjectState) SearchReceiverMethods(receiver string, prefix string) []*symbols.Function {
	localMethods := s.receiverMethodIndex.Search(receiver, prefix)
	if s.speculativeBase == nil {
		return localMethods
	}

	return mergeSpeculativeReceiverMethods(localMethods, s.speculativeBase.SearchReceiverMethods(receiver, prefix), s.speculativeDocs)
}

// GetUsageIndex returns the in-memory symbol occurrence index owned by the project state.
func (s *ProjectState) GetUsageIndex() *usage.Index {
	return s.usageIndex
}

func (s *ProjectState) GetDocumentDiagnostics() map[string][]protocol.Diagnostic {
	return s.diagnostics
}

func (s *ProjectState) SetLanguageVersion(languageVersion string, c3cLibPath string) {
	stdlibModules := LoadStdLib(s.logger, languageVersion, c3cLibPath)
	s.indexParsedSymbols(stdlibModules, stdlibModules.DocId())

	s.symbolsTable.Register(stdlibModules, symbols_table.PendingToResolve{})
}

func (s *ProjectState) SetDocumentDiagnostics(docId string, diagnostics []protocol.Diagnostic) {
	s.diagnostics[docId] = diagnostics
}

func (s *ProjectState) ClearDocumentDiagnostics() {
	for k := range s.diagnostics {
		delete(s.diagnostics, k)
	}
}
func (s *ProjectState) RemoveDocumentDiagnostics(docId string) {
	delete(s.diagnostics, docId)
}

func (s *ProjectState) LockDocument(docId string) func() {
	docLock := s.getDocumentLock(docId)
	docLock.Lock()

	return func() {
		docLock.Unlock()
	}
}

func (s *ProjectState) getDocumentLock(docId string) *sync.Mutex {
	s.documentLocksMu.Lock()
	defer s.documentLocksMu.Unlock()

	docLock, ok := s.documentLocks[docId]
	if !ok {
		docLock = &sync.Mutex{}
		s.documentLocks[docId] = docLock
	}

	return docLock
}

func (s *ProjectState) RefreshDocumentIdentifiers(doc *document.Document, parser *parser.Parser) {
	parsedModules, pendingTypes := parser.ParseSymbols(doc)
	declarationSurface := signatureForDeclarationSurface(parsedModules)
	previousSurface, hadPreviousSurface := s.declarationSurfaces[doc.URI]
	declarationSurfaceChanged := !hadPreviousSurface || previousSurface != declarationSurface

	// Store elements in the state
	s.documents.Set(doc)
	s.symbolsTable.Register(parsedModules, pendingTypes)
	s.indexParsedSymbols(parsedModules, doc.URI)
	if declarationSurfaceChanged {
		s.usageIndex.MarkResolvedReferencesDirty()
	}
	s.usageIndex.ReplaceDocument(doc.URI, usage.CollectDocumentOccurrences(doc, parsedModules))
	s.declarationSurfaces[doc.URI] = declarationSurface
}

// BuildSpeculativeDocumentState parses doc into an isolated, read-only project
// state for completion recovery. It overlays the speculative document on top of
// the stable project state so placeholder completion can re-index only the
// edited document while sharing existing project indexes for all other files.
//
// This deliberately does not update the real document store, symbols table,
// usage index, or pending-resolution queues. Callers use it when they need a
// placeholder parse to recover local variables from incomplete code while an LSP
// completion request is in flight.
func (s *ProjectState) BuildSpeculativeDocumentState(doc *document.Document, parser *parser.Parser) *ProjectState {
	parsedModules, pendingTypes := parser.ParseSymbols(doc)

	speculativeDocuments := document.NewDocumentStore(fs.FileStorage{})
	speculativeDocuments.RootURI = s.documents.RootURI
	speculativeDocuments.Set(doc)

	speculativeState := &ProjectState{
		documents:           speculativeDocuments,
		symbolsTable:        s.symbolsTable.CloneForSpeculation(),
		fqnIndex:            trie.NewTrie(),
		receiverMethodIndex: newReceiverMethodIndex(),
		usageIndex:          usage.NewIndex(),
		declarationSurfaces: make(map[string]string),
		speculativeBase:     s,
		speculativeDocs:     map[string]bool{doc.URI: true},
		diagnostics:         make(map[string][]protocol.Diagnostic),
		documentLocks:       make(map[string]*sync.Mutex),
		logger:              s.logger,
		debugEnabled:        s.debugEnabled,
	}
	speculativeState.symbolsTable.Register(parsedModules, pendingTypes)
	speculativeState.indexParsedSymbols(parsedModules, doc.URI)

	return speculativeState
}

func (s *ProjectState) DeleteDocument(docId string) {
	unlockDocument := s.LockDocument(docId)
	defer unlockDocument()

	s.symbolsTable.DeleteDocument(docId)
	s.fqnIndex.ClearByTag(docId)
	s.receiverMethodIndex.ClearByDocument(docId)
	s.usageIndex.DeleteDocument(docId)
	delete(s.declarationSurfaces, docId)
}

func (s *ProjectState) RenameDocument(oldDocId string, newDocId string) {
	s.documents.Rename(oldDocId, newDocId)
	s.fqnIndex.ClearByTag(oldDocId)
	s.receiverMethodIndex.ClearByDocument(oldDocId)
	s.symbolsTable.RenameDocument(oldDocId, newDocId)
	s.usageIndex.RenameDocument(oldDocId, newDocId)
	if declarationSurface, ok := s.declarationSurfaces[oldDocId]; ok {
		s.declarationSurfaces[newDocId] = declarationSurface
		delete(s.declarationSurfaces, oldDocId)
	}

	x := s.symbolsTable.GetByDoc(newDocId)
	s.indexParsedSymbols(*x, newDocId)
}

func (s *ProjectState) UpdateDocument(docURI protocol.DocumentUri, changes []interface{}, parser *parser.Parser) {
	docId := utils.NormalizePath(docURI)
	doc, ok := s.documents.Get(docId)
	if !ok {
		return
	}

	doc.ApplyChanges(changes)

	s.RefreshDocumentIdentifiers(doc, parser)
}

func (s *ProjectState) CloseDocument(uri protocol.DocumentUri) {
	docId := utils.NormalizePath(uri)
	s.documents.Close(docId)
}

func (s *ProjectState) indexParsedSymbols(parsedModules symbols_table.UnitModules, docId string) {
	s.fqnIndex.ClearByTag(docId)
	s.receiverMethodIndex.ClearByDocument(docId)

	// Register in the index, the root elements
	for _, module := range parsedModules.Modules() {
		for _, fun := range module.ChildrenFunctions {
			s.fqnIndex.Insert(fun)
			s.receiverMethodIndex.Insert(fun, docId)
		}
		for _, variable := range module.Variables {
			s.fqnIndex.Insert(variable)
		}
		for _, enum := range module.Enums {
			s.fqnIndex.Insert(enum)
		}
		for _, fault := range module.Faults {
			s.fqnIndex.Insert(fault)
		}
		for _, strukt := range module.Structs {
			s.fqnIndex.Insert(strukt)
		}
		for _, bitstruct := range module.Bitstructs {
			s.fqnIndex.Insert(bitstruct)
		}
		for _, def := range module.Defs {
			s.fqnIndex.Insert(def)
		}
		for _, distinct := range module.Distincts {
			s.fqnIndex.Insert(distinct)
		}
	}
}

func (s *ProjectState) debug(message string, debugger FindDebugger) {
	if !s.debugEnabled {
		return
	}

	maxo := utils.Min(debugger.depth, 20)
	prep := "|" + strings.Repeat(".", maxo)
	if debugger.depth > 8 {
		prep = fmt.Sprintf("%s (%d)", prep, debugger.depth)
	}

	s.logger.Debug(fmt.Sprintf("%s %s", prep, message))
}

// mergeSpeculativeIndexables returns local speculative results followed by base
// results that are not shadowed by speculative document IDs. This lets a
// speculative completion state re-index only the edited document while retaining
// access to stable project declarations through speculativeBase.
func mergeSpeculativeIndexables(localResults []symbols.Indexable, baseResults []symbols.Indexable, shadowedDocs map[string]bool) []symbols.Indexable {
	if len(baseResults) == 0 {
		return localResults
	}

	merged := make([]symbols.Indexable, 0, len(localResults)+len(baseResults))
	seen := make(map[string]bool, len(localResults))
	for _, result := range localResults {
		merged = append(merged, result)
		seen[result.GetFQN()] = true
	}

	for _, result := range baseResults {
		if shadowedDocs[result.GetDocumentURI()] || seen[result.GetFQN()] {
			continue
		}
		merged = append(merged, result)
		seen[result.GetFQN()] = true
	}

	return merged
}

// mergeSpeculativeReceiverMethods returns local speculative receiver methods
// followed by unshadowed base methods. It mirrors mergeSpeculativeIndexables for
// the receiver-method index, whose values are concrete Function pointers.
func mergeSpeculativeReceiverMethods(localMethods []*symbols.Function, baseMethods []*symbols.Function, shadowedDocs map[string]bool) []*symbols.Function {
	if len(baseMethods) == 0 {
		return localMethods
	}

	merged := make([]*symbols.Function, 0, len(localMethods)+len(baseMethods))
	seen := make(map[string]bool, len(localMethods))
	for _, method := range localMethods {
		merged = append(merged, method)
		seen[method.GetFQN()] = true
	}

	for _, method := range baseMethods {
		if shadowedDocs[method.GetDocumentURI()] || seen[method.GetFQN()] {
			continue
		}
		merged = append(merged, method)
		seen[method.GetFQN()] = true
	}

	return merged
}

// signatureForDeclarationSurface returns a stable fingerprint of declarations
// that can affect cross-document usage resolution. Function bodies and local
// statement edits intentionally do not affect the signature, allowing didChange
// refreshes to avoid dirtying every resolved reference when only implementation
// text changed.
func signatureForDeclarationSurface(parsedModules symbols_table.UnitModules) string {
	entries := []string{}
	for _, module := range parsedModules.Modules() {
		moduleName := module.GetName()
		entries = append(entries, "module:"+moduleName)

		imports := append([]string(nil), module.Imports...)
		sort.Strings(imports)
		for _, importPath := range imports {
			entries = append(entries, moduleName+":import:"+importPath)
		}

		for _, variable := range module.Variables {
			entries = append(entries, moduleName+":var:"+variable.GetName()+":"+variable.GetType().String())
		}
		for _, enum := range module.Enums {
			entries = append(entries, moduleName+":enum:"+enum.GetName())
		}
		for _, constDef := range module.ConstDefs {
			entries = append(entries, moduleName+":constdef:"+constDef.GetName())
		}
		for _, fault := range module.Faults {
			entries = append(entries, moduleName+":fault:"+fault.GetName())
		}
		for _, strukt := range module.Structs {
			entries = append(entries, moduleName+":struct:"+strukt.GetName())
		}
		for _, bitstruct := range module.Bitstructs {
			entries = append(entries, moduleName+":bitstruct:"+bitstruct.GetName())
		}
		for _, def := range module.Defs {
			entries = append(entries, moduleName+":def:"+def.GetName())
		}
		for _, distinct := range module.Distincts {
			entries = append(entries, moduleName+":distinct:"+distinct.GetName())
		}
		for _, interf := range module.Interfaces {
			entries = append(entries, moduleName+":interface:"+interf.GetName())
		}
		for _, fun := range module.ChildrenFunctions {
			entries = append(entries, moduleName+":fn:"+fun.GetFQN()+":"+fun.DisplaySignature(false))
		}
	}

	sort.Strings(entries)
	return strings.Join(entries, "\n")
}
