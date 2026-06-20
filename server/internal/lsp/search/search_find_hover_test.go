package search

import (
	"strings"
	"testing"

	"github.com/pherrymason/c3-lsp/pkg/option"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	protocol "github.com/tliron/glsp/protocol_3_16"
)

func TestProjectState_FindHoverInformation(t *testing.T) {
	state := NewTestState()
	state.registerDoc(
		"x",
		`int value = 1;
		fn void main() {
			char value = 3;
		}
	`)

	params := protocol.HoverParams{
		TextDocumentPositionParams: protocol.TextDocumentPositionParams{
			TextDocument: protocol.TextDocumentIdentifier{URI: "x"},
			Position: protocol.Position{
				Line:      2,
				Character: 9,
			},
		},
		WorkDoneProgressParams: protocol.WorkDoneProgressParams{},
	}

	search := NewSearchWithoutLog()
	hover := search.FindHoverInformation("x", &params, &state.state)

	expectedHover := option.Some(protocol.Hover{
		Contents: protocol.MarkupContent{
			Kind:  protocol.MarkupKindMarkdown,
			Value: "char value",
		},
	})
	assert.Equal(t, expectedHover, hover)
}

func TestProjectState_FindHoverInformation_foreach_item_from_generic_typedef(t *testing.T) {
	state := NewTestState()
	state.registerDoc(
		"list.c3",
		`module std::collections::list <Type>;

struct List
{
	Type* entries;
}`,
	)
	source, position := parseBodyWithCursor(`module app;
import std::collections::list;

typedef ColorBuffer = List{uint};

fn void ColorBuffer.clear_color(&self, uint color) {
	foreach (&pixel : self.entries) {
		*pi|||xel = color;
	}
}`)
	state.registerDoc("app.c3", source)

	params := protocol.HoverParams{
		TextDocumentPositionParams: protocol.TextDocumentPositionParams{
			TextDocument: protocol.TextDocumentIdentifier{URI: "app.c3"},
			Position:     position.ToLSPPosition(),
		},
	}

	search := NewSearchWithoutLog()
	hover := search.FindHoverInformation("app.c3", &params, &state.state)

	expectedHover := option.Some(protocol.Hover{
		Contents: protocol.MarkupContent{
			Kind:  protocol.MarkupKindMarkdown,
			Value: "uint* pixel",
		},
	})
	assert.Equal(t, expectedHover, hover)
}

func TestProjectState_FindHoverInformation_includes_documentation_for_fields_and_globals(t *testing.T) {
	state := NewTestState()
	source, fieldPosition := parseBodyWithCursor(`module app;

<*
Tracks the registry shared by systems.
*>
int registry_count;

struct Registry {
	<*
	List of component pools.
	*>
	InterfaceList{IPool} component_|||pools;
}

fn void inspect(Registry* registry)
{
	registry_count;
	registry.component_pools;
}`)
	state.registerDoc("app.c3", source)

	search := NewSearchWithoutLog()
	fieldHover := search.FindHoverInformation("app.c3", &protocol.HoverParams{
		TextDocumentPositionParams: protocol.TextDocumentPositionParams{
			TextDocument: protocol.TextDocumentIdentifier{URI: "app.c3"},
			Position:     fieldPosition.ToLSPPosition(),
		},
	}, &state.state)

	require.True(t, fieldHover.IsSome())
	fieldContents, ok := fieldHover.Get().Contents.(protocol.MarkupContent)
	require.True(t, ok)
	assert.Equal(t, "InterfaceList{IPool} component_pools\n\n### Documentation\n\nList of component pools.", fieldContents.Value)

	_, globalPosition := parseBodyWithCursor(strings.Replace(source, "registry_count;", "registry_|||count;", 1))
	globalHover := search.FindHoverInformation("app.c3", &protocol.HoverParams{
		TextDocumentPositionParams: protocol.TextDocumentPositionParams{
			TextDocument: protocol.TextDocumentIdentifier{URI: "app.c3"},
			Position:     globalPosition.ToLSPPosition(),
		},
	}, &state.state)

	require.True(t, globalHover.IsSome())
	globalContents, ok := globalHover.Get().Contents.(protocol.MarkupContent)
	require.True(t, ok)
	assert.Equal(t, "int registry_count\n\n### Documentation\n\nTracks the registry shared by systems.", globalContents.Value)
}

func TestProjectState_FindHoverInformation_shows_generic_struct_member_type(t *testing.T) {
	state := NewTestState()
	_, position := registerIndexedSignatureFixture(&state, `module ge2d::ecs;
import std::collections::list;
import std::collections::bitset;
import std::core::mem;

const int MAX_COMPONENTS = 64;
alias Signature = bitset::BitSet{MAX_COMPONENTS};

struct Entity
{
	int id;
}

struct Registry
{
	<*
	 Keeps track of which components exist on which entities.
	 [list index = entity id]
	*>
	List{Signature} entity_component_|||signatures;
}

macro void Registry.add_component(&self, Entity entity)
{
	self.entity_component_signatures[entity.id].set(COMPONENT_ID);
}`)

	search := NewSearchWithoutLog()
	hover := search.FindHoverInformation("registry.c3", &protocol.HoverParams{
		TextDocumentPositionParams: protocol.TextDocumentPositionParams{
			TextDocument: protocol.TextDocumentIdentifier{URI: "registry.c3"},
			Position:     position.ToLSPPosition(),
		},
	}, &state.state)

	require.True(t, hover.IsSome())
	contents, ok := hover.Get().Contents.(protocol.MarkupContent)
	require.True(t, ok)
	assert.Contains(t, contents.Value, "List{Signature} entity_component_signatures")
	assert.Contains(t, contents.Value, "Keeps track of which components exist on which entities.")
}

