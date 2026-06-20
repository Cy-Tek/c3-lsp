package server

import (
	"testing"

	"github.com/pherrymason/c3-lsp/pkg/option"
	"github.com/stretchr/testify/assert"
	"github.com/tliron/glsp/protocol_3_16"
)

func TestWorkspaceSymbolsForQuerySearchesNamesAndModulePaths(t *testing.T) {
	state := newSymbolTestState(t)
	registerSymbolTestDoc(t, state, "app.c3", `module app;

fn void render_present() {}`)
	registerSymbolTestDoc(t, state, "sdl3.c3", `module app::sdl3;

struct Window
{
	int width;
}`)

	renderResults := workspaceSymbolsForQuery(state, "rend", option.None[string]())
	assert.Equal(t, []string{"render_present"}, workspaceSymbolNames(renderResults))
	assert.Equal(t, protocol.SymbolKindFunction, renderResults[0].Kind)

	moduleResults := workspaceSymbolsForQuery(state, "app::sdl3", option.None[string]())
	assert.Contains(t, workspaceSymbolNames(moduleResults), "app::sdl3")
	assert.Contains(t, workspaceSymbolNames(moduleResults), "Window")
}

func TestWorkspaceSymbolsForQueryKeepsDuplicateNamesFromDifferentModules(t *testing.T) {
	state := newSymbolTestState(t)
	registerSymbolTestDoc(t, state, "app.c3", `module app;

fn void init() {}`)
	registerSymbolTestDoc(t, state, "sdl3.c3", `module app::sdl3;

fn void init() {}`)

	results := workspaceSymbolsForQuery(state, "init", option.None[string]())

	assert.Equal(t, []string{"init", "init"}, workspaceSymbolNames(results))
}

func TestWorkspaceSymbolsForQueryReflectsDeletedDocuments(t *testing.T) {
	state := newSymbolTestState(t)
	registerSymbolTestDoc(t, state, "app.c3", `module app;

fn void render_present() {}`)
	state.DeleteDocument("app.c3")

	assert.Empty(t, workspaceSymbolsForQuery(state, "render", option.None[string]()))
}

func TestWorkspaceSymbolsForQueryOmitsFunctionLocalVariables(t *testing.T) {
	state := newSymbolTestState(t)
	registerSymbolTestDoc(t, state, "app.c3", `module app;

fn void render_present()
{
	int local_count = 1;
}`)

	assert.Empty(t, workspaceSymbolsForQuery(state, "local_count", option.None[string]()))
}

func TestWorkspaceSymbolsForQueryAddsContainerNames(t *testing.T) {
	state := newSymbolTestState(t)
	registerSymbolTestDoc(t, state, "registry.c3", `module ge2d::ecs;

int registry_count;
alias Signature = int;

struct Registry
{
	int num_entities;
}

enum ComponentType
{
	TRANSFORM,
	VELOCITY,
}

fn void Registry.init(&self, int allocator)
{
	int local_count = 1;
}

fn bool Signature.contains_all(&self, Signature other)
{
	return true;
}

macro void Registry.remove_component(&self)
{
}

macro void inspect_registry()
{
}`)

	results := workspaceSymbolsForQuery(state, "", option.None[string]())

	assertSymbolContainer(t, results, "ge2d::ecs", protocol.SymbolKindModule, nil)
	assertSymbolContainer(t, results, "registry_count", protocol.SymbolKindVariable, stringPtr("ge2d::ecs"))
	assertSymbolContainer(t, results, "Signature", protocol.SymbolKindTypeParameter, stringPtr("ge2d::ecs"))
	assertSymbolContainer(t, results, "Registry", protocol.SymbolKindStruct, stringPtr("ge2d::ecs"))
	assertSymbolContainer(t, results, "num_entities", protocol.SymbolKindField, stringPtr("Registry"))
	assertSymbolContainer(t, results, "ComponentType", protocol.SymbolKindEnum, stringPtr("ge2d::ecs"))
	assertSymbolContainer(t, results, "TRANSFORM", protocol.SymbolKindEnumMember, stringPtr("ComponentType"))
	assertSymbolContainer(t, results, "Registry.init", protocol.SymbolKindMethod, stringPtr("Registry"))
	assertSymbolContainer(t, results, "Signature.contains_all", protocol.SymbolKindMethod, stringPtr("Signature"))
	assertSymbolContainer(t, results, "Registry.remove_component", protocol.SymbolKindMethod, stringPtr("Registry"))
	assertSymbolContainer(t, results, "inspect_registry", protocol.SymbolKindFunction, stringPtr("ge2d::ecs"))
	assertSymbolMissing(t, results, "local_count")
	assertSymbolMissing(t, results, "self")
}

func TestWorkspaceSymbolsForQueryMatchesContainerNames(t *testing.T) {
	state := newSymbolTestState(t)
	registerSymbolTestDoc(t, state, "registry.c3", `module ge2d::ecs;

struct Registry
{
	int num_entities;
}

fn void Registry.init(&self)
{
}`)

	results := workspaceSymbolsForQuery(state, "Registry", option.None[string]())

	assert.Contains(t, workspaceSymbolNames(results), "Registry")
	assert.Contains(t, workspaceSymbolNames(results), "num_entities")
	assert.Contains(t, workspaceSymbolNames(results), "Registry.init")
}

// workspaceSymbolNames extracts symbol names for flat workspace assertions.
func workspaceSymbolNames(symbols []protocol.SymbolInformation) []string {
	names := make([]string, 0, len(symbols))
	for _, symbol := range symbols {
		names = append(names, symbol.Name)
	}

	return names
}

func assertSymbolContainer(t *testing.T, symbols []protocol.SymbolInformation, name string, kind protocol.SymbolKind, expectedContainer *string) {
	t.Helper()

	for _, symbol := range symbols {
		if symbol.Name != name || symbol.Kind != kind {
			continue
		}
		if expectedContainer == nil {
			assert.Nil(t, symbol.ContainerName, "symbol %q should not have a container", name)
			return
		}
		if assert.NotNil(t, symbol.ContainerName, "symbol %q should have a container", name) {
			assert.Equal(t, *expectedContainer, *symbol.ContainerName)
		}
		return
	}

	assert.Failf(t, "missing workspace symbol", "expected %q with kind %v in %#v", name, kind, symbols)
}

func assertSymbolMissing(t *testing.T, symbols []protocol.SymbolInformation, name string) {
	t.Helper()

	for _, symbol := range symbols {
		if symbol.Name == name {
			assert.Failf(t, "unexpected workspace symbol", "did not expect %q in %#v", name, symbols)
			return
		}
	}
}

func stringPtr(value string) *string {
	return &value
}
