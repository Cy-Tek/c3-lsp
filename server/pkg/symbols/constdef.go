package symbols

import (
	"encoding/json"
	"fmt"

	protocol "github.com/tliron/glsp/protocol_3_16"
)

// ConstDef represents a C3 constdef declaration.
//
// C3 0.8 uses constdef for enum-like constant sets with explicit values and
// gaps. The LSP keeps constdefs separate from Enum because their language
// semantics differ, but exposes the declaration and its constants through the
// same Indexable child model used by completion, hover, and definition lookup.
type ConstDef struct {
	// baseType preserves the optional backing type from `constdef Name : Type`.
	baseType string
	// constants stores the source-ordered members so completion and definition
	// lookup can expose each constdef entry independently from the declaration.
	constants []*ConstDefConstant
	BaseIndexable
}

// constDefJSON is the stable cache representation for ConstDef. The runtime
// fields stay unexported so callers must use the accessor methods, but stdlib
// cache files still need to preserve the backing type and source-ordered
// constants.
type constDefJSON struct {
	BaseIndexable
	BaseType  string              `json:"baseType,omitempty"`
	Constants []*ConstDefConstant `json:"constants,omitempty"`
}

// MarshalJSON preserves constdef internals that are intentionally unexported in
// the runtime type, especially the member constants used by dot completion.
func (c ConstDef) MarshalJSON() ([]byte, error) {
	return json.Marshal(constDefJSON{
		BaseIndexable: c.BaseIndexable,
		BaseType:      c.baseType,
		Constants:     c.constants,
	})
}

// UnmarshalJSON restores the cached constdef declaration and rebuilds its child
// list from the serialized constants.
func (c *ConstDef) UnmarshalJSON(data []byte) error {
	var cached constDefJSON
	if err := json.Unmarshal(data, &cached); err != nil {
		return err
	}

	c.BaseIndexable = cached.BaseIndexable
	c.baseType = cached.BaseType
	c.AddConstants(cached.Constants)

	return nil
}

// NewConstDef creates a module-level constdef symbol.
//
// The declaration itself is surfaced as an enum-like completion item because
// clients have no dedicated constdef kind. Constants are attached separately
// through AddConstants so each member remains addressable at its own source
// range.
func NewConstDef(name string, baseType string, constants []*ConstDefConstant, module string, docId string, idRange Range, docRange Range) ConstDef {
	constdef := ConstDef{
		baseType:  baseType,
		constants: constants,
		BaseIndexable: NewBaseIndexable(
			name,
			module,
			docId,
			idRange,
			docRange,
			protocol.CompletionItemKindEnum,
		),
	}

	constdef.AddConstants(constants)

	return constdef
}

// GetType returns the optional constdef backing type text.
func (c ConstDef) GetType() string {
	return c.baseType
}

// AddConstants replaces the constdef constants and inserts them as children.
func (c *ConstDef) AddConstants(constants []*ConstDefConstant) {
	c.constants = constants
	c.Children_ = []Indexable{}
	for _, constant := range constants {
		c.Insert(constant)
	}
}

// HasConstant reports whether identifier names one of the constdef constants.
func (c ConstDef) HasConstant(identifier string) bool {
	for _, constant := range c.constants {
		if constant.Name == identifier {
			return true
		}
	}

	return false
}

// GetConstant returns the named constdef constant or panics if it is absent.
func (c ConstDef) GetConstant(identifier string) *ConstDefConstant {
	for _, constant := range c.constants {
		if constant.Name == identifier {
			return constant
		}
	}

	panic(fmt.Sprint(identifier, " constdef constant not found"))
}

// GetConstants returns the constdef constants in source order.
func (c ConstDef) GetConstants() []*ConstDefConstant {
	return c.constants
}

// GetHoverInfo returns the text shown when hovering the constdef declaration.
func (c ConstDef) GetHoverInfo() string {
	return c.Name
}

// GetCompletionDetail returns the completion detail for constdef declarations.
func (c ConstDef) GetCompletionDetail() string {
	return "ConstDef"
}

// ConstDefConstant represents one named member inside a constdef declaration.
//
// The Value field preserves the optional source expression after `=` so future
// hover or diagnostics work can display or reason about explicit values without
// re-reading the CST.
type ConstDefConstant struct {
	// constDefName stores the owning declaration name without the module prefix.
	constDefName string
	// Value preserves the optional source expression after `=` for future hover,
	// diagnostics, and semantic-resolution work.
	Value string
	BaseIndexable
}

// constDefConstantJSON is the stable cache representation for one constdef
// member. It preserves the owning constdef name so cached constants can still
// resolve their parent declaration and fully qualified name.
type constDefConstantJSON struct {
	BaseIndexable
	ConstDefName string `json:"constDefName,omitempty"`
	Value        string `json:"value,omitempty"`
}

// MarshalJSON preserves the unexported owner name used by parent lookup.
func (c ConstDefConstant) MarshalJSON() ([]byte, error) {
	return json.Marshal(constDefConstantJSON{
		BaseIndexable: c.BaseIndexable,
		ConstDefName:  c.constDefName,
		Value:         c.Value,
	})
}

// UnmarshalJSON restores a cached constdef member.
func (c *ConstDefConstant) UnmarshalJSON(data []byte) error {
	var cached constDefConstantJSON
	if err := json.Unmarshal(data, &cached); err != nil {
		return err
	}

	c.BaseIndexable = cached.BaseIndexable
	c.constDefName = cached.ConstDefName
	c.Value = cached.Value

	return nil
}

// GetConstDefName returns the declaration that owns this constant.
func (c *ConstDefConstant) GetConstDefName() string {
	return c.constDefName
}

// GetConstDefFQN returns the fully-qualified constdef declaration name.
func (c *ConstDefConstant) GetConstDefFQN() string {
	return fmt.Sprintf("%s::%s", c.GetModule().GetName(), c.GetConstDefName())
}

// GetHoverInfo returns the text shown when hovering the constdef constant.
func (c ConstDefConstant) GetHoverInfo() string {
	return c.Name
}

// GetCompletionDetail returns the completion detail for constdef constants.
func (c ConstDefConstant) GetCompletionDetail() string {
	return "ConstDef Constant"
}

// NewConstDefConstant creates an addressable constant member for a constdef.
func NewConstDefConstant(name string, value string, constDefName string, module string, docId string, idRange Range, docRange Range) *ConstDefConstant {
	return &ConstDefConstant{
		constDefName: constDefName,
		Value:        value,
		BaseIndexable: NewBaseIndexable(
			name,
			module,
			docId,
			idRange,
			docRange,
			protocol.CompletionItemKindEnumMember,
		),
	}
}
