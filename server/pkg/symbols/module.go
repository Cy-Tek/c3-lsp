package symbols

import (
	"strings"
	"unicode"

	"github.com/pherrymason/c3-lsp/pkg/option"
	protocol "github.com/tliron/glsp/protocol_3_16"
)

type Module struct {
	Variables map[string]*Variable
	Enums     map[string]*Enum
	// ConstDefs stores C3 constdef declarations by name for direct lookup while
	// the embedded child index keeps their constants visible to generic symbol
	// traversal.
	ConstDefs         map[string]*ConstDef
	Faults            []*Fault
	Structs           map[string]*Struct
	Bitstructs        map[string]*Bitstruct
	Defs              map[string]*Def
	Distincts         map[string]*Distinct
	ChildrenFunctions []*Function
	Interfaces        map[string]*Interface
	// Imports preserves the legacy import surface as plain module paths. Search
	// traversal and older AST conversions still use this list while newer
	// visibility checks read ImportDeclarations for import-site attributes.
	Imports []string
	// ImportDeclarations stores the parsed import declarations for this module,
	// including attributes such as @public and @norecurse. The path list and the
	// structured list must stay in the same semantic surface: every declaration
	// here also appears in Imports for compatibility with existing traversal.
	ImportDeclarations []ImportDeclaration
	GenericParameters  map[string]*GenericParameter

	BaseIndexable
}

// ImportDeclaration describes one imported module path together with the
// attributes attached to its import declaration.
//
// C3 allows an import to override normal visibility rules, for example
// `import other @public;` makes @private declarations from `other` visible from
// the importing module. @local remains declaration-fragment-only and is not
// affected by import attributes.
type ImportDeclaration struct {
	// Path is the fully parsed module path written in the import declaration.
	Path string `json:"path"`
	// Attributes stores source attributes such as @public and @norecurse in
	// source order. The resolver treats @public as a private-visibility override
	// and preserves @norecurse for future import traversal behavior.
	Attributes []string `json:"attributes,omitempty"`
}

// HasAttribute reports whether the import declaration includes attr.
func (i ImportDeclaration) HasAttribute(attr string) bool {
	for _, attribute := range i.Attributes {
		if attribute == attr {
			return true
		}
	}

	return false
}

// IsPublic reports whether this import widens access to @private declarations
// from the imported module in the importing context.
func (i ImportDeclaration) IsPublic() bool {
	return i.HasAttribute("@public")
}

func NewModule(name string, docId string, idRange Range, docRange Range) *Module {
	module := &Module{
		Variables:          make(map[string]*Variable),
		Enums:              make(map[string]*Enum),
		ConstDefs:          make(map[string]*ConstDef),
		Faults:             []*Fault{},
		Structs:            make(map[string]*Struct),
		Bitstructs:         make(map[string]*Bitstruct),
		Defs:               make(map[string]*Def),
		Distincts:          make(map[string]*Distinct),
		ChildrenFunctions:  []*Function{},
		Interfaces:         make(map[string]*Interface),
		Imports:            []string{},
		ImportDeclarations: []ImportDeclaration{},

		BaseIndexable: NewBaseIndexable(
			name,
			name,
			docId,
			idRange,
			docRange,
			protocol.CompletionItemKindModule,
		),
	}
	module.SetModuleDeclarationID(NewModuleDeclarationID(docId, name, docRange.Start))

	return module
}

func (m *Module) AddVariable(variable *Variable) *Module {
	m.inheritModuleDeclarationID(variable)
	m.inheritModuleVisibility(variable)
	m.Variables[variable.Name] = variable
	m.Insert(variable)

	return m
}

func (m *Module) AddVariables(variables []*Variable) {
	for _, variable := range variables {
		m.inheritModuleDeclarationID(variable)
		m.inheritModuleVisibility(variable)
		m.Variables[variable.Name] = variable
		m.Insert(variable)
	}
}

func (m *Module) AddEnum(enum *Enum) *Module {
	m.inheritModuleDeclarationID(enum)
	m.inheritModuleVisibility(enum)
	for _, enumerator := range enum.GetEnumerators() {
		m.inheritModuleDeclarationID(enumerator)
	}
	for _, associated := range enum.GetAssociatedValues() {
		m.inheritModuleDeclarationID(&associated)
	}
	m.Enums[enum.Name] = enum
	m.Insert(enum)

	return m
}