func TestProjectState_FindHoverInformation_indexed_generic_field_method_uses_element_method(t *testing.T) {
	state := NewTestState()
	_, position := registerIndexedSignatureFixture(&state, `module ge2d::ecs;
import std::collections::list;
import std::collections::bitset;
import std::core::mem;

const int MAX_COMPONENTS = 64;
alias Signature = bitset::BitSet{MAX_COMPONENTS};

struct Entity
{
	int id;
}

struct Registry
{
	List{Signature} entity_component_signatures;
}

macro void Registry.add_component(&self, Entity entity)
{
	self.entity_component_signatures[entity.id].se|||t(COMPONENT_ID);
}`)

	search := NewSearchWithoutLog()
	hover := search.FindHoverInformation("registry.c3", &protocol.HoverParams{
		TextDocumentPositionParams: protocol.TextDocumentPositionParams{
			TextDocument: protocol.TextDocumentIdentifier{URI: "registry.c3"},
			Position:     position.ToLSPPosition(),
		},
	}, &state.state)

	require.True(t, hover.IsSome())
	contents, ok := hover.Get().Contents.(protocol.MarkupContent)
	require.True(t, ok)
	assert.Contains(t, contents.Value, "fn void BitSet.set")
	assert.NotContains(t, contents.Value, "std::core::mem")
}

func TestProjectState_FindHoverInformation_aliasReceiverMethodOnResolvedAlias(t *testing.T) {
	state := NewTestState()
	_, position := registerIndexedSignatureFixture(&state, `module ge2d::ecs;
import std::collections::bitset;

const int MAX_COMPONENTS = 64;
alias Signature = bitset::BitSet{MAX_COMPONENTS};

<*
 Test whether this signature contains every bit set in another signature.
*>
fn bool Signature.contains_all(&self, Signature other) { return true; }

fn void system_ready()
{
	Signature signature;
	signature.contains_|||all(signature);
}`)

	search := NewSearchWithoutLog()
	hover := search.FindHoverInformation("registry.c3", &protocol.HoverParams{
		TextDocumentPositionParams: protocol.TextDocumentPositionParams{
			TextDocument: protocol.TextDocumentIdentifier{URI: "registry.c3"},
			Position:     position.ToLSPPosition(),
		},
	}, &state.state)

	require.True(t, hover.IsSome())
	contents, ok := hover.Get().Contents.(protocol.MarkupContent)
	require.True(t, ok)
	assert.Contains(t, contents.Value, "fn bool Signature.contains_all")
	assert.Contains(t, contents.Value, "Test whether this signature contains every bit set in another signature.")
}

func TestProjectState_FindHoverInformation_macroReturnChainMethod(t *testing.T) {
	state := NewTestState()
	_, position := registerMacroReturnChainFixture(&state, macroReturnChainFixtureSource(
		"return self.get_pool($component_type).get_|||ref(entity.id);",
	))

	search := NewSearchWithoutLog()
	hover := search.FindHoverInformation("registry.c3", &protocol.HoverParams{
		TextDocumentPositionParams: protocol.TextDocumentPositionParams{
			TextDocument: protocol.TextDocumentIdentifier{URI: "registry.c3"},
			Position:     position.ToLSPPosition(),
		},
	}, &state.state)

	require.True(t, hover.IsSome())
	contents, ok := hover.Get().Contents.(protocol.MarkupContent)
	require.True(t, ok)
	assert.Contains(t, contents.Value, "fn Type* Pool.get_ref")
	assert.NotContains(t, contents.Value, "macro Registry.get_pool")
}

func TestProjectState_FindHoverInformation_macroReturnChainCalleeStillShowsMacro(t *testing.T) {
	state := NewTestState()
	_, position := registerMacroReturnChainFixture(&state, macroReturnChainFixtureSource(
		"return self.get_|||pool($component_type).get_ref(entity.id);",
	))

	search := NewSearchWithoutLog()
	hover := search.FindHoverInformation("registry.c3", &protocol.HoverParams{
		TextDocumentPositionParams: protocol.TextDocumentPositionParams{
			TextDocument: protocol.TextDocumentIdentifier{URI: "registry.c3"},
			Position:     position.ToLSPPosition(),
		},
	}, &state.state)

	require.True(t, hover.IsSome())
	contents, ok := hover.Get().Contents.(protocol.MarkupContent)
	require.True(t, ok)
	assert.Contains(t, contents.Value, "macro Registry.get_pool")
	assert.NotContains(t, contents.Value, "fn Type* Pool.get_ref")
}

