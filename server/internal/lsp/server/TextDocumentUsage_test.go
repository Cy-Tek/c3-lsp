package server

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pherrymason/c3-lsp/internal/lsp/project_state"
	"github.com/pherrymason/c3-lsp/internal/lsp/search"
	"github.com/pherrymason/c3-lsp/pkg/cast"
	"github.com/pherrymason/c3-lsp/pkg/document"
	"github.com/pherrymason/c3-lsp/pkg/option"
	"github.com/pherrymason/c3-lsp/pkg/parser"
	"github.com/pherrymason/c3-lsp/pkg/symbols"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/tliron/commonlog"
	protocol "github.com/tliron/glsp/protocol_3_16"
)

func TestWorkspaceIndexUsesProjectSourcesForCompletionScope(t *testing.T) {
	server := newUsageTestServer(t)
	projectDir := t.TempDir()
	srcDir := filepath.Join(projectDir, "src")
	require.NoError(t, os.MkdirAll(srcDir, 0755))
	require.NoError(t, os.WriteFile(filepath.Join(projectDir, "project.json"), []byte(`{
		"sources": ["src/**"]
	}`), 0644))
	require.NoError(t, os.WriteFile(filepath.Join(projectDir, "main.c3"), []byte(`module gfx;

struct ColorBuffer {}
ColorBuffer color_buffer;
`), 0644))

	source, position := parseUsageBodyWithCursor(`module gfx;

struct ColorBuffer {}
ColorBuffer color_buffer;

fn void setup()
{
	colo|||
}`)
	srcMainPath := filepath.Join(srcDir, "main.c3")
	require.NoError(t, os.WriteFile(srcMainPath, []byte(source), 0644))

	server.state.SetProjectRootURI(projectDir)
	server.indexWorkspace()

	completions, err := server.TextDocumentCompletion(nil, &protocol.CompletionParams{
		TextDocumentPositionParams: protocol.TextDocumentPositionParams{
			TextDocument: protocol.TextDocumentIdentifier{URI: "file://" + srcMainPath},
			Position:     position.ToLSPPosition(),
		},
	})
	require.NoError(t, err)

	matches := 0
	completionList, ok := completions.(protocol.CompletionList)
	require.True(t, ok, "completion response should be a CompletionList, got %T", completions)
	assert.True(t, completionList.IsIncomplete)
	for _, item := range completionList.Items {
		if item.Label == "color_buffer" {
			matches++
		}
	}
	assert.Equal(t, 1, matches, "completions: %#v", completions)
}

func TestTextDocumentDidOpenIndexesNestedProjectForCompletionScope(t *testing.T) {
	server := newUsageTestServer(t)
	workspaceDir := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(workspaceDir, "src"), 0755))
	require.NoError(t, os.WriteFile(filepath.Join(workspaceDir, "project.json"), []byte(`{
		"sources": ["src/**"]
	}`), 0644))
	require.NoError(t, os.WriteFile(filepath.Join(workspaceDir, "src", "main.c3"), []byte(`module rtiow;

struct TopLevelOnly {}
`), 0644))

	nestedProjectDir := filepath.Join(workspaceDir, "implementations", "c3", "static")
	nestedSrcDir := filepath.Join(nestedProjectDir, "src")
	require.NoError(t, os.MkdirAll(nestedSrcDir, 0755))
	require.NoError(t, os.WriteFile(filepath.Join(nestedProjectDir, "project.json"), []byte(`{
		"sources": ["src/**"]
	}`), 0644))
	require.NoError(t, os.WriteFile(filepath.Join(nestedSrcDir, "fast_random.c3"), []byte(`module rtiow;

struct FastRandom
{
	ulong[4] state;
}

fn void FastRandom.init(&self, ulong seed) {}
fn ulong FastRandom.next_long(&self) { return 0; }
fn double FastRandom.next_double(&self) { return 0.0; }
`), 0644))

	source, position := parseUsageBodyWithCursor(`module rtiow;

fn void render_chunk_task()
{
	for (int j = 0; j < 1; j++)
	{
		F|||
		FastRandom rng;
		rng.init(0);
	}
}`)
	cameraPath := filepath.Join(nestedSrcDir, "camera.c3")

	server.state.SetProjectRootURI(workspaceDir)
	server.indexWorkspace()
	err := server.TextDocumentDidOpen(nil, &protocol.DidOpenTextDocumentParams{
		TextDocument: protocol.TextDocumentItem{
			URI:        "file://" + cameraPath,
			LanguageID: "c3",
			Version:    1,
			Text:       source,
		},
	})
	require.NoError(t, err)

	completions, err := server.TextDocumentCompletion(nil, &protocol.CompletionParams{
		TextDocumentPositionParams: protocol.TextDocumentPositionParams{
			TextDocument: protocol.TextDocumentIdentifier{URI: "file://" + cameraPath},
			Position:     position.ToLSPPosition(),
		},
	})
	require.NoError(t, err)

	completionList, ok := completions.(protocol.CompletionList)
	require.True(t, ok, "completion response should be a CompletionList, got %T", completions)
	assertCompletionLabelPresent(t, completionList.Items, "FastRandom")
}

