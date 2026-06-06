package symbols_table

import (
	"testing"

	"github.com/pherrymason/c3-lsp/pkg/symbols"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func unitModulesWithModule(docId string, module *symbols.Module) UnitModules {
	unitModules := NewParsedModules(&docId)
	unitModules.RegisterModule(module)
	return unitModules
}

func TestModuleGraph_mergesModuleFragmentsByLogicalName(t *testing.T) {
	graph := NewModuleGraph()

	first := symbols.NewModuleBuilder("sdl3::display::raw", "display_id.c3").Build()
	first.AddDef(
		symbols.NewDefBuilder("DisplayID", "sdl3::display::raw", "display_id.c3").
			WithResolvesToType(symbols.NewTypeFromString("uint", "sdl3::display::raw")).
			Build(),
	)
	second := symbols.NewModuleBuilder("sdl3::display::raw", "display_mode.c3").Build()
	second.AddStruct(symbols.NewStructBuilder("DisplayMode", "sdl3::display::raw", "display_mode.c3").Build())

	graph.ReplaceDocument("display_id.c3", unitModulesWithModule("display_id.c3", first))
	graph.ReplaceDocument("display_mode.c3", unitModulesWithModule("display_mode.c3", second))

	node := graph.Get("sdl3::display::raw")
	require.NotNil(t, node)

	surface := node.Surface()
	assert.Contains(t, surface.Defs, "DisplayID")
	assert.Contains(t, surface.Structs, "DisplayMode")
	assert.Len(t, graph.Modules(), 1)
}

func TestModuleGraph_replacesDocumentFragments(t *testing.T) {
	graph := NewModuleGraph()

	initial := symbols.NewModuleBuilder("app", "app.c3").Build()
	initial.AddStruct(symbols.NewStructBuilder("OldName", "app", "app.c3").Build())
	graph.ReplaceDocument("app.c3", unitModulesWithModule("app.c3", initial))

	updated := symbols.NewModuleBuilder("app", "app.c3").Build()
	updated.AddStruct(symbols.NewStructBuilder("NewName", "app", "app.c3").Build())
	graph.ReplaceDocument("app.c3", unitModulesWithModule("app.c3", updated))

	surface := graph.Get("app").Surface()
	assert.NotContains(t, surface.Structs, "OldName")
	assert.Contains(t, surface.Structs, "NewName")
}

func TestModuleGraph_deleteAndRenameDocumentFragments(t *testing.T) {
	graph := NewModuleGraph()

	module := symbols.NewModuleBuilder("app", "app.c3").Build()
	module.AddStruct(symbols.NewStructBuilder("Thing", "app", "app.c3").Build())
	graph.ReplaceDocument("app.c3", unitModulesWithModule("app.c3", module))

	graph.RenameDocument("app.c3", "renamed.c3")

	renamedSurface := graph.Get("app").Surface()
	require.Contains(t, renamedSurface.Structs, "Thing")
	assert.Equal(t, "renamed.c3", renamedSurface.Structs["Thing"].GetDocumentURI())

	graph.DeleteDocument("renamed.c3")

	assert.Nil(t, graph.Get("app"))
}

func TestModuleGraph_collapsesDuplicateTypeLikeDeclarations(t *testing.T) {
	graph := NewModuleGraph()

	first := symbols.NewModuleBuilder("app", "first.c3").Build()
	first.AddDef(symbols.NewDefBuilder("DisplayID", "app", "first.c3").Build())
	second := symbols.NewModuleBuilder("app", "second.c3").Build()
	second.AddDef(symbols.NewDefBuilder("DisplayID", "app", "second.c3").Build())

	graph.ReplaceDocument("first.c3", unitModulesWithModule("first.c3", first))
	graph.ReplaceDocument("second.c3", unitModulesWithModule("second.c3", second))

	surface := graph.Get("app").Surface()
	assert.Len(t, surface.Defs, 1)
	assert.Contains(t, surface.Defs, "DisplayID")
}

func TestModuleGraph_keepsDistinctFunctionSignatures(t *testing.T) {
	graph := NewModuleGraph()

	first := symbols.NewModuleBuilder("app", "first.c3").Build()
	first.AddFunction(
		symbols.NewFunctionBuilder("draw", symbols.NewTypeFromString("void", "app"), "app", "first.c3").
			WithArgument(symbols.NewVariableBuilder("x", symbols.NewTypeFromString("int", "app"), "app", "first.c3").Build()).
			Build(),
	)
	second := symbols.NewModuleBuilder("app", "second.c3").Build()
	second.AddFunction(
		symbols.NewFunctionBuilder("draw", symbols.NewTypeFromString("void", "app"), "app", "second.c3").
			WithArgument(symbols.NewVariableBuilder("name", symbols.NewTypeFromString("String", "app"), "app", "second.c3").Build()).
			Build(),
	)

	graph.ReplaceDocument("first.c3", unitModulesWithModule("first.c3", first))
	graph.ReplaceDocument("second.c3", unitModulesWithModule("second.c3", second))

	assert.Len(t, graph.Get("app").Surface().ChildrenFunctions, 2)
}
