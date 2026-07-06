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

// OptionalFlowKind describes a local introduced by optional control flow.
type OptionalFlowKind string

const (
	// OptionalFlowTryAlias is a local introduced by `if (try value = optional)`.
	OptionalFlowTryAlias OptionalFlowKind = "try_alias"
)

// OptionalFlowInfo records the source optional expression that produced a
// flow-scoped local.
//
// Parser extraction can identify the introduced identifier and the expression
// being unwrapped, but the expression's semantic type may depend on workspace
// lookup. Search uses this metadata to refine the placeholder variable type
// when the symbol is requested.
type OptionalFlowInfo struct {
	// Kind identifies which optional construct introduced this local.
	Kind OptionalFlowKind

	// SourceExpression is the optional expression being unwrapped.
	SourceExpression string

	// SourceRange is the source range occupied by SourceExpression.
	SourceRange Range
}

// CompileTimeTypeInfo records a local compile-time variable whose value is a
// type rather than a runtime value.
//
// Macro bodies can derive type values with builtins such as `$Typefrom(...)`.
// The parser can recognize that syntactic shape without evaluating the macro.
// Search uses this marker to offer the broad `Type::...` reflection surface for
// variables such as `$Type`, while still avoiding kind-specific properties that
// require knowing the concrete enum, struct, or numeric type.
type CompileTimeTypeInfo struct {
	// SourceExpression is the initializer expression that produced the type
	// value, for example `$Typefrom($component_type.linked_type)`.
	SourceExpression string

	// SourceRange is the source range occupied by SourceExpression.
	SourceRange Range
}

type Variable struct {
	Type            Type
	Arg             ArgInfo
	Foreach         option.Option[ForeachInfo]
	OptionalFlow    option.Option[OptionalFlowInfo]
	CompileTimeType option.Option[CompileTimeTypeInfo]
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

// NewOptionalFlowVariable creates a local introduced by optional control-flow
// syntax such as `if (try value = optional)`.
//
// The variableType may be a placeholder because the source expression often
// needs full project state to resolve. The OptionalFlow metadata gives Search
// enough context to replace that placeholder with the unwrapped source type at
// request time.
func NewOptionalFlowVariable(name string, variableType Type, optionalFlowInfo OptionalFlowInfo, module string, docId string, idRange Range, docRange Range) Variable {
	variable := NewVariable(name, variableType, module, docId, idRange, docRange)
	variable.OptionalFlow = option.Some(optionalFlowInfo)

	return variable
}

// NewCompileTimeTypeVariable creates a local variable whose compile-time value
// is known to be a type.
//
// The concrete referenced type may still be unknown to the LSP because macro
// evaluation happens in the compiler, so variableType can remain a placeholder.
// The CompileTimeType metadata gives completion and navigation code a precise
// way to distinguish `$Type::` reflection from ordinary variable lookup.
func NewCompileTimeTypeVariable(name string, variableType Type, compileTimeTypeInfo CompileTimeTypeInfo, module string, docId string, idRange Range, docRange Range) Variable {
	variable := NewVariable(name, variableType, module, docId, idRange, docRange)
	variable.CompileTimeType = option.Some(compileTimeTypeInfo)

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

// HasOptionalFlowInfo reports whether this variable came from optional
// control-flow syntax and should be refined by Search.
func (v *Variable) HasOptionalFlowInfo() bool {
	return v.OptionalFlow.IsSome()
}

// GetOptionalFlowInfo returns metadata for optional-flow-introduced locals.
func (v *Variable) GetOptionalFlowInfo() option.Option[OptionalFlowInfo] {
	return v.OptionalFlow
}

// HasCompileTimeTypeInfo reports whether this variable is known to hold a
// compile-time type value.
func (v *Variable) HasCompileTimeTypeInfo() bool {
	return v.CompileTimeType.IsSome()
}

// GetCompileTimeTypeInfo returns metadata for compile-time type-valued locals.
func (v *Variable) GetCompileTimeTypeInfo() option.Option[CompileTimeTypeInfo] {
	return v.CompileTimeType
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