func TestTextDocumentDidOpenIndexesNestedProjectForReceiverMethods(t *testing.T) {
	server := newUsageTestServer(t)
	workspaceDir := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(workspaceDir, "src"), 0755))
	require.NoError(t, os.WriteFile(filepath.Join(workspaceDir, "project.json"), []byte(`{
		"sources": ["src/**"]
	}`), 0644))
	require.NoError(t, os.WriteFile(filepath.Join(workspaceDir, "src", "main.c3"), []byte(`module rtiow;
`), 0644))

	nestedProjectDir := filepath.Join(workspaceDir, "implementations", "c3", "static")
	nestedSrcDir := filepath.Join(nestedProjectDir, "src")
	require.NoError(t, os.MkdirAll(nestedSrcDir, 0755))
	require.NoError(t, os.WriteFile(filepath.Join(nestedProjectDir, "project.json"), []byte(`{
		"sources": ["src/**"]
	}`), 0644))
	require.NoError(t, os.WriteFile(filepath.Join(nestedSrcDir, "fast_random.c3"), []byte(`module rtiow;

struct FastRandom
{
	ulong[4] state;
}

fn void FastRandom.init(&self, ulong seed) {}
fn ulong FastRandom.next_long(&self) { return 0; }
fn double FastRandom.next_double(&self) { return 0.0; }
`), 0644))

	source, position := parseUsageBodyWithCursor(`module rtiow;

fn void render_chunk_task()
{
	for (int j = 0; j < 1; j++)
	{
		FastRandom rng;
		rng.|||
	}
}`)
	cameraPath := filepath.Join(nestedSrcDir, "camera.c3")

	server.state.SetProjectRootURI(workspaceDir)
	server.indexWorkspace()
	err := server.TextDocumentDidOpen(nil, &protocol.DidOpenTextDocumentParams{
		TextDocument: protocol.TextDocumentItem{
			URI:        "file://" + cameraPath,
			LanguageID: "c3",
			Version:    1,
			Text:       source,
		},
	})
	require.NoError(t, err)

	completions, err := server.TextDocumentCompletion(nil, &protocol.CompletionParams{
		TextDocumentPositionParams: protocol.TextDocumentPositionParams{
			TextDocument: protocol.TextDocumentIdentifier{URI: "file://" + cameraPath},
			Position:     position.ToLSPPosition(),
		},
		Context: &protocol.CompletionContext{
			TriggerKind:      protocol.CompletionTriggerKindTriggerCharacter,
			TriggerCharacter: cast.ToPtr("."),
		},
	})
	require.NoError(t, err)

	completionList, ok := completions.(protocol.CompletionList)
	require.True(t, ok, "completion response should be a CompletionList, got %T", completions)
	assertCompletionLabelPresent(t, completionList.Items, "FastRandom.init")
	assertCompletionLabelPresent(t, completionList.Items, "FastRandom.next_double")
	assertCompletionLabelPresent(t, completionList.Items, "FastRandom.next_long")
	assertCompletionLabelPresent(t, completionList.Items, "state")
}

