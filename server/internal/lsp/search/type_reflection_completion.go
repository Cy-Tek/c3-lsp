package search

import (
	"slices"
	"strings"

	l "github.com/pherrymason/c3-lsp/internal/lsp/project_state"
	"github.com/pherrymason/c3-lsp/pkg/document"
	"github.com/pherrymason/c3-lsp/pkg/document/sourcecode"
	"github.com/pherrymason/c3-lsp/pkg/option"
	"github.com/pherrymason/c3-lsp/pkg/symbols"
	protocol "github.com/tliron/glsp/protocol_3_16"
)

type typeReflectionKind int

const (
	typeReflectionUnknown typeReflectionKind = iota
	typeReflectionCompileTimeType
	typeReflectionPrimitive
	typeReflectionInteger
	typeReflectionFloat
	typeReflectionEnum
	typeReflectionConstDef
	typeReflectionStruct
	typeReflectionUnion
	typeReflectionBitstruct
	typeReflectionFunction
	typeReflectionTypedef
	typeReflectionDistinct
	typeReflectionInterface
	typeReflectionAny
	typeReflectionTypeID
	typeReflectionUntypedList
	typeReflectionFault
)

type typeReflectionTarget struct {
	kind        typeReflectionKind
	name        string
	module      string
	indexable   symbols.Indexable
	sourceRange symbols.Range
}

type typeReflectionProperty struct {
	name       string
	kind       protocol.CompletionItemKind
	detail     string
	applicable func(typeReflectionTarget) bool
}

// typeReflectionProperties is the compile-time `Type::...` surface documented
// by C3's reflection guide. The table stays declarative so applicability rules
// can mirror the language categories without scattering one-off completion
// cases through BuildCompletionList.
var typeReflectionProperties = []typeReflectionProperty{
	{name: "alignment", kind: protocol.CompletionItemKindField, detail: "sz", applicable: reflectionAllRuntimeTypes},
	{name: "from_ordinal", kind: protocol.CompletionItemKindMethod, detail: "fn", applicable: reflectionEnumLikeTypes},
	{name: "has_equals", kind: protocol.CompletionItemKindField, detail: "bool", applicable: reflectionAllRuntimeTypes},
	{name: "is_ordered", kind: protocol.CompletionItemKindField, detail: "bool", applicable: reflectionAllRuntimeTypes},
	{name: "is_substruct", kind: protocol.CompletionItemKindField, detail: "bool", applicable: reflectionStructTypes},
	{name: "len", kind: protocol.CompletionItemKindField, detail: "usz", applicable: reflectionLenTypes},
	{name: "lookup_field", kind: protocol.CompletionItemKindMethod, detail: "fn", applicable: reflectionEnumTypes},
	{name: "max", kind: protocol.CompletionItemKindField, detail: "value", applicable: reflectionNumericTypes},
	{name: "min", kind: protocol.CompletionItemKindField, detail: "value", applicable: reflectionNumericTypes},
	{name: "members", kind: protocol.CompletionItemKindField, detail: "untypedlist", applicable: reflectionMemberListTypes},
	{name: "methods", kind: protocol.CompletionItemKindField, detail: "String[]", applicable: reflectionAllRuntimeTypes},
	{name: "nan", kind: protocol.CompletionItemKindField, detail: "value", applicable: reflectionFloatTypes},
	{name: "inf", kind: protocol.CompletionItemKindField, detail: "value", applicable: reflectionFloatTypes},
	{name: "inner", kind: protocol.CompletionItemKindField, detail: "typeid", applicable: reflectionInnerTypes},
	{name: "kind", kind: protocol.CompletionItemKindField, detail: "TypeKind", applicable: reflectionAllRuntimeTypes},
	{name: "name", kind: protocol.CompletionItemKindField, detail: "String", applicable: reflectionAllRuntimeTypes},
	{name: "qname", kind: protocol.CompletionItemKindField, detail: "String", applicable: reflectionAllRuntimeTypes},
	{name: "cname", kind: protocol.CompletionItemKindField, detail: "String", applicable: reflectionUserDefinedTypes},
	{name: "params", kind: protocol.CompletionItemKindField, detail: "ReflectedParam[]", applicable: reflectionFunctionTypes},
	{name: "parent", kind: protocol.CompletionItemKindField, detail: "typeid", applicable: reflectionParentTypes},
	{name: "returns", kind: protocol.CompletionItemKindField, detail: "typeid", applicable: reflectionFunctionTypes},
	{name: "size", kind: protocol.CompletionItemKindField, detail: "usz", applicable: reflectionAllRuntimeTypes},
	{name: "get_tag", kind: protocol.CompletionItemKindMethod, detail: "fn", applicable: reflectionUserDefinedTypes},
	{name: "has_tag", kind: protocol.CompletionItemKindMethod, detail: "fn bool", applicable: reflectionUserDefinedTypes},
	{name: "typeid", kind: protocol.CompletionItemKindField, detail: "typeid", applicable: reflectionTypeIDTypes},
	{name: "values", kind: protocol.CompletionItemKindField, detail: "value[]", applicable: reflectionEnumLikeTypes},
}

