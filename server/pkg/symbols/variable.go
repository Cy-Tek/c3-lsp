package symbols

import (
	"fmt"

	"github.com/pherrymason/c3-lsp/pkg/option"
	protocol "github.com/tliron/glsp/protocol_3_16"
)

type ArgInfo struct {
	// Whether this variable came from a vararg, that is, ...args
	VarArg bool

	// The default value for the argument that originated this variable, if any
	Default option.Option[string]
}

// ForeachInfo describes the collection expression that introduced a foreach
// loop variable.
//
// The parser can identify the binder and its source range, but the final item
// type often depends on project-wide symbol resolution, such as imported generic
// containers or typedef aliases. Search keeps this metadata on the variable so
// it can refine the placeholder type once the whole ProjectState is available.
type ForeachInfo struct {
	// CollectionExpression is the source text after `:` in the foreach
	// condition, for example `self.entries`.
	CollectionExpression string

	// CollectionRange is the source range occupied by CollectionExpression.
	CollectionRange Range

	// ByReference is true for binders written with `&`, such as `&item`.
	ByReference bool
}

type Variable struct {
	Type    Type
	Arg     ArgInfo
	Foreach option.Option[ForeachInfo]
	BaseIndexable
}

func NewVariable(name string, variableType Type, module string, docId string, idRange Range, docRange Range) Variable {
	return Variable{
		Type: variableType,
		BaseIndexable: NewBaseIndexable(
			name,
			module,
			docId,
			idRange,
			docRange,
			protocol.CompletionItemKindVariable,
		),
	}
}

// NewForeachVariable creates a local variable introduced by a foreach binder.
//
// The variableType is intentionally allowed to be a placeholder because foreach
// item types may depend on collection expressions that require workspace-level
// lookup. The accompanying ForeachInfo gives later resolver phases enough
// source context to replace that placeholder with a concrete type.
func NewForeachVariable(name string, variableType Type, foreachInfo ForeachInfo, module string, docId string, idRange Range, docRange Range) Variable {
	variable := NewVariable(name, variableType, module, docId, idRange, docRange)
	variable.Foreach = option.Some(foreachInfo)

	return variable
}

func NewConstant(name string, variableType Type, module string, docId string, idRange Range, docRange Range) Variable {
	return Variable{
		Type: variableType,
		BaseIndexable: NewBaseIndexable(
			name,
			module,
			docId,
			idRange,
			docRange,
			protocol.CompletionItemKindConstant,
		),
	}
}

func (v *Variable) GetArgInfo(arg ArgInfo) *ArgInfo {
	return &v.Arg
}

// HasForeachInfo reports whether this variable came from a foreach binder.
func (v *Variable) HasForeachInfo() bool {
	return v.Foreach.IsSome()
}

// GetForeachInfo returns metadata for foreach-introduced locals.
func (v *Variable) GetForeachInfo() option.Option[ForeachInfo] {
	return v.Foreach
}

func (v *Variable) SetArgInfo(arg ArgInfo) {
	v.Arg = arg
}

func (v *Variable) GetType() *Type {
	return &v.Type
}

func (v Variable) IsConstant() bool {
	return v.Kind == protocol.CompletionItemKindConstant
}

func (v Variable) GetHoverInfo() string {
	return fmt.Sprintf("%s %s", v.GetType(), v.GetName())
}

func (v Variable) GetCompletionDetail() string {
	return v.GetType().String()
}
