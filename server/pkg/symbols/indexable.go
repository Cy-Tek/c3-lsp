package symbols

import (
	"fmt"

	protocol "github.com/tliron/glsp/protocol_3_16"
)

type SymbolType int

// Declarar constantes para los días de la semana utilizando iota
const (
	ModuleSymbolType SymbolType = iota
	FunctionSymbolType
	VariableSymbolType
	EnumSymbolType
	EnumeratorSymbolType
	FaultSymbolType
	FaultConstantType
	ConstDefSymbolType
	ConstDefConstantType
	StructSymbolType
	StructMemberSymbolType
	BitstructSymbolType
)

type Indexable interface {
	GetName() string
	GetFQN() string // Get Full Qualified Name
	GetKind() protocol.CompletionItemKind
	GetDocumentURI() string
	GetIdRange() Range
	GetDocumentRange() Range
	GetModuleString() string
	GetModule() ModulePath
	GetModuleDeclarationID() string
	IsSubModuleOf(parentModule ModulePath) bool
	IsPrivate() bool
	IsLocal() bool
	IsVisibleFrom(currentModule *Module, requesterDoc string) bool

	GetDocComment() *DocComment
	GetHoverInfo() string
	GetCompletionDetail() string
	HasSourceCode() bool // This will return false for that code that is not accesible either because it belongs to the stdlib, or inside a .c3lib library. This results in disabling "Go to definition" / "Go to declaration" on these symbols

	Children() []Indexable
	ChildrenNames() []string
	NestedScopes() []Indexable
	ChildrenWithoutScopes() []Indexable
	Insert(symbol Indexable)
	InsertNestedScope(symbol Indexable)
}

type Typeable interface {
	GetType() *Type
}

type IndexableCollection []Indexable

type BaseIndexable struct {
	Name           string                      `json:"name"`
	ModuleString   string                      `json:"module"`
	Module         ModulePath                  `json:"-"` // Skip - will be reconstructed from moduleString
	ModuleDeclID   string                      `json:"moduleDeclarationID,omitempty"`
	DocumentURI    string                      `json:"documentURI"`
	HasSourceCode_ bool                        `json:"hasSourceCode"`
	IdRange        Range                       `json:"idRange"`
	DocRange       Range                       `json:"docRange"`
	Kind           protocol.CompletionItemKind `json:"kind"`
	DocComment     *DocComment                 `json:"docComment,omitempty"`
	Attributes     []string                    `json:"attributes,omitempty"`

	Children_      []Indexable `json:"-"` // Skip - reconstructed on load
	ChildrenNames_ []string    `json:"-"` // Skip - reconstructed on load
	NestedScopes_  []Indexable `json:"-"` // Skip - reconstructed on load
}

func (b *BaseIndexable) GetName() string {
	return b.Name
}

func (b *BaseIndexable) GetFQN() string {
	return fmt.Sprintf("%s::%s", b.Module.GetName(), b.GetName())
}

func (b *BaseIndexable) GetKind() protocol.CompletionItemKind {
	return b.Kind
}

func (b *BaseIndexable) GetModuleString() string {
	return b.ModuleString
}

func (b *BaseIndexable) GetModule() ModulePath {
	return b.Module
}

// NewModuleDeclarationID returns the stable identity for one parsed C3 module
// declaration fragment.
//
// C3 allows the same logical module name to be declared in multiple files, and
// even more than once in a single file. @private visibility is based on the
// logical module name, but @local visibility is based on this narrower
// declaration fragment. The declaration start position distinguishes repeated
// same-name module declarations within one document.
func NewModuleDeclarationID(docId string, module string, declarationStart Position) string {
	return fmt.Sprintf("%s:%s:%d:%d", docId, module, declarationStart.Line, declarationStart.Character)
}

// GetModuleDeclarationID returns the parsed module-declaration fragment that
// owns this symbol. Symbols from the same `module ...;` declaration share an
// ID, while same-name modules in another file or later in the same file do not.
func (b *BaseIndexable) GetModuleDeclarationID() string {
	return b.ModuleDeclID
}