// buildTypeReflectionCompletionItems returns the completion items for a
// `Type::prefix` expression when the text before the final separator resolves
// to a type instead of a module path.
func (s *Search) buildTypeReflectionCompletionItems(
	context modulePathCompletionContext,
	doc *document.Document,
	position symbols.Position,
	state *l.ProjectState,
) option.Option[[]protocol.CompletionItem] {
	if context.modulePath.IsNone() {
		return option.None[[]protocol.CompletionItem]()
	}

	target := s.resolveTypeReflectionTarget(context.modulePath.Get().GetName(), doc.URI, position, state)
	if target.IsNone() {
		return option.None[[]protocol.CompletionItem]()
	}

	editRange := reflectionCompletionReplacementRange(position, context.prefix)
	items := make([]protocol.CompletionItem, 0, len(typeReflectionProperties))
	for _, property := range typeReflectionProperties {
		if !property.applicable(target.Get()) || !strings.HasPrefix(property.name, context.prefix) {
			continue
		}
		items = append(items, typeReflectionCompletionItem(property, editRange))
	}

	return option.Some(items)
}

// typeReflectionReceiverForCompletion resolves a chained expression rooted at a
// reflection value, such as `Enum::values[0].` or `Struct::members[0].`, to a
// synthetic inspectable type whose fields can be completed by the normal member
// completion switch.
func (s *Search) typeReflectionReceiverForCompletion(
	doc *document.Document,
	position symbols.Position,
	state *l.ProjectState,
	symbolInPosition sourcecode.Word,
) option.Option[symbols.Indexable] {
	if len(symbolInPosition.ModulePath()) == 0 || len(symbolInPosition.AccessPath()) == 0 {
		return option.None[symbols.Indexable]()
	}

	target := s.resolveTypeReflectionTarget(reflectionModulePathText(symbolInPosition.ModulePath()), doc.URI, position, state)
	if target.IsNone() {
		return option.None[symbols.Indexable]()
	}

	accessPath := symbolInPosition.AccessPath()
	propertyName := accessPath[0].Text()
	if !typeReflectionPropertyApplies(propertyName, target.Get()) {
		return option.None[symbols.Indexable]()
	}

	if len(accessPath) == 1 {
		return s.typeReflectionPropertyReceiver(target.Get(), propertyName, doc.URI)
	}
	if len(accessPath) == 2 && accessPath[1].Text() == "[]" {
		return s.typeReflectionIndexedReceiver(target.Get(), propertyName, doc.URI)
	}

	return option.None[symbols.Indexable]()
}

func typeReflectionCompletionItem(property typeReflectionProperty, editRange protocol.Range) protocol.CompletionItem {
	return protocol.CompletionItem{
		Label:  property.name,
		Kind:   &property.kind,
		Detail: &property.detail,
		TextEdit: protocol.TextEdit{
			NewText: property.name,
			Range:   editRange,
		},
	}
}

