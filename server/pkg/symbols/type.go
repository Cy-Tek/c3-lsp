package symbols

import (
	"fmt"
	"strings"

	"github.com/pherrymason/c3-lsp/pkg/option"
)

type Type struct {
	baseTypeLanguage bool // Is a base type of the language
	name             string
	pointer          int
	optional         bool
	genericArguments []Type // This type holds Generic arguments
	// TODO This should be a map to properly know which module generic parameter is refering to.
	module            string
	isGenericArgument bool // When true, this is a module generic argument.
	isCollection      bool
	collectionSize    option.Option[int]
}

func (t Type) GetName() string {
	return t.name
}

func (t Type) IsBaseTypeLanguage() bool {
	return t.baseTypeLanguage
}

func (t *Type) IsOptional() bool {
	return t.optional
}

func (t *Type) IsCollection() bool {
	return t.isCollection
}

func (t *Type) GetCollectionSize() option.Option[int] {
	return t.collectionSize
}

func (t *Type) GetPointerCount() int {
	return t.pointer
}

func (t Type) IsGenericArgument() bool {
	return t.isGenericArgument
}

func (t Type) HasGenericArguments() bool {
	return len(t.genericArguments) > 0
}

func (t Type) GetGenericArgument(index uint) Type {
	return t.genericArguments[index]
}

func (t Type) GetGenericArguments() []Type {
	return t.genericArguments
}

// WithAdditionalPointers returns a copy of t with extra pointer indirection.
//
// This is used when a syntactic context, such as a foreach `&item` binder,
// derives a reference to an existing semantic type without changing the
// underlying base type, module, generic arguments, or collection flags.
func (t Type) WithAdditionalPointers(count int) Type {
	t.pointer += count
	if t.pointer < 0 {
		t.pointer = 0
	}

	return t
}

// WithoutOptional returns a copy of t with the optional marker removed.
//
// C3 flow constructs such as `if (try value)` and escaping `if (catch value)`
// make an Optional behave as its underlying result type in a limited scope. The
// indexed declaration still stores the syntactic type, while request-time
// lookup uses this helper to present the effective type at the cursor.
func (t Type) WithoutOptional() Type {
	t.optional = false
	return t
}

// WithDerivedShapeFrom returns a copy of t with the pointer, optional, and
// collection modifiers from template layered onto it.
//
// Generic substitution uses this when replacing a module generic parameter such
// as `Type*` with a concrete argument such as `uint`: the concrete type supplies
// the base name and module, while the generic placeholder still contributes the
// pointer or collection shape present at the use site.
func (t Type) WithDerivedShapeFrom(template Type) Type {
	t.pointer += template.pointer
	if template.optional {
		t.optional = true
	}
	if template.isCollection {
		t.isCollection = true
		t.collectionSize = template.collectionSize
	}

	return t
}

// CollectionElementType returns the best-known item type produced when
// iterating over a value of type t.
//
// Generic containers use their first generic argument as the element type.
// Native collection syntax such as `uint[]` keeps the same base type while
// removing the collection marker. Pointer-like collection expressions keep their
// pointer shape because the pointed-to element type is already represented by
// the type itself in the current symbol model.
func (t Type) CollectionElementType() Type {
	if t.HasGenericArguments() {
		return t.GetGenericArgument(0)
	}

	if t.isCollection {
		t.isCollection = false
		t.collectionSize = option.None[int]()
	}

	return t
}

func (t Type) GetFullQualifiedName() string {
	if t.baseTypeLanguage {
		return t.name
	}

	return t.module + "::" + t.name
}

func (t *Type) GetModule() string {
	return t.module
}

func (t *Type) SetModule(module string) {
	t.module = module
}

func (t Type) UnsizedCollectionOf() Type {
	t.isCollection = true
	t.collectionSize = option.None[int]()
	return t
}

func (t *Type) IsPointer() bool {
	return t.pointer > 0
}