// AddConstDef registers constDef as a module-level C3 constdef declaration.
//
// The symbol is stored by name for direct lookup and inserted into the module's
// child index so completion, hover, and definition search see the declaration
// and can traverse into its constants.
func (m *Module) AddConstDef(constDef *ConstDef) *Module {
	m.inheritModuleDeclarationID(constDef)
	m.inheritModuleVisibility(constDef)
	for _, constant := range constDef.GetConstants() {
		m.inheritModuleDeclarationID(constant)
	}
	m.ConstDefs[constDef.Name] = constDef
	m.Insert(constDef)

	return m
}

func (m *Module) AddFault(fault *Fault) *Module {
	//TODO: @0.7.7 Fault does not have a name anymore, but as a workaround all defined faults have name ""
	if fault.baseType != "" {
		panic("In C3 0.7.X faultdef do not have a name")
	}
	m.inheritModuleDeclarationID(fault)
	m.inheritModuleVisibility(fault)
	for _, constant := range fault.GetConstants() {
		m.inheritModuleDeclarationID(constant)
	}
	m.Faults = append(m.Faults, fault)
	m.Insert(fault)

	return m
}

func (m *Module) AddFunction(fun *Function) *Module {
	m.inheritModuleDeclarationID(fun)
	m.inheritModuleVisibility(fun)
	for _, variable := range fun.Variables {
		m.inheritModuleDeclarationID(variable)
	}
	m.ChildrenFunctions = append(m.ChildrenFunctions, fun)
	m.InsertNestedScope(fun)

	return m
}

func (m *Module) AddInterface(_interface *Interface) *Module {
	m.inheritModuleDeclarationID(_interface)
	m.inheritModuleVisibility(_interface)
	m.Interfaces[_interface.Name] = _interface
	m.Insert(_interface)

	return m
}

func (m *Module) AddStruct(s *Struct) *Module {
	m.inheritModuleDeclarationID(s)
	m.inheritModuleVisibility(s)
	for _, member := range s.GetMembers() {
		m.inheritModuleDeclarationID(member)
	}
	m.Structs[s.Name] = s
	m.Insert(s)

	return m
}

func (m *Module) AddBitstruct(b *Bitstruct) *Module {
	m.inheritModuleDeclarationID(b)
	m.inheritModuleVisibility(b)
	for _, member := range b.Members() {
		m.inheritModuleDeclarationID(member)
	}
	m.Bitstructs[b.Name] = b
	m.Insert(b)

	return m
}

func (m *Module) AddDef(def *Def) *Module {
	m.inheritModuleDeclarationID(def)
	m.inheritModuleVisibility(def)
	m.Defs[def.GetName()] = def
	m.Insert(def)

	return m
}

func (m *Module) AddDistinct(distinct *Distinct) *Module {
	m.inheritModuleDeclarationID(distinct)
	m.inheritModuleVisibility(distinct)
	m.Distincts[distinct.GetName()] = distinct
	m.Insert(distinct)

	return m
}

func (m *Module) AddImports(imports []string) {
	declarations := make([]ImportDeclaration, 0, len(imports))
	for _, imported := range imports {
		declarations = append(declarations, ImportDeclaration{Path: imported})
	}
	m.AddImportDeclarations(declarations)
}

// AddImportDeclarations appends structured import declarations while preserving
// the legacy plain-path import list used by existing traversal code.
func (m *Module) AddImportDeclarations(imports []ImportDeclaration) {
	for _, imported := range imports {
		if imported.Path == "" {
			continue
		}
		m.Imports = append(m.Imports, imported.Path)
		m.ImportDeclarations = append(m.ImportDeclarations, imported)
	}
}

// ImportExposesPrivateFrom reports whether this module imports targetModule
// with @public, which allows @private declarations from that target module to
// be visible from this module's context.
func (m *Module) ImportExposesPrivateFrom(targetModule ModulePath) bool {
	if m == nil || targetModule.IsEmpty() {
		return false
	}

	for _, imported := range m.ImportDeclarations {
		if !imported.IsPublic() {
			continue
		}
		importPath := NewModulePathFromString(imported.Path)
		if targetModule.IsImplicitlyImported(importPath) {
			return true
		}
	}

	return false
}