func TestTextDocumentCompletion_modulePathCompletionReturnsCompleteList(t *testing.T) {
	server := newUsageTestServer(t)
	tempDir := t.TempDir()
	sdlPath := filepath.Join(tempDir, "sdl.c3")
	appPath := filepath.Join(tempDir, "app.c3")
	registerUsageTestDoc(t, server, sdlPath, `module sdl;

fn void init() {}
fn char* get_error() {}
`)
	source, position := parseUsageBodyWithCursor(`module app;
import sdl;

fn void main()
{
	sdl::|||
}`)
	registerUsageTestDoc(t, server, appPath, source)

	completions, err := server.TextDocumentCompletion(nil, &protocol.CompletionParams{
		TextDocumentPositionParams: protocol.TextDocumentPositionParams{
			TextDocument: protocol.TextDocumentIdentifier{URI: "file://" + appPath},
			Position:     position.ToLSPPosition(),
		},
		Context: &protocol.CompletionContext{
			TriggerKind:      protocol.CompletionTriggerKindTriggerCharacter,
			TriggerCharacter: cast.ToPtr(":"),
		},
	})

	require.NoError(t, err)
	completionList, ok := completions.(protocol.CompletionList)
	require.True(t, ok, "completion response should be a CompletionList, got %T", completions)
	assert.False(t, completionList.IsIncomplete)
	labels := make(map[string]bool)
	for _, item := range completionList.Items {
		labels[item.Label] = true
	}
	assert.True(t, labels["init"], "completions: %#v", completions)
	assert.True(t, labels["get_error"], "completions: %#v", completions)
}

func TestTextDocumentCompletion_zedCapsEmptyModulePathCompletion(t *testing.T) {
	server := newUsageTestServer(t)
	server.clientName = "Zed"
	tempDir := t.TempDir()
	sdlPath := filepath.Join(tempDir, "sdl.c3")
	appPath := filepath.Join(tempDir, "app.c3")
	registerUsageTestDoc(t, server, sdlPath, largeModuleSource("sdl", "symbol_", zedModulePathCompletionLimit+25))
	source, position := parseUsageBodyWithCursor(`module app;
import sdl;

fn void main()
{
	sdl::|||
}`)
	registerUsageTestDoc(t, server, appPath, source)

	completions, err := server.TextDocumentCompletion(nil, &protocol.CompletionParams{
		TextDocumentPositionParams: protocol.TextDocumentPositionParams{
			TextDocument: protocol.TextDocumentIdentifier{URI: "file://" + appPath},
			Position:     position.ToLSPPosition(),
		},
		Context: &protocol.CompletionContext{
			TriggerKind:      protocol.CompletionTriggerKindTriggerCharacter,
			TriggerCharacter: cast.ToPtr(":"),
		},
	})

	require.NoError(t, err)
	completionList, ok := completions.(protocol.CompletionList)
	require.True(t, ok, "completion response should be a CompletionList, got %T", completions)
	assert.True(t, completionList.IsIncomplete)
	assert.Len(t, completionList.Items, zedModulePathCompletionLimit)
}

func TestTextDocumentCompletion_zedKeepsTypedModulePathPrefixComplete(t *testing.T) {
	server := newUsageTestServer(t)
	server.clientName = "Zed"
	tempDir := t.TempDir()
	sdlPath := filepath.Join(tempDir, "sdl.c3")
	appPath := filepath.Join(tempDir, "app.c3")
	registerUsageTestDoc(t, server, sdlPath, largeModuleSource("sdl", "get_", zedModulePathCompletionLimit+25))
	source, position := parseUsageBodyWithCursor(`module app;
import sdl;

fn void main()
{
	sdl::get_|||
}`)
	registerUsageTestDoc(t, server, appPath, source)

	completions, err := server.TextDocumentCompletion(nil, &protocol.CompletionParams{
		TextDocumentPositionParams: protocol.TextDocumentPositionParams{
			TextDocument: protocol.TextDocumentIdentifier{URI: "file://" + appPath},
			Position:     position.ToLSPPosition(),
		},
	})

	require.NoError(t, err)
	completionList, ok := completions.(protocol.CompletionList)
	require.True(t, ok, "completion response should be a CompletionList, got %T", completions)
	assert.False(t, completionList.IsIncomplete)
	assert.Len(t, completionList.Items, zedModulePathCompletionLimit+25)
}

