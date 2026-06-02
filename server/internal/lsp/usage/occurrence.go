package usage

import "github.com/pherrymason/c3-lsp/pkg/symbols"

// Role describes why a source range is present in the usage index.
//
// The first implementation keeps role classification conservative. Precise
// read/write/call semantics can be layered onto the same enum as the C3 CST/AST
// coverage becomes richer.
type Role string

const (
	// Declaration marks the defining identifier range for an indexed symbol.
	Declaration Role = "declaration"
	// ValueReference marks a resolved value-like reference.
	ValueReference Role = "valueReference"
	// TypeReference marks a resolved type-position reference.
	TypeReference Role = "typeReference"
	// MemberReference marks a resolved field, enum value, or similar member.
	MemberReference Role = "memberReference"
	// MethodReference marks a resolved method reference or method-call target.
	MethodReference Role = "methodReference"
	// ModuleReference marks a resolved module path segment or module name.
	ModuleReference Role = "moduleReference"
	// ImportReference marks a resolved import declaration occurrence.
	ImportReference Role = "importReference"
	// CallCandidate marks a syntactic call target whose exact call semantics are
	// not yet classified.
	CallCandidate Role = "callCandidate"
	// UnresolvedCandidate marks an identifier-like occurrence that did not
	// resolve to a declaration.
	UnresolvedCandidate Role = "unresolvedCandidate"
)

// Occurrence records one source range that either declares or uses a symbol.
//
// Resolved occurrences are stored under Symbol in the primary by-symbol index.
// Unresolved occurrences remain available by document for later diagnostics and
// debugging, but they are not returned by features such as references or rename.
type Occurrence struct {
	Symbol        SymbolKey
	DocID         string
	Range         symbols.Range
	Text          string
	Role          Role
	AccessPath    []string
	ModulePath    []string
	IsDeclaration bool
	IsResolved    bool
}