func (m *Module) ChangeModule(module string) {
	m.Name = module
	m.Module = NewModulePathFromString(module)
	m.ModuleString = module
}

func (m *Module) SetStartPosition(position Position) {
	m.DocRange.Start = position
}

func (m *Module) SetEndPosition(position Position) {
	m.DocRange.End = position
}

func (m *Module) SetGenericParameters(generics map[string]*GenericParameter) *Module {
	m.GenericParameters = generics
	for _, gn := range generics {
		gn.SetModuleDeclarationID(m.GetModuleDeclarationID())
		m.Insert(gn)
	}

	return m
}

func (m *Module) inheritModuleDeclarationID(symbol Indexable) {
	if symbol.GetModuleDeclarationID() != "" {
		return
	}

	if setter, ok := symbol.(interface{ SetModuleDeclarationID(string) }); ok {
		setter.SetModuleDeclarationID(m.GetModuleDeclarationID())
	}
}

// attributedIndexable is the shared visibility-attribute surface implemented by
// symbols that embed BaseIndexable. Module-level visibility inheritance uses it
// without widening the public Indexable interface.
type attributedIndexable interface {
	GetAttributes() []string
	SetAttributes([]string)
}

// inheritModuleVisibility applies `module name @private;` and
// `module name @local;` defaults to top-level declarations that do not carry an
// explicit visibility attribute. A child declaration marked `@public`,
// `@private`, or `@local` is treated as an override and is left unchanged.
func (m *Module) inheritModuleVisibility(symbol Indexable) {
	defaultVisibility := inheritedModuleVisibility(m.GetAttributes())
	if defaultVisibility == "" {
		return
	}

	attributed, ok := symbol.(attributedIndexable)
	if !ok {
		return
	}
	if hasExplicitVisibility(attributed.GetAttributes()) {
		return
	}

	attributes := append([]string{}, attributed.GetAttributes()...)
	attributes = append(attributes, defaultVisibility)
	attributed.SetAttributes(attributes)
}

// inheritedModuleVisibility returns the visibility modifier a module should
// pass to declarations that have no explicit visibility override.
func inheritedModuleVisibility(attributes []string) string {
	for _, attr := range attributes {
		switch attr {
		case "@local":
			return attr
		case "@private":
			return attr
		}
	}

	return ""
}

// hasExplicitVisibility reports whether a declaration already states its own
// visibility. `@public` exists here as an override even though public is the
// default when no module visibility is inherited.
func hasExplicitVisibility(attributes []string) bool {
	for _, attr := range attributes {
		switch attr {
		case "@public", "@private", "@local":
			return true
		}
	}

	return false
}

// SetModuleDeclarationID retags the module fragment and all symbols directly
// owned by it with the same parsed module-declaration identity.
func (m *Module) SetModuleDeclarationID(moduleDeclarationID string) {
	m.BaseIndexable.SetModuleDeclarationID(moduleDeclarationID)
	for _, variable := range m.Variables {
		variable.SetModuleDeclarationID(moduleDeclarationID)
	}
	for _, enum := range m.Enums {
		enum.SetModuleDeclarationID(moduleDeclarationID)
		for _, enumerator := range enum.GetEnumerators() {
			enumerator.SetModuleDeclarationID(moduleDeclarationID)
		}
		for _, associated := range enum.GetAssociatedValues() {
			associated.SetModuleDeclarationID(moduleDeclarationID)
		}
	}
	for _, constDef := range m.ConstDefs {
		constDef.SetModuleDeclarationID(moduleDeclarationID)
		for _, constant := range constDef.GetConstants() {
			constant.SetModuleDeclarationID(moduleDeclarationID)
		}
	}
	for _, fault := range m.Faults {
		fault.SetModuleDeclarationID(moduleDeclarationID)
		for _, constant := range fault.GetConstants() {
			constant.SetModuleDeclarationID(moduleDeclarationID)
		}
	}
	for _, strukt := range m.Structs {
		strukt.SetModuleDeclarationID(moduleDeclarationID)
		for _, member := range strukt.GetMembers() {
			member.SetModuleDeclarationID(moduleDeclarationID)
		}
	}
	for _, bitstruct := range m.Bitstructs {
		bitstruct.SetModuleDeclarationID(moduleDeclarationID)
		for _, member := range bitstruct.Members() {
			member.SetModuleDeclarationID(moduleDeclarationID)
		}
	}
	for _, def := range m.Defs {
		def.SetModuleDeclarationID(moduleDeclarationID)
	}
	for _, distinct := range m.Distincts {
		distinct.SetModuleDeclarationID(moduleDeclarationID)
	}
	for _, interf := range m.Interfaces {
		interf.SetModuleDeclarationID(moduleDeclarationID)
	}
	for _, function := range m.ChildrenFunctions {
		function.SetModuleDeclarationID(moduleDeclarationID)
		for _, variable := range function.Variables {
			variable.SetModuleDeclarationID(moduleDeclarationID)
		}
	}
	for _, generic := range m.GenericParameters {
		generic.SetModuleDeclarationID(moduleDeclarationID)
	}
}