func TestTextDocumentCompletion_nonZedKeepsFullModulePathCompletion(t *testing.T) {
	server := newUsageTestServer(t)
	tempDir := t.TempDir()
	sdlPath := filepath.Join(tempDir, "sdl.c3")
	appPath := filepath.Join(tempDir, "app.c3")
	registerUsageTestDoc(t, server, sdlPath, largeModuleSource("sdl", "symbol_", zedModulePathCompletionLimit+25))
	source, position := parseUsageBodyWithCursor(`module app;
import sdl;

fn void main()
{
	sdl::|||
}`)
	registerUsageTestDoc(t, server, appPath, source)

	completions, err := server.TextDocumentCompletion(nil, &protocol.CompletionParams{
		TextDocumentPositionParams: protocol.TextDocumentPositionParams{
			TextDocument: protocol.TextDocumentIdentifier{URI: "file://" + appPath},
			Position:     position.ToLSPPosition(),
		},
	})

	require.NoError(t, err)
	completionList, ok := completions.(protocol.CompletionList)
	require.True(t, ok, "completion response should be a CompletionList, got %T", completions)
	assert.False(t, completionList.IsIncomplete)
	assert.Len(t, completionList.Items, zedModulePathCompletionLimit+25)
}

func TestInitializeStoresClientNameForCompletionPolicy(t *testing.T) {
	server := newUsageTestServer(t)

	_, err := server.Initialize(
		"c3lsp",
		"test",
		protocol.ServerCapabilities{},
		nil,
		&protocol.InitializeParams{
			ClientInfo: &struct {
				Name    string  `json:"name"`
				Version *string `json:"version,omitempty"`
			}{
				Name: "Zed",
			},
		},
	)

	require.NoError(t, err)
	assert.Equal(t, "Zed", server.clientName)
}

func TestTextDocumentSignatureHelpOmitsImplicitMethodReceiver(t *testing.T) {
	server := newUsageTestServer(t)
	source, position := parseUsageBodyWithCursor(`module app;

struct Texture {}
struct Rect {}

fn void Texture.update(&self, Rect* rect, void* pixels, int pitch) {}

fn void draw()
{
	Texture texture;
	texture.update(|||)
}`)
	appURI := "file:///tmp/app.c3"
	registerUsageTestDoc(t, server, "/tmp/app.c3", source)

	signatureHelp, err := server.TextDocumentSignatureHelp(nil, &protocol.SignatureHelpParams{
		TextDocumentPositionParams: protocol.TextDocumentPositionParams{
			TextDocument: protocol.TextDocumentIdentifier{URI: appURI},
			Position:     position.ToLSPPosition(),
		},
	})

	require.NoError(t, err)
	require.NotNil(t, signatureHelp)
	require.Len(t, signatureHelp.Signatures, 1)

	signature := signatureHelp.Signatures[0]
	assert.Equal(t, "app::Texture.update(Rect* rect, void* pixels, int pitch)", signature.Label)
	assert.Len(t, signature.Parameters, 3)
	assert.Equal(t, "Rect* rect", signature.Parameters[0].Label)
}

func TestTextDocumentSignatureHelpOmitsImplicitMacroMethodReceiver(t *testing.T) {
	server := newUsageTestServer(t)
	source, position := parseUsageBodyWithCursor(`module app;

struct State {}

macro State.open_libraries(State* self, any*... args) {}

fn void main()
{
	State lua;
	lua.open_libraries(|||)
}`)
	appURI := "file:///tmp/app.c3"
	registerUsageTestDoc(t, server, "/tmp/app.c3", source)

	signatureHelp, err := server.TextDocumentSignatureHelp(nil, &protocol.SignatureHelpParams{
		TextDocumentPositionParams: protocol.TextDocumentPositionParams{
			TextDocument: protocol.TextDocumentIdentifier{URI: appURI},
			Position:     position.ToLSPPosition(),
		},
	})

	require.NoError(t, err)
	require.NotNil(t, signatureHelp)
	require.Len(t, signatureHelp.Signatures, 1)

	signature := signatureHelp.Signatures[0]
	assert.Equal(t, "app::State.open_libraries(any*[] args)", signature.Label)
	assert.Len(t, signature.Parameters, 1)
	assert.Equal(t, "any*[] args", signature.Parameters[0].Label)
}