func (t Type) String() string {
	typeName := t.name
	if len(t.genericArguments) > 0 {
		genericNames := make([]string, 0, len(t.genericArguments))
		for _, generic := range t.genericArguments {
			genericNames = append(genericNames, generic.String())
		}
		typeName += "{" + strings.Join(genericNames, ", ") + "}"
	}

	pointerStr := strings.Repeat("*", t.pointer)
	optionalStr := ""
	if t.optional {
		optionalStr = "?"
	}

	collectionStr := ""
	if t.isCollection {
		collectionStr += "["
		if t.collectionSize.IsSome() {
			collectionStr += fmt.Sprintf("%d", t.collectionSize.Get())
		}
		collectionStr += "]"
	}

	return fmt.Sprintf("%s%s%s%s", typeName, pointerStr, collectionStr, optionalStr)
}

func NewTypeFromString(_type string, modulePath string) Type {
	baseType := strings.TrimSuffix(_type, "*")

	// Only consider '*'s at the end
	pointerCount := strings.Count(strings.TrimPrefix(_type, baseType), "*")

	return Type{
		name:    baseType,
		pointer: pointerCount,
		module:  modulePath,
	}
}

func NewType(baseTypeLanguage bool, baseType string, pointerCount int, isGenericArgument bool, isCollection bool, collectionSize option.Option[int], modulePath string) Type {
	return Type{
		baseTypeLanguage:  baseTypeLanguage,
		name:              baseType,
		pointer:           pointerCount,
		optional:          false,
		isGenericArgument: isGenericArgument,
		module:            modulePath,
		isCollection:      isCollection,
		collectionSize:    collectionSize,
	}
}

func NewOptionalType(baseTypeLanguage bool, baseType string, pointerCount int, isGenericArgument bool, isCollection bool, collectionSize option.Option[int], modulePath string) Type {
	return Type{
		baseTypeLanguage:  baseTypeLanguage,
		name:              baseType,
		pointer:           pointerCount,
		optional:          true,
		isGenericArgument: isGenericArgument,
		module:            modulePath,

		isCollection:   isCollection,
		collectionSize: collectionSize,
	}
}

func NewTypeWithGeneric(baseTypeLanguage bool, isOptional bool, baseType string, pointerCount int, genericArguments []Type, modulePath string) Type {
	return Type{
		baseTypeLanguage: baseTypeLanguage,
		name:             baseType,
		pointer:          pointerCount,
		optional:         isOptional,
		genericArguments: genericArguments,
		module:           modulePath,
	}
}

type TypeBuilder struct {
	type_ Type
}

func NewTypeBuilder(repr string, module string) *TypeBuilder {
	return &TypeBuilder{
		type_: NewTypeFromString(repr, module),
	}
}

func NewBaseTypeBuilder(repr string, module string) *TypeBuilder {
	return NewTypeBuilder(repr, module).IsBaseTypeLanguage()
}

func NewGenericTypeBuilder(repr string, module string) *TypeBuilder {
	return NewTypeBuilder(repr, module).IsGenericArgument()
}

func (b *TypeBuilder) IsBaseTypeLanguage() *TypeBuilder {
	b.type_.baseTypeLanguage = true
	return b
}

func (tb *TypeBuilder) IsOptional() *TypeBuilder {
	tb.type_.optional = true
	return tb
}

func (b *TypeBuilder) IsUnsizedCollection() *TypeBuilder {
	b.type_.isCollection = true
	b.type_.collectionSize = option.None[int]()
	return b
}

func (b *TypeBuilder) IsCollectionWithSize(size int) *TypeBuilder {
	b.type_.isCollection = true
	b.type_.collectionSize = option.Some(size)
	return b
}

func (b *TypeBuilder) IsGenericArgument() *TypeBuilder {
	b.type_.isGenericArgument = true
	return b
}

func (b *TypeBuilder) WithGenericArguments(types ...Type) *TypeBuilder {
	b.type_.genericArguments = append(b.type_.genericArguments, types...)
	return b
}

func (b *TypeBuilder) Build() Type {
	return b.type_
}