func TestProjectState_FindHoverInformation_optionalPointerInlineCatchNestedMemberPrefix(t *testing.T) {
	state := NewTestState()
	_, position := registerRegistryOptionalDescriptorFixture(&state, "\tdescriptor.free(self.allocator, desc|||riptor.)")

	search := NewSearchWithoutLog()
	hover := search.FindHoverInformation("registry.c3", &protocol.HoverParams{
		TextDocumentPositionParams: protocol.TextDocumentPositionParams{
			TextDocument: protocol.TextDocumentIdentifier{URI: "registry.c3"},
			Position:     position.ToLSPPosition(),
		},
	}, &state.state)

	require.True(t, hover.IsSome(), "descriptor hover should resolve inside incomplete nested member access")
	contents, ok := hover.Get().Contents.(protocol.MarkupContent)
	require.True(t, ok)
	assert.Contains(t, contents.Value, "SystemDescriptor* descriptor")
	assert.NotContains(t, contents.Value, "SystemDescriptor*? descriptor")
}

func TestProjectState_FindHoverInformation_eachCallbackMethodInsideCurrentMethod(t *testing.T) {
	state := NewTestState()
	_, position := registerRegistryEachDescriptorFixture(&state, "\t\tdescriptor.upd|||ate(self, delta_time);")

	search := NewSearchWithoutLog()
	hover := search.FindHoverInformation("registry.c3", &protocol.HoverParams{
		TextDocumentPositionParams: protocol.TextDocumentPositionParams{
			TextDocument: protocol.TextDocumentIdentifier{URI: "registry.c3"},
			Position:     position.ToLSPPosition(),
		},
	}, &state.state)

	require.True(t, hover.IsSome(), "update hover should resolve through the current @each callback parameter")
	contents, ok := hover.Get().Contents.(protocol.MarkupContent)
	require.True(t, ok)
	assert.Contains(t, contents.Value, "fn void SystemDescriptor.update")
	assert.NotContains(t, contents.Value, "PoolDescriptor")
}

func TestProjectState_FindHoverInformation_module_references(t *testing.T) {
	tests := []struct {
		name         string
		stdlibSource string
		source       string
		expected     string
	}{
		{
			name: "std collections import root",
			stdlibSource: `module std::collections::list <Type>;
`,
			source: `module app;

import st|||d::collections::list;
`,
			expected: "std",
		},
		{
			name: "std collections import child",
			stdlibSource: `module std::collections::list <Type>;
`,
			source: `module app;

import std::collect|||ions::list;
`,
			expected: "std::collections",
		},
		{
			name: "std core test alias token",
			stdlibSource: `module std::core::test;

macro void eq(left, right) {}
macro void ne(left, right) {}
`,
			source: `module app @test;

fn void parse()
{
	te|||st::eq(1, 1);
}`,
			expected: "std::core::test",
		},
		{
			name: "std core mem alloc alias token",
			stdlibSource: `module std::core::mem::alloc;

macro clone_slice(Allocator allocator, slice) {}
`,
			source: `module app;

fn void parse()
{
	all|||oc::clone_slice(mem, data);
}`,
			expected: "std::core::mem::alloc",
		},
	}

	search := NewSearchWithoutLog()
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			state := NewTestState()
			state.registerDoc("stdlib.c3", tt.stdlibSource)
			source, position := parseBodyWithCursor(tt.source)
			state.registerDoc("app.c3", source)

			hover := search.FindHoverInformation("app.c3", &protocol.HoverParams{
				TextDocumentPositionParams: protocol.TextDocumentPositionParams{
					TextDocument: protocol.TextDocumentIdentifier{URI: "app.c3"},
					Position:     position.ToLSPPosition(),
				},
			}, &state.state)

			require.True(t, hover.IsSome(), "expected hover for %s", tt.expected)
			contents, ok := hover.Get().Contents.(protocol.MarkupContent)
			require.True(t, ok)
			assert.Equal(t, tt.expected, contents.Value)
		})
	}
}

func TestProjectState_FindHoverInformationFromDifferentFile(t *testing.T) {
	t.Skip()
	state := NewTestState()
	state.registerDoc(
		"x",
		`module a;
		fn void main() {
			importedMethod();
		}
	`)

	state.registerDoc(
		"y", `
		module a;
		fn void importedMethod() {}
		`)

	params := protocol.HoverParams{
		TextDocumentPositionParams: protocol.TextDocumentPositionParams{
			TextDocument: protocol.TextDocumentIdentifier{URI: "x"},
			Position:     protocol.Position{Line: 3, Character: 8},
		},
		WorkDoneProgressParams: protocol.WorkDoneProgressParams{},
	}

	search := NewSearchWithoutLog()
	hover := search.FindHoverInformation("x", &params, &state.state)

	expectedHover := option.Some(protocol.Hover{
		Contents: protocol.MarkupContent{
			Kind:  protocol.MarkupKindMarkdown,
			Value: "void importedMethod()",
		},
	})
	assert.Equal(t, expectedHover, hover)
}