func TestTextDocumentSignatureHelpShowsDefaultArguments(t *testing.T) {
	server := newUsageTestServer(t)
	source, position := parseUsageBodyWithCursor(`module app;

struct ColorBuffer {}

fn void ColorBuffer.draw_grid(ColorBuffer* self, int size = 10) {}

fn void render()
{
	ColorBuffer color_buffer;
	color_buffer.draw_grid(|||)
}`)
	appURI := "file:///tmp/app.c3"
	registerUsageTestDoc(t, server, "/tmp/app.c3", source)

	signatureHelp, err := server.TextDocumentSignatureHelp(nil, &protocol.SignatureHelpParams{
		TextDocumentPositionParams: protocol.TextDocumentPositionParams{
			TextDocument: protocol.TextDocumentIdentifier{URI: appURI},
			Position:     position.ToLSPPosition(),
		},
	})

	require.NoError(t, err)
	require.NotNil(t, signatureHelp)
	require.Len(t, signatureHelp.Signatures, 1)

	signature := signatureHelp.Signatures[0]
	assert.Equal(t, "app::ColorBuffer.draw_grid(int size = 10)", signature.Label)
	assert.Len(t, signature.Parameters, 1)
	assert.Equal(t, "int size = 10", signature.Parameters[0].Label)
}

func TestTextDocumentSignatureHelpResolvesMethodOnGenericAliasReceiver(t *testing.T) {
	server := newUsageTestServer(t)
	source, position := parseUsageBodyWithCursor(`module app;

import std::collections::interfacelist;

alias DayList = interfacelist::InterfaceList{Day};

interface Day {}

struct YearHarness
{
	DayList days;
}

fn void YearHarness.to_format(&self)
{
	self.days.tinit(|||)
}`)
	appURI := "file:///tmp/app.c3"
	registerUsageTestDoc(t, server, "/tmp/app.c3", source)
	registerUsageTestDoc(t, server, "/tmp/interfacelist.c3", `module std::collections::interfacelist <Type>;

struct InterfaceList
{
	Type *entries;
}

<*
 Initialize the list using the temp allocator.
*>
fn InterfaceList* InterfaceList.tinit(&self, sz initial_capacity = 16) {}`)

	signatureHelp, err := server.TextDocumentSignatureHelp(nil, &protocol.SignatureHelpParams{
		TextDocumentPositionParams: protocol.TextDocumentPositionParams{
			TextDocument: protocol.TextDocumentIdentifier{URI: appURI},
			Position:     position.ToLSPPosition(),
		},
	})

	require.NoError(t, err)
	require.NotNil(t, signatureHelp)
	require.Len(t, signatureHelp.Signatures, 1)

	signature := signatureHelp.Signatures[0]
	assert.Equal(t, "std::collections::interfacelist::InterfaceList.tinit(sz initial_capacity = 16)", signature.Label)
	assert.Len(t, signature.Parameters, 1)
	assert.Equal(t, "sz initial_capacity = 16", signature.Parameters[0].Label)
	assert.Equal(t, protocol.MarkupContent{
		Kind:  protocol.MarkupKindMarkdown,
		Value: "### Documentation\n\nInitialize the list using the temp allocator.",
	}, signature.Documentation)
}

func TestTextDocumentSignatureHelpActiveParameter(t *testing.T) {
	cases := []struct {
		name            string
		call            string
		expectedLabel   string
		activeParameter uint32
	}{
		{
			name:            "first argument",
			call:            `target(|||);`,
			expectedLabel:   "app::target(int first, int second, int third)",
			activeParameter: 0,
		},
		{
			name:            "second argument after comma",
			call:            `target(1, |||);`,
			expectedLabel:   "app::target(int first, int second, int third)",
			activeParameter: 1,
		},
		{
			name:            "third argument after completed nested call with commas",
			call:            `target(foo(bar(baz, boo), foo_2), 2, |||);`,
			expectedLabel:   "app::target(int first, int second, int third)",
			activeParameter: 2,
		},
		{
			name:            "inner nested call second argument",
			call:            `target(foo(bar(baz, |||), foo_2), 2, 3);`,
			expectedLabel:   "app::bar(int value, int other)",
			activeParameter: 1,
		},
		{
			name:            "second argument after string containing comma",
			call:            `target("hello, world", |||);`,
			expectedLabel:   "app::target(int first, int second, int third)",
			activeParameter: 1,
		},
		{
			name:            "second argument after indexing expression with comma",
			call:            `target(values[one, two], |||);`,
			expectedLabel:   "app::target(int first, int second, int third)",
			activeParameter: 1,
		},
		{
			name:            "receiver method omits self but highlights visible parameter",
			call:            `texture.update(rect, |||);`,
			expectedLabel:   "app::Texture.update(Rect rect, int pitch)",
			activeParameter: 1,
		},
	}

	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			server := newUsageTestServer(t)
			source, position := parseUsageBodyWithCursor(`module app;

struct Texture {}
struct Rect {}
int one;
int two;
int[] values;
Rect rect;
Texture texture;

fn int foo(int value, int other) { return value; }
fn int bar(int value, int other) { return value; }
fn int target(int first, int second, int third) { return first; }
fn void Texture.update(&self, Rect rect, int pitch) {}

fn void main()
{
	` + tt.call + `
}`)
			appURI := "file:///tmp/app.c3"
			registerUsageTestDoc(t, server, "/tmp/app.c3", source)

			signatureHelp, err := server.TextDocumentSignatureHelp(nil, &protocol.SignatureHelpParams{
				TextDocumentPositionParams: protocol.TextDocumentPositionParams{
					TextDocument: protocol.TextDocumentIdentifier{URI: appURI},
					Position:     position.ToLSPPosition(),
				},
			})

			require.NoError(t, err)
			require.NotNil(t, signatureHelp)
			require.Len(t, signatureHelp.Signatures, 1)

			signature := signatureHelp.Signatures[0]
			require.NotNil(t, signature.ActiveParameter)
			assert.Equal(t, tt.expectedLabel, signature.Label)
			assert.Equal(t, tt.activeParameter, *signature.ActiveParameter)
		})
	}
}

