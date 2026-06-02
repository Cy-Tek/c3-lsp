package symbols

import (
	"encoding/json"

	"github.com/pherrymason/c3-lsp/pkg/option"
)

// typeCacheJSON preserves Type's private semantic fields in the stdlib cache.
// The cache stores parsed symbols as JSON, so any unexported fields that drive
// type resolution must be copied into an exported transport shape explicitly.
type typeCacheJSON struct {
	BaseTypeLanguage  bool               `json:"baseTypeLanguage"`
	Name              string             `json:"name"`
	Pointer           int                `json:"pointer"`
	Optional          bool               `json:"optional"`
	GenericArguments  []Type             `json:"genericArguments"`
	Module            string             `json:"module"`
	IsGenericArgument bool               `json:"isGenericArgument"`
	IsCollection      bool               `json:"isCollection"`
	CollectionSize    option.Option[int] `json:"collectionSize"`
}

func (t Type) MarshalJSON() ([]byte, error) {
	return json.Marshal(typeCacheJSON{
		BaseTypeLanguage:  t.baseTypeLanguage,
		Name:              t.name,
		Pointer:           t.pointer,
		Optional:          t.optional,
		GenericArguments:  t.genericArguments,
		Module:            t.module,
		IsGenericArgument: t.isGenericArgument,
		IsCollection:      t.isCollection,
		CollectionSize:    t.collectionSize,
	})
}

func (t *Type) UnmarshalJSON(data []byte) error {
	var cache typeCacheJSON
	if err := json.Unmarshal(data, &cache); err != nil {
		return err
	}

	*t = Type{
		baseTypeLanguage:  cache.BaseTypeLanguage,
		name:              cache.Name,
		pointer:           cache.Pointer,
		optional:          cache.Optional,
		genericArguments:  cache.GenericArguments,
		module:            cache.Module,
		isGenericArgument: cache.IsGenericArgument,
		isCollection:      cache.IsCollection,
		collectionSize:    cache.CollectionSize,
	}
	return nil
}

type functionCacheJSON struct {
	FType          FunctionType         `json:"functionType"`
	ReturnType     Type                 `json:"returnType"`
	ArgumentIds    []string             `json:"argumentIds"`
	TypeIdentifier string               `json:"typeIdentifier"`
	Variables      map[string]*Variable `json:"variables"`
	BaseIndexable  BaseIndexable        `json:"baseIndexable"`
}

func (f Function) MarshalJSON() ([]byte, error) {
	return json.Marshal(functionCacheJSON{
		FType:          f.fType,
		ReturnType:     f.returnType,
		ArgumentIds:    f.argumentIds,
		TypeIdentifier: f.typeIdentifier,
		Variables:      f.Variables,
		BaseIndexable:  f.BaseIndexable,
	})
}

func (f *Function) UnmarshalJSON(data []byte) error {
	var cache functionCacheJSON
	if err := json.Unmarshal(data, &cache); err != nil {
		return err
	}

	f.fType = cache.FType
	f.returnType = cache.ReturnType
	f.argumentIds = cache.ArgumentIds
	f.typeIdentifier = cache.TypeIdentifier
	f.Variables = cache.Variables
	if f.Variables == nil {
		f.Variables = make(map[string]*Variable)
	}
	f.BaseIndexable = cache.BaseIndexable
	return nil
}

type structMemberCacheJSON struct {
	BaseType             Type                   `json:"baseType"`
	BitRange             option.Option[[2]uint] `json:"bitRange"`
	InlinePendingResolve bool                   `json:"inlinePendingResolve"`
	ExpandedInline       bool                   `json:"expandedInline"`
	IsStruct             bool                   `json:"isStruct"`
	SubStruct            option.Option[*Struct] `json:"subStruct"`
	BaseIndexable        BaseIndexable          `json:"baseIndexable"`
}

func (m StructMember) MarshalJSON() ([]byte, error) {
	return json.Marshal(structMemberCacheJSON{
		BaseType:             m.baseType,
		BitRange:             m.bitRange,
		InlinePendingResolve: m.inlinePendingResolve,
		ExpandedInline:       m.expandedInline,
		IsStruct:             m.isStruct,
		SubStruct:            m.subStruct,
		BaseIndexable:        m.BaseIndexable,
	})
}

func (m *StructMember) UnmarshalJSON(data []byte) error {
	var cache structMemberCacheJSON
	if err := json.Unmarshal(data, &cache); err != nil {
		return err
	}

	m.baseType = cache.BaseType
	m.bitRange = cache.BitRange
	m.inlinePendingResolve = cache.InlinePendingResolve
	m.expandedInline = cache.ExpandedInline
	m.isStruct = cache.IsStruct
	m.subStruct = cache.SubStruct
	m.BaseIndexable = cache.BaseIndexable
	return nil
}

type defCacheJSON struct {
	ResolvesTo     string               `json:"resolvesTo"`
	ResolvesToType option.Option[*Type] `json:"resolvesToType"`
	BaseIndexable  BaseIndexable        `json:"baseIndexable"`
}

func (d Def) MarshalJSON() ([]byte, error) {
	return json.Marshal(defCacheJSON{
		ResolvesTo:     d.resolvesTo,
		ResolvesToType: d.resolvesToType,
		BaseIndexable:  d.BaseIndexable,
	})
}

func (d *Def) UnmarshalJSON(data []byte) error {
	var cache defCacheJSON
	if err := json.Unmarshal(data, &cache); err != nil {
		return err
	}

	d.resolvesTo = cache.ResolvesTo
	d.resolvesToType = cache.ResolvesToType
	d.BaseIndexable = cache.BaseIndexable
	return nil
}

type distinctCacheJSON struct {
	BaseType      *Type         `json:"baseType"`
	Inline        bool          `json:"inline"`
	BaseIndexable BaseIndexable `json:"baseIndexable"`
}

func (d Distinct) MarshalJSON() ([]byte, error) {
	return json.Marshal(distinctCacheJSON{
		BaseType:      d.baseType,
		Inline:        d.inline,
		BaseIndexable: d.BaseIndexable,
	})
}

func (d *Distinct) UnmarshalJSON(data []byte) error {
	var cache distinctCacheJSON
	if err := json.Unmarshal(data, &cache); err != nil {
		return err
	}

	d.baseType = cache.BaseType
	d.inline = cache.Inline
	d.BaseIndexable = cache.BaseIndexable
	return nil
}