func reflectionCompletionReplacementRange(position symbols.Position, prefix string) protocol.Range {
	startCharacter := position.Character
	if uint(len(prefix)) <= startCharacter {
		startCharacter -= uint(len(prefix))
	}

	return symbols.NewRange(position.Line, startCharacter, position.Line, position.Character).ToLSP()
}

func (s *Search) resolveTypeReflectionTarget(typePath string, docId string, position symbols.Position, state *l.ProjectState) option.Option[typeReflectionTarget] {
	if target := primitiveTypeReflectionTarget(typePath); target.IsSome() {
		return target
	}

	typeName := typePath
	scopedModulePath := option.None[symbols.ModulePath]()
	if separator := strings.LastIndex(typePath, "::"); separator >= 0 {
		scopedModulePath = option.Some(symbols.NewModulePathFromString(typePath[:separator]))
		typeName = typePath[separator+2:]
	}

	params := FindSymbolsParams{
		docId:              docId,
		scopedToModulePath: scopedModulePath,
		position:           option.Some(position),
	}
	for _, candidate := range s.findSymbolsInScope(params, state) {
		if candidate.GetName() != typeName {
			continue
		}
		if target := indexableTypeReflectionTarget(candidate); target.IsSome() {
			return target
		}
	}

	for _, candidate := range state.SearchByFQN(typePath) {
		if target := indexableTypeReflectionTarget(candidate); target.IsSome() {
			return target
		}
	}

	return option.None[typeReflectionTarget]()
}

func primitiveTypeReflectionTarget(typePath string) option.Option[typeReflectionTarget] {
	if strings.Contains(typePath, "::") {
		return option.None[typeReflectionTarget]()
	}

	kind := typeReflectionUnknown
	switch {
	case isC3IntegerType(typePath):
		kind = typeReflectionInteger
	case isC3FloatType(typePath):
		kind = typeReflectionFloat
	default:
		switch typePath {
		case "void":
			kind = typeReflectionPrimitive
		case "bool", "char", "ichar":
			kind = typeReflectionPrimitive
		case "any":
			kind = typeReflectionAny
		case "fault":
			kind = typeReflectionFault
		case "typeid":
			kind = typeReflectionTypeID
		case "untypedlist":
			kind = typeReflectionUntypedList
		}
	}
	if kind == typeReflectionUnknown {
		return option.None[typeReflectionTarget]()
	}

	return option.Some(typeReflectionTarget{kind: kind, name: typePath})
}

func indexableTypeReflectionTarget(indexable symbols.Indexable) option.Option[typeReflectionTarget] {
	target := typeReflectionTarget{
		name:        indexable.GetName(),
		module:      indexable.GetModuleString(),
		indexable:   indexable,
		sourceRange: indexable.GetIdRange(),
	}

	switch typed := indexable.(type) {
	case *symbols.Enum:
		target.kind = typeReflectionEnum
	case *symbols.ConstDef:
		target.kind = typeReflectionConstDef
	case *symbols.Struct:
		if typed.IsUnion() {
			target.kind = typeReflectionUnion
		} else {
			target.kind = typeReflectionStruct
		}
	case *symbols.Bitstruct:
		target.kind = typeReflectionBitstruct
	case *symbols.Def:
		if defIsFunctionReflectionType(typed) {
			target.kind = typeReflectionFunction
		} else {
			target.kind = typeReflectionTypedef
		}
	case *symbols.Distinct:
		target.kind = typeReflectionDistinct
	case *symbols.Interface:
		target.kind = typeReflectionInterface
	case *symbols.Variable:
		if !typed.HasCompileTimeTypeInfo() {
			return option.None[typeReflectionTarget]()
		}
		target.kind = typeReflectionCompileTimeType
	default:
		return option.None[typeReflectionTarget]()
	}

	return option.Some(target)
}