func TestTextDocumentDocumentHighlightReturnsSameDocumentOccurrences(t *testing.T) {
	server := newUsageTestServer(t)
	source, position := parseUsageBodyWithCursor(`module app;

int value = 1;

fn int read()
{
	return val|||ue;
}`)
	appDocID := "/tmp/app.c3"
	appURI := "file:///tmp/app.c3"
	registerUsageTestDoc(t, server, appDocID, source)
	registerUsageTestDoc(t, server, "/tmp/other.c3", `module app;

fn int other()
{
	return value;
}`)

	highlights, err := server.TextDocumentDocumentHighlight(nil, &protocol.DocumentHighlightParams{
		TextDocumentPositionParams: protocol.TextDocumentPositionParams{
			TextDocument: protocol.TextDocumentIdentifier{URI: appURI},
			Position:     position.ToLSPPosition(),
		},
	})

	require.NoError(t, err)
	assert.ElementsMatch(t, []protocol.DocumentHighlight{
		{Range: findUsageRange(source, "value", 1).ToLSP()},
		{Range: findUsageRange(source, "value", 2).ToLSP()},
	}, highlights)
}

func TestTextDocumentPrepareRenameReturnsRangeWithPlaceholder(t *testing.T) {
	server := newUsageTestServer(t)
	source, position := parseUsageBodyWithCursor(`module app;

int value = 1;

fn int read()
{
	return val|||ue;
}`)
	appDocID := "/tmp/app.c3"
	appURI := "file:///tmp/app.c3"
	registerUsageTestDoc(t, server, appDocID, source)

	result, err := server.TextDocumentPrepareRename(nil, &protocol.PrepareRenameParams{
		TextDocumentPositionParams: protocol.TextDocumentPositionParams{
			TextDocument: protocol.TextDocumentIdentifier{URI: appURI},
			Position:     position.ToLSPPosition(),
		},
	})

	require.NoError(t, err)
	require.IsType(t, protocol.RangeWithPlaceholder{}, result)
	assert.Equal(t, protocol.RangeWithPlaceholder{
		Range:       findUsageRange(source, "value", 1).ToLSP(),
		Placeholder: "value",
	}, result)
}

func TestTextDocumentRenameEditsResolvedReferencesWithoutShadowedLocals(t *testing.T) {
	server := newUsageTestServer(t)
	source, position := parseUsageBodyWithCursor(`module app;

int value = 1;

fn int shadow()
{
	int value = 2;
	return value;
}

fn int read()
{
	return val|||ue;
}`)
	appDocID := "/tmp/app.c3"
	appURI := "file:///tmp/app.c3"
	registerUsageTestDoc(t, server, appDocID, source)

	edit, err := server.TextDocumentRename(nil, &protocol.RenameParams{
		TextDocumentPositionParams: protocol.TextDocumentPositionParams{
			TextDocument: protocol.TextDocumentIdentifier{URI: appURI},
			Position:     position.ToLSPPosition(),
		},
		NewName: "renamed",
	})

	require.NoError(t, err)
	require.NotNil(t, edit)
	assert.Equal(t, []protocol.TextEdit{
		{Range: findUsageRange(source, "value", 1).ToLSP(), NewText: "renamed"},
		{Range: findUsageRange(source, "value", 4).ToLSP(), NewText: "renamed"},
	}, edit.Changes[appURI])
}