func (b *BaseIndexable) IsSubModuleOf(module ModulePath) bool {
	if module.IsEmpty() {
		return false
	}

	return b.Module.IsSubModuleOf(module)
}

func (b *BaseIndexable) GetDocumentURI() string {
	return b.DocumentURI
}

func (b *BaseIndexable) GetDocumentRange() Range {
	return b.DocRange
}

func (b *BaseIndexable) GetIdRange() Range {
	return b.IdRange
}

func (b *BaseIndexable) HasSourceCode() bool {
	return b.HasSourceCode_
}

func (b *BaseIndexable) IsPrivate() bool {
	for _, attr := range b.Attributes {
		if attr == "@private" {
			return true
		}
	}
	return false
}

// IsLocal reports whether this declaration is restricted to its exact module
// declaration fragment by C3's @local attribute.
func (b *BaseIndexable) IsLocal() bool {
	for _, attr := range b.Attributes {
		if attr == "@local" {
			return true
		}
	}
	return false
}

// IsVisibleFrom applies declaration-level visibility for callers that already
// proved the logical module is otherwise reachable.
//
// Public declarations remain visible. @private declarations are visible across
// all fragments with the same logical module name. @local declarations are only
// visible from the same parsed module declaration fragment.
func (b *BaseIndexable) IsVisibleFrom(currentModule *Module, requesterDoc string) bool {
	if b.IsLocal() {
		return currentModule != nil && b.ModuleDeclID != "" && b.ModuleDeclID == currentModule.GetModuleDeclarationID()
	}
	if b.IsPrivate() {
		return currentModule != nil && b.GetModuleString() == currentModule.GetModuleString()
	}
	return true
}

func (b *BaseIndexable) SetDocumentURI(docId string) {
	b.DocumentURI = docId
}

// SetModuleDeclarationID retags the symbol with the parsed module declaration
// that owns it. Parser and graph maintenance code use this when a symbol is
// inserted into a module fragment or a document is renamed.
func (b *BaseIndexable) SetModuleDeclarationID(moduleDeclarationID string) {
	b.ModuleDeclID = moduleDeclarationID
}

func (b *BaseIndexable) GetDocComment() *DocComment {
	return b.DocComment
}

func (b *BaseIndexable) GetAttributes() []string {
	return b.Attributes
}

func (b *BaseIndexable) SetAttributes(attributes []string) {
	b.Attributes = attributes
}

func (b *BaseIndexable) Children() []Indexable {
	return b.Children_
}

func (b *BaseIndexable) ChildrenNames() []string {
	return b.ChildrenNames_
}

func (b *BaseIndexable) NestedScopes() []Indexable {
	return b.NestedScopes_
}

func (b *BaseIndexable) ChildrenWithoutScopes() []Indexable {
	return b.Children_
}

func (b *BaseIndexable) Insert(child Indexable) {
	b.Children_ = append(b.Children_, child)
	b.ChildrenNames_ = append(b.ChildrenNames_, child.GetName())
}

func (b *BaseIndexable) InsertNestedScope(symbol Indexable) {
	b.NestedScopes_ = append(b.NestedScopes_, symbol)
}

func (b *BaseIndexable) SetDocComment(docComment *DocComment) {
	b.DocComment = docComment
}

func (b *BaseIndexable) formatSource(source string) string {
	return fmt.Sprintf("```c3\n%s```", source)
}

func NewBaseIndexable(name string, module string, docId protocol.DocumentUri, idRange Range, docRange Range, kind protocol.CompletionItemKind) BaseIndexable {
	return BaseIndexable{
		Name:           name,
		Module:         NewModulePathFromString(module),
		ModuleString:   module,
		ModuleDeclID:   "",
		DocumentURI:    docId,
		IdRange:        idRange,
		DocRange:       docRange,
		Kind:           kind,
		HasSourceCode_: true,
		DocComment:     nil,
		Attributes:     []string{},
	}
}