func typeReflectionPropertyApplies(propertyName string, target typeReflectionTarget) bool {
	for _, property := range typeReflectionProperties {
		if property.name == propertyName {
			return property.applicable(target)
		}
	}

	return false
}

func (s *Search) typeReflectionPropertyReceiver(target typeReflectionTarget, propertyName string, docId string) option.Option[symbols.Indexable] {
	switch propertyName {
	case "parent", "returns", "inner", "typeid":
		return option.Some[symbols.Indexable](syntheticTypeIDReflectionType(docId))
	}

	return option.None[symbols.Indexable]()
}

func (s *Search) typeReflectionIndexedReceiver(target typeReflectionTarget, propertyName string, docId string) option.Option[symbols.Indexable] {
	switch propertyName {
	case "values":
		return option.Some[symbols.Indexable](syntheticEnumValueReflectionType(target, docId))
	case "members":
		return option.Some[symbols.Indexable](syntheticReflectedMemberType(docId))
	case "params":
		return option.Some[symbols.Indexable](syntheticReflectedParamType(docId))
	}

	return option.None[symbols.Indexable]()
}

func syntheticEnumValueReflectionType(target typeReflectionTarget, docId string) *symbols.Struct {
	members := []*symbols.StructMember{
		syntheticReflectionMemberPtr("description", "String", docId),
		syntheticReflectionMemberPtr("ordinal", "usz", docId),
	}
	if enum, ok := target.indexable.(*symbols.Enum); ok {
		for _, associatedValue := range enum.GetAssociatedValues() {
			member := symbols.NewStructMember(
				associatedValue.GetName(),
				*associatedValue.GetType(),
				option.None[[2]uint](),
				target.module,
				docId,
				associatedValue.GetIdRange(),
			)
			member.BaseIndexable.HasSourceCode_ = false
			members = append(members, &member)
		}
	}

	return syntheticReflectionStruct("__c3_reflection_enum_value", docId, members)
}

func syntheticReflectedMemberType(docId string) *symbols.Struct {
	return syntheticReflectionStruct("__c3_reflected_member", docId, []*symbols.StructMember{
		syntheticReflectionMemberPtr("name", "String", docId),
		syntheticReflectionMemberPtr("qname", "String", docId),
		syntheticReflectionMemberPtr("cname", "String", docId),
		syntheticReflectionMemberPtr("type", "typeid", docId),
		syntheticReflectionMemberPtr("offset", "usz", docId),
		syntheticReflectionMemberPtr("size", "usz", docId),
		syntheticReflectionMemberPtr("alignment", "usz", docId),
	})
}

func syntheticReflectedParamType(docId string) *symbols.Struct {
	return syntheticReflectionStruct("ReflectedParam", docId, []*symbols.StructMember{
		syntheticReflectionMemberPtr("name", "String", docId),
		syntheticReflectionMemberPtr("type", "typeid", docId),
	})
}

func syntheticTypeIDReflectionType(docId string) *symbols.Struct {
	return syntheticReflectionStruct("typeid", docId, []*symbols.StructMember{
		syntheticReflectionMemberPtr("name", "String", docId),
		syntheticReflectionMemberPtr("qname", "String", docId),
		syntheticReflectionMemberPtr("cname", "String", docId),
		syntheticReflectionMemberPtr("kind", "TypeKind", docId),
		syntheticReflectionMemberPtr("inner", "typeid", docId),
		syntheticReflectionMemberPtr("len", "usz", docId),
		syntheticReflectionMemberPtr("size", "usz", docId),
		syntheticReflectionMemberPtr("alignment", "usz", docId),
	})
}

func syntheticReflectionStruct(name string, docId string, members []*symbols.StructMember) *symbols.Struct {
	strukt := symbols.NewStruct(name, []string{}, members, "", docId, symbols.NewRange(0, 0, 0, 0), symbols.NewRange(0, 0, 0, 0))
	strukt.BaseIndexable.HasSourceCode_ = false
	return &strukt
}