func TestTextDocumentRenameRejectsInvalidNewName(t *testing.T) {
	server := newUsageTestServer(t)
	source, position := parseUsageBodyWithCursor(`module app;

int value = 1;

fn int read()
{
	return val|||ue;
}`)
	appURI := "file:///tmp/app.c3"
	registerUsageTestDoc(t, server, "/tmp/app.c3", source)

	edit, err := server.TextDocumentRename(nil, &protocol.RenameParams{
		TextDocumentPositionParams: protocol.TextDocumentPositionParams{
			TextDocument: protocol.TextDocumentIdentifier{URI: appURI},
			Position:     position.ToLSPPosition(),
		},
		NewName: "not valid",
	})

	require.Error(t, err)
	assert.Nil(t, edit)
}

func TestRegisteredHandlersIncludeUsageConsumers(t *testing.T) {
	handler := protocol.Handler{}
	registerLanguageHandlers(&handler, &Server{})

	assert.NotNil(t, handler.TextDocumentDocumentHighlight)
	assert.NotNil(t, handler.TextDocumentPrepareRename)
	assert.NotNil(t, handler.TextDocumentRename)
}

func TestInitializeAdvertisesPrepareRename(t *testing.T) {
	server := newUsageTestServer(t)

	result, err := server.Initialize(
		"c3lsp",
		"test",
		protocol.ServerCapabilities{},
		nil,
		&protocol.InitializeParams{},
	)

	require.NoError(t, err)
	initializeResult := result.(protocol.InitializeResult)
	renameOptions, ok := initializeResult.Capabilities.RenameProvider.(protocol.RenameOptions)
	require.True(t, ok)
	require.NotNil(t, renameOptions.PrepareProvider)
	assert.True(t, *renameOptions.PrepareProvider)
}

func newUsageTestServer(t *testing.T) *Server {
	t.Helper()

	logger := commonlog.MockLogger{}
	state := project_state.NewProjectState(logger, option.Some("dummy"), false)
	parser := parser.NewParser(logger)
	searchImpl := search.NewSearch(logger, false)

	return &Server{
		state:  &state,
		parser: &parser,
		search: &searchImpl,
	}
}

func registerUsageTestDoc(t *testing.T, server *Server, docID string, source string) {
	t.Helper()

	doc := document.NewDocument(docID, source)
	server.state.RefreshDocumentIdentifiers(&doc, server.parser)
}

func parseUsageBodyWithCursor(source string) (string, symbols.Position) {
	cursorIndex := strings.Index(source, "|||")
	if cursorIndex < 0 {
		panic("missing cursor marker")
	}

	sourceWithoutCursor := strings.Replace(source, "|||", "", 1)
	position := document.NewDocument("cursor.c3", sourceWithoutCursor).SourceCode.OffsetToPosition(cursorIndex)

	return sourceWithoutCursor, position
}

func largeModuleSource(moduleName string, functionPrefix string, count int) string {
	var source strings.Builder
	source.WriteString("module ")
	source.WriteString(moduleName)
	source.WriteString(";\n\n")
	for i := 0; i < count; i++ {
		source.WriteString("fn void ")
		source.WriteString(functionPrefix)
		source.WriteString(fmt.Sprintf("%03d", i))
		source.WriteString("() {}\n")
	}
	return source.String()
}

func assertCompletionLabelPresent(t *testing.T, items []protocol.CompletionItem, label string) {
	t.Helper()

	for _, item := range items {
		if item.Label == label {
			return
		}
	}

	assert.Failf(t, "missing completion label", "expected %q in %#v", label, items)
}

func findUsageRange(source string, text string, nth int) symbols.Range {
	offset := -1
	searchStart := 0
	for i := 0; i < nth; i++ {
		next := strings.Index(source[searchStart:], text)
		if next < 0 {
			panic("range text not found")
		}
		offset = searchStart + next
		searchStart = offset + len(text)
	}

	sourceCode := document.NewDocument("range.c3", source).SourceCode
	return symbols.Range{
		Start: sourceCode.OffsetToPosition(offset),
		End:   sourceCode.OffsetToPosition(offset + len(text)),
	}
}