func (m *Module) GetHoverInfo() string {
	return m.Name
}

func (m *Module) GetCompletionDetail() string {
	return "Module"
}

func (m *Module) GetChildrenFunctionByName(name string) option.Option[*Function] {
	for _, fun := range m.ChildrenFunctions {
		if fun.GetFullName() == name {
			return option.Some(fun)
		}
	}

	return option.None[*Function]()
}

type ModulePath struct {
	tokens []string
}

func NewModulePath(path []string) ModulePath {
	return ModulePath{
		tokens: path,
	}
}

func NewModulePathFromString(module string) ModulePath {
	var modules []string
	if len(module) > 0 {
		modules = strings.Split(module, "::")
	}

	return NewModulePath(modules)
}

func (mp *ModulePath) AddPath(path string) {
	newSlice := []string{path}
	mp.tokens = append(newSlice, mp.tokens...)
}

func (mp ModulePath) GetName() string {
	return concatPaths(mp.tokens, "::")
}

func (mp ModulePath) IsEmpty() bool {
	return len(mp.tokens) == 0
}

func (mp ModulePath) IsSubModuleOf(parentModule ModulePath) bool {
	if len(mp.tokens) < len(parentModule.tokens) {
		return false
	}

	isChild := true
	for i, pm := range parentModule.tokens {
		if i > len(mp.tokens) {
			break
		}

		if mp.tokens[i] != pm {
			isChild = false
			break
		}
	}

	return isChild
}

func (mp ModulePath) IsImplicitlyImported(otherModule ModulePath) bool {
	if mp.GetName() == otherModule.GetName() {
		return true
	}

	isSubModuleOf := mp.IsSubModuleOf(otherModule)
	isParentOf := otherModule.IsSubModuleOf(mp)

	return isSubModuleOf || isParentOf
}

func concatPaths(slice []string, delimiter string) string {
	result := ""

	for i, str := range slice {
		if i > 0 {
			result += delimiter
		}
		result += str
	}
	return result
}

func NormalizeModuleName(input string) string {
	const maxLength = 31
	var modifiedName []rune

	input = strings.TrimSuffix(input, ".c3")

	// Iterar sobre cada caracter del string de entrada
	for _, char := range input {
		// Verificar si el caracter es alfanumérico y minúscula
		if unicode.IsLetter(char) || unicode.IsNumber(char) {
			if unicode.IsLower(char) {
				// Si es alfanumérico y minúscula, añadirlo al nombre modificado
				modifiedName = append(modifiedName, char)
			} else {
				// Si es alfanumérico pero no es minúscula, convertirlo a minúscula y añadirlo al nombre modificado
				modifiedName = append(modifiedName, unicode.ToLower(char))
			}
		} else {
			// Si no es alfanumérico, reemplazarlo por '_'
			modifiedName = append(modifiedName, '_')
		}

		// Verificar si la longitud del nombre modificado excede el máximo permitido
		if len(modifiedName) >= maxLength {
			break
		}
	}

	// Devolver el nombre modificado como un string
	return string(modifiedName)
}
