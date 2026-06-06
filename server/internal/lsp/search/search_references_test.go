package search

import (
	"fmt"
	"testing"

	"github.com/pherrymason/c3-lsp/internal/lsp/usage"
	"github.com/pherrymason/c3-lsp/pkg/symbols"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestFindReferencesInWorkspace_finds_references_across_same_module_files(t *testing.T) {
	state := NewTestState()
	search := NewSearchWithoutLog()

	appSource, position := parseBodyWithCursor(`module app;

int value = 1;

fn int read()
{
	return val|||ue;
}`)
	otherSource := `module app;

fn int other()
{
	return value;
}`
	state.registerDoc("app.c3", appSource)
	state.registerDoc("other.c3", otherSource)

	refs := search.FindReferencesInWorkspace("app.c3", position, false, &state.state)

	assertReferenceRanges(t, refs, []referenceExpectation{
		{docID: "app.c3", range_: findNthRange(appSource, "value", 2)},
		{docID: "other.c3", range_: findRange(otherSource, "value")},
	})
}

func TestFindReferencesInWorkspace_honors_include_declaration(t *testing.T) {
	state := NewTestState()
	search := NewSearchWithoutLog()

	appSource, position := parseBodyWithCursor(`module app;

int value = 1;

fn int read()
{
	return val|||ue;
}`)
	state.registerDoc("app.c3", appSource)

	refs := search.FindReferencesInWorkspace("app.c3", position, true, &state.state)

	assertReferenceRanges(t, refs, []referenceExpectation{
		{docID: "app.c3", range_: findRange(appSource, "value")},
		{docID: "app.c3", range_: findNthRange(appSource, "value", 2)},
	})
}

func TestFindReferencesInWorkspace_excludes_shadowed_locals(t *testing.T) {
	state := NewTestState()
	search := NewSearchWithoutLog()

	appSource, position := parseBodyWithCursor(`module app;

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
	state.registerDoc("app.c3", appSource)

	refs := search.FindReferencesInWorkspace("app.c3", position, false, &state.state)

	assertReferenceRanges(t, refs, []referenceExpectation{
		{docID: "app.c3", range_: findNthRange(appSource, "value", 4)},
	})
}

func TestFindReferencesInWorkspace_ignores_comments_and_strings(t *testing.T) {
	state := NewTestState()
	search := NewSearchWithoutLog()

	appSource, position := parseBodyWithCursor(`module app;

int value = 1;

fn void noise()
{
	// value in a line comment
	<* value in a contract comment *>
	char* text = "value in a string";
}

fn int read()
{
	return val|||ue;
}`)
	state.registerDoc("app.c3", appSource)

	refs := search.FindReferencesInWorkspace("app.c3", position, false, &state.state)

	assertReferenceRanges(t, refs, []referenceExpectation{
		{docID: "app.c3", range_: findNthRange(appSource, "value", 5)},
	})
}

func TestFindReferencesInWorkspace_prefersResolvedUsageIndex(t *testing.T) {
	state := NewTestState()
	search := NewSearchWithoutLog()

	appSource, position := parseBodyWithCursor(`module app;

int value = 1;

fn int read()
{
	return val|||ue;
}`)
	state.registerDoc("app.c3", appSource)

	target := search.FindSymbolDeclarationInWorkspace("app.c3", position, &state.state)
	require.True(t, target.IsSome())

	key := usage.SymbolKeyFromIndexable(target.Get())
	indexedOnlyRange := symbols.NewRange(0, 0, 0, 3)
	state.state.GetUsageIndex().ReplaceDocument("app.c3", []usage.Occurrence{{
		Symbol:     key,
		DocID:      "app.c3",
		Range:      indexedOnlyRange,
		Role:       usage.ValueReference,
		IsResolved: true,
	}})

	refs := search.FindReferencesInWorkspace("app.c3", position, false, &state.state)

	assertReferenceRanges(t, refs, []referenceExpectation{
		{docID: "app.c3", range_: indexedOnlyRange},
	})
}

func TestFindReferencesInWorkspace_resolvesOnlyCandidatesMatchingTargetName(t *testing.T) {
	state := NewTestState()
	search := NewSearchWithoutLog()

	appSource, position := parseBodyWithCursor(`module app;

int value = 1;

fn int read()
{
	return val|||ue;
}`)
	otherSource := `module app;

int other = 1;

fn int read_other()
{
	return other;
}`
	state.registerDoc("app.c3", appSource)
	state.registerDoc("other.c3", otherSource)

	otherRange := findNthRange(otherSource, "other", 2)
	state.state.GetUsageIndex().ReplaceDocument("other.c3", []usage.Occurrence{{
		DocID:      "other.c3",
		Range:      otherRange,
		Text:       "other",
		Role:       usage.UnresolvedCandidate,
		IsResolved: false,
	}})

	refs := search.FindReferencesInWorkspace("app.c3", position, false, &state.state)

	assertReferenceRanges(t, refs, []referenceExpectation{
		{docID: "app.c3", range_: findNthRange(appSource, "value", 2)},
	})
	assert.Equal(t, []usage.Occurrence{{
		DocID:      "other.c3",
		Range:      otherRange,
		Text:       "other",
		Role:       usage.UnresolvedCandidate,
		IsResolved: false,
	}}, state.state.GetUsageIndex().UnresolvedInDocument("other.c3"))
}

func TestFindReferencesInWorkspace_moduleQualifiedFunctionCallReturnsCallSite(t *testing.T) {
	state := NewTestState()
	search := NewSearchWithoutLog()

	state.registerDoc("core.c3", `module sdl3;

typedef Window = void;
bitstruct WindowFlags : ulong
{
	bool hidden : 0;
	bool borderless : 4;
}

fn Window*? create_window(
	ZString title,
	int w,
	int h,
	WindowFlags flags
) @maydiscard
{
	return null;
}`)

	appSource, position := parseBodyWithCursor(`module gfx;
import sdl3;

Window* window = null;
int window_width = 800;
int window_height = 600;

fn void? initialize_sdl()
{
	window = sdl3::|||create_window(
		"Graphics Programming from Scratch",
		window_width,
		window_height,
		{ .hidden, .borderless }
	)!;
}`)
	state.registerDoc("main.c3", appSource)

	refs := search.FindReferencesInWorkspace("main.c3", position, false, &state.state)

	assertReferenceRanges(t, refs, []referenceExpectation{
		{docID: "main.c3", range_: findRange(appSource, "create_window")},
	})
}

func TestFindReferencesInWorkspace_moduleQualifiedFunctionSearchesAllModuleFragments(t *testing.T) {
	state := NewTestState()
	search := NewSearchWithoutLog()

	state.registerDoc("init.c3", `module sdl3;

fn void init()
{
}`)
	state.registerDoc("quit.c3", `module sdl3;

fn void quit()
{
}`)
	state.registerDoc("core.c3", `module sdl3;

typedef Window = void;

fn Window*? create_window()
{
	return null;
}`)

	appSource, position := parseBodyWithCursor(`module gfx;
import sdl3;

fn void? initialize_sdl()
{
	sdl3::|||create_window()!;
}`)
	state.registerDoc("main.c3", appSource)

	for range 100 {
		refs := search.FindReferencesInWorkspace("main.c3", position, false, &state.state)
		assertReferenceRanges(t, refs, []referenceExpectation{
			{docID: "main.c3", range_: findRange(appSource, "create_window")},
		})
	}
}

func TestFindReferencesInWorkspace_enum_member_references(t *testing.T) {
	state := NewTestState()
	search := NewSearchWithoutLog()

	appSource, position := parseBodyWithCursor(`module app;

enum Color
{
	RED,
	GREEN,
}

fn void main()
{
	Color first = Color.RE|||D;
	Color second = Color.RED;
}`)
	state.registerDoc("app.c3", appSource)

	refs := search.FindReferencesInWorkspace("app.c3", position, true, &state.state)

	assertReferenceRanges(t, refs, []referenceExpectation{
		{docID: "app.c3", range_: findRange(appSource, "RED")},
		{docID: "app.c3", range_: findNthRange(appSource, "RED", 2)},
		{docID: "app.c3", range_: findNthRange(appSource, "RED", 3)},
	})
}

func TestFindReferencesInWorkspace_bitstruct_initializer_member_references(t *testing.T) {
	state := NewTestState()
	search := NewSearchWithoutLog()

	appSource, position := parseBodyWithCursor(`module app;

bitstruct WindowFlags : ulong
{
	bool borderless : 4;
	bool resizable : 5;
}

fn void main()
{
	WindowFlags first = { .bor|||derless };
	WindowFlags second = { .borderless };
}`)
	state.registerDoc("app.c3", appSource)

	refs := search.FindReferencesInWorkspace("app.c3", position, true, &state.state)

	assertReferenceRanges(t, refs, []referenceExpectation{
		{docID: "app.c3", range_: findRange(appSource, "borderless")},
		{docID: "app.c3", range_: findNthRange(appSource, "borderless", 2)},
		{docID: "app.c3", range_: findNthRange(appSource, "borderless", 3)},
	})
}

func TestFindReferencesInWorkspace_bitstruct_member_references_across_path_and_initializer(t *testing.T) {
	state := NewTestState()
	search := NewSearchWithoutLog()

	appSource, position := parseBodyWithCursor(`module app;

bitstruct WindowFlags : ulong
{
	bool borderless : 4;
	bool resizable : 5;
}

fn void main()
{
	WindowFlags first = WindowFlags.bor|||derless;
	WindowFlags second = { .borderless };
}`)
	state.registerDoc("app.c3", appSource)

	refs := search.FindReferencesInWorkspace("app.c3", position, true, &state.state)

	assertReferenceRanges(t, refs, []referenceExpectation{
		{docID: "app.c3", range_: findRange(appSource, "borderless")},
		{docID: "app.c3", range_: findNthRange(appSource, "borderless", 2)},
		{docID: "app.c3", range_: findNthRange(appSource, "borderless", 3)},
	})
}

type referenceExpectation struct {
	docID  string
	range_ symbols.Range
}

func assertReferenceRanges(t *testing.T, refs []ReferenceLocation, expected []referenceExpectation) {
	t.Helper()

	actualKeys := make([]string, 0, len(refs))
	for _, ref := range refs {
		actualKeys = append(actualKeys, referenceKey(ref.DocID, ref.Range))
	}

	expectedKeys := make([]string, 0, len(expected))
	for _, ref := range expected {
		require.NotEqual(t, symbols.Range{}, ref.range_, "test expected range for %q was not found", ref.docID)
		expectedKeys = append(expectedKeys, referenceKey(ref.docID, ref.range_))
	}

	assert.ElementsMatch(t, expectedKeys, actualKeys)
}

func referenceKey(docID string, range_ symbols.Range) string {
	return fmt.Sprintf(
		"%s:%d:%d-%d:%d",
		docID,
		range_.Start.Line,
		range_.Start.Character,
		range_.End.Line,
		range_.End.Character,
	)
}
