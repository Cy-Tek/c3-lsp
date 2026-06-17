package search

import (
	"github.com/pherrymason/c3-lsp/pkg/option"
	"github.com/pherrymason/c3-lsp/pkg/symbols"
)

// syntheticInspectableTypeFor returns a source-less symbol that models built-in
// member surfaces which do not have a normal declaration in the workspace.
//
// C3 exposes `len` on strings and native collection-like values as a semantic
// property. The LSP still needs a symbol for hover and completion, but go-to
// definition should not pretend there is a concrete source location, so the
// generated members are marked as source-less.
func syntheticInspectableTypeFor(valueType symbols.Type, docId string) option.Option[symbols.Indexable] {
	if valueType.GetName() == "any" {
		return syntheticAnyType(valueType.GetModule(), docId)
	}
	if !typeHasBuiltinLen(valueType) {
		return option.None[symbols.Indexable]()
	}

	return syntheticInspectableType(valueType.GetName(), valueType.GetModule(), docId)
}

// syntheticInspectableTypeForIndexable returns source-less built-in members for
// indexed declarations such as typedefs whose semantic surface is compiler
// provided rather than backed by children in the project index.
func syntheticInspectableTypeForIndexable(indexable symbols.Indexable, docId string) option.Option[symbols.Indexable] {
	if !indexableHasBuiltinLen(indexable) {
		return option.None[symbols.Indexable]()
	}

	return syntheticInspectableType(indexable.GetName(), indexable.GetModuleString(), docId)
}

// syntheticInspectableType constructs the source-less container used when the
// compiler exposes members on a type but the project index has no source-backed
// declaration to return for those members.
func syntheticInspectableType(name string, module string, docId string) option.Option[symbols.Indexable] {
	member := syntheticLenMember(module, docId)

	strukt := symbols.NewStruct(
		name,
		[]string{},
		[]*symbols.StructMember{&member},
		module,
		docId,
		symbols.NewRange(0, 0, 0, 0),
		symbols.NewRange(0, 0, 0, 0),
	)
	strukt.BaseIndexable.HasSourceCode_ = false

	return option.Some[symbols.Indexable](&strukt)
}

// syntheticLenMember returns the source-less `usz len` member used by built-in
// string and collection surfaces.
func syntheticLenMember(module string, docId string) symbols.StructMember {
	member := symbols.NewStructMember(
		"len",
		symbols.NewBaseTypeBuilder("usz", module).Build(),
		option.None[[2]uint](),
		module,
		docId,
		symbols.NewRange(0, 0, 0, 0),
	)
	member.BaseIndexable.HasSourceCode_ = false

	return member
}

// syntheticAnyType returns the compiler-provided member surface for C3's `any`
// builtin type. The type has no source-backed declaration in project indexes,
// but member completion and hover should still expose the fields the language
// makes available.
func syntheticAnyType(module string, docId string) option.Option[symbols.Indexable] {
	ptr := syntheticBuiltinMember("ptr", symbols.NewBaseTypeBuilder("void*", module).Build(), module, docId)
	typeMember := syntheticBuiltinMember("type", symbols.NewBaseTypeBuilder("typeid", module).Build(), module, docId)

	strukt := symbols.NewStruct(
		"any",
		[]string{},
		[]*symbols.StructMember{&ptr, &typeMember},
		module,
		docId,
		symbols.NewRange(0, 0, 0, 0),
		symbols.NewRange(0, 0, 0, 0),
	)
	strukt.BaseIndexable.HasSourceCode_ = false

	return option.Some[symbols.Indexable](&strukt)
}

// syntheticBuiltinMember creates a source-less field for a compiler-provided
// member surface.
func syntheticBuiltinMember(name string, memberType symbols.Type, module string, docId string) symbols.StructMember {
	member := symbols.NewStructMember(
		name,
		memberType,
		option.None[[2]uint](),
		module,
		docId,
		symbols.NewRange(0, 0, 0, 0),
	)
	member.BaseIndexable.HasSourceCode_ = false

	return member
}

// indexableHasBuiltinLen reports whether an already indexed type should still
// expose a compiler-provided `len` property in addition to its source-backed
// members and methods.
func indexableHasBuiltinLen(indexable symbols.Indexable) bool {
	if def, ok := indexable.(*symbols.Def); ok && def.ResolvesToType() {
		return indexable.GetName() == "String" || typeHasBuiltinLen(*def.ResolvedType())
	}

	return indexable.GetName() == "String"
}

// typeHasBuiltinLen reports whether valueType has C3's built-in length
// property. This is intentionally narrow: declared struct fields and receiver
// methods continue to come from indexed symbols, while this helper covers only
// compiler-provided surfaces.
func typeHasBuiltinLen(valueType symbols.Type) bool {
	return valueType.GetName() == "String" || valueType.IsCollection()
}