func syntheticReflectionMemberPtr(name string, typeName string, docId string) *symbols.StructMember {
	member := syntheticBuiltinMember(name, symbols.NewBaseTypeBuilder(typeName, "").Build(), "", docId)
	return &member
}

func reflectionModulePathText(modulePath []sourcecode.Word) string {
	parts := make([]string, 0, len(modulePath))
	for _, part := range modulePath {
		parts = append(parts, part.Text())
	}

	return strings.Join(parts, "::")
}

func reflectionAllRuntimeTypes(target typeReflectionTarget) bool {
	return target.kind != typeReflectionUnknown
}

func reflectionEnumLikeTypes(target typeReflectionTarget) bool {
	return target.kind == typeReflectionEnum || target.kind == typeReflectionConstDef
}

func reflectionEnumTypes(target typeReflectionTarget) bool {
	return target.kind == typeReflectionEnum
}

func reflectionStructTypes(target typeReflectionTarget) bool {
	return target.kind == typeReflectionStruct
}

func reflectionLenTypes(target typeReflectionTarget) bool {
	return target.kind == typeReflectionEnum || target.kind == typeReflectionConstDef || target.kind == typeReflectionUntypedList
}

func reflectionNumericTypes(target typeReflectionTarget) bool {
	return reflectionIntegerTypes(target) || reflectionFloatTypes(target)
}

func reflectionIntegerTypes(target typeReflectionTarget) bool {
	return target.kind == typeReflectionInteger
}

func reflectionFloatTypes(target typeReflectionTarget) bool {
	return target.kind == typeReflectionFloat
}

func reflectionMemberListTypes(target typeReflectionTarget) bool {
	return target.kind == typeReflectionStruct || target.kind == typeReflectionUnion || target.kind == typeReflectionEnum || target.kind == typeReflectionBitstruct
}

func reflectionInnerTypes(target typeReflectionTarget) bool {
	return slices.Contains([]typeReflectionKind{
		typeReflectionEnum,
		typeReflectionConstDef,
		typeReflectionBitstruct,
		typeReflectionTypedef,
		typeReflectionDistinct,
		typeReflectionAny,
		typeReflectionTypeID,
		typeReflectionUntypedList,
		typeReflectionFault,
	}, target.kind)
}

func reflectionUserDefinedTypes(target typeReflectionTarget) bool {
	return target.indexable != nil
}

func reflectionFunctionTypes(target typeReflectionTarget) bool {
	return target.kind == typeReflectionFunction
}

func reflectionParentTypes(target typeReflectionTarget) bool {
	return target.kind == typeReflectionConstDef || target.kind == typeReflectionStruct || target.kind == typeReflectionBitstruct || target.kind == typeReflectionTypedef || target.kind == typeReflectionDistinct
}

func reflectionTypeIDTypes(target typeReflectionTarget) bool {
	return target.kind != typeReflectionUnknown
}

func isC3IntegerType(name string) bool {
	return slices.Contains([]string{
		"char", "ichar", "short", "ushort", "int", "uint", "long", "ulong",
		"int128", "uint128", "isz", "usz", "sz", "iptr", "uptr",
	}, name)
}

func isC3FloatType(name string) bool {
	return slices.Contains([]string{"float16", "float", "double", "float128"}, name)
}

func isFunctionReflectionType(valueType symbols.Type) bool {
	typeName := strings.TrimSpace(valueType.GetName())
	return typeName == "fn" || strings.HasPrefix(typeName, "fn ")
}

func defIsFunctionReflectionType(definition *symbols.Def) bool {
	if definition.ResolvesToType() {
		return isFunctionReflectionType(*definition.ResolvedType())
	}

	resolvesTo := strings.TrimSpace(definition.GetResolvesTo())
	return resolvesTo == "fn" || strings.HasPrefix(resolvesTo, "fn ")
}
