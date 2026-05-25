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

// workspaceSymbolNames extracts symbol names for flat workspace assertions.
func workspaceSymbolNames(symbols []protocol.SymbolInformation) []string {
	names := make([]string, 0, len(symbols))
	for _, symbol := range symbols {
		names = append(names, symbol.Name)
	}

	return names
}
