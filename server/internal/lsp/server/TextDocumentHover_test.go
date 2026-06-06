package server

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	protocol "github.com/tliron/glsp/protocol_3_16"
)

func TestTextDocumentHoverRendersDocContractsAsMarkdownSections(t *testing.T) {
	server := newUsageTestServer(t)
	source, position := parseUsageBodyWithCursor(`module app;

<*
 Adds the requested count to the running total.

 @param value : ` + "`Amount to add.`" + `
 @return ` + "`Updated total.`" + `
 @require value > 0 : "Only positive values are accepted."
 @ensure return > 0
 @pure
*>
fn int add(int value)
{
	return value;
}

fn int run()
{
	return ad|||d(1);
}`)
	appURI := "file:///tmp/app.c3"
	registerUsageTestDoc(t, server, "/tmp/app.c3", source)

	hover, err := server.TextDocumentHover(nil, &protocol.HoverParams{
		TextDocumentPositionParams: protocol.TextDocumentPositionParams{
			TextDocument: protocol.TextDocumentIdentifier{URI: appURI},
			Position:     position.ToLSPPosition(),
		},
	})

	require.NoError(t, err)
	require.NotNil(t, hover)
	contents, ok := hover.Contents.(protocol.MarkupContent)
	require.True(t, ok)
	assert.Equal(t, protocol.MarkupKindMarkdown, contents.Kind)
	assert.Contains(t, contents.Value, "```c3\nfn int add(int value)\n```")
	assert.Contains(t, contents.Value, "### Documentation\n\nAdds the requested count to the running total.")
	assert.Contains(t, contents.Value, "### Parameters\n\n- `value` - `Amount to add.`")
	assert.Contains(t, contents.Value, "### Returns\n\n- `Updated total.`")
	assert.Contains(t, contents.Value, "### Constraints\n\n- **Requires:** `value > 0` - \"Only positive values are accepted.\"\n- **Ensures:** `return > 0`")
	assert.Contains(t, contents.Value, "### Attributes\n\n- `@pure`")
}

func TestTextDocumentHoverResolvesMethodOnGenericAliasReceiver(t *testing.T) {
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
	self.days.ti|||nit();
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

	hover, err := server.TextDocumentHover(nil, &protocol.HoverParams{
		TextDocumentPositionParams: protocol.TextDocumentPositionParams{
			TextDocument: protocol.TextDocumentIdentifier{URI: appURI},
			Position:     position.ToLSPPosition(),
		},
	})

	require.NoError(t, err)
	require.NotNil(t, hover)
	contents, ok := hover.Contents.(protocol.MarkupContent)
	require.True(t, ok)
	assert.Equal(t, protocol.MarkupKindMarkdown, contents.Kind)
	assert.Contains(t, contents.Value, "```c3\nfn InterfaceList* InterfaceList.tinit(InterfaceList* self, sz initial_capacity = 16)\n```")
	assert.Contains(t, contents.Value, "### Documentation\n\nInitialize the list using the temp allocator.")
}

func TestTextDocumentHoverShowsUnwrappedTypeInsideTryConditionBody(t *testing.T) {
	server := newUsageTestServer(t)
	source, position := parseUsageBodyWithCursor(`module app;

fn void test()
{
	int? optional_value = maybe();
	if (try optional_value)
	{
		optional_va|||lue;
	}
}`)
	appURI := "file:///tmp/app.c3"
	registerUsageTestDoc(t, server, "/tmp/app.c3", source)

	hover, err := server.TextDocumentHover(nil, &protocol.HoverParams{
		TextDocumentPositionParams: protocol.TextDocumentPositionParams{
			TextDocument: protocol.TextDocumentIdentifier{URI: appURI},
			Position:     position.ToLSPPosition(),
		},
	})

	require.NoError(t, err)
	require.NotNil(t, hover)
	contents, ok := hover.Contents.(protocol.MarkupContent)
	require.True(t, ok)
	assert.Contains(t, contents.Value, "int optional_value")
	assert.NotContains(t, contents.Value, "int? optional_value")
}

func TestTextDocumentHoverShowsUnwrappedTypeAfterEscapingCatchCondition(t *testing.T) {
	server := newUsageTestServer(t)
	source, position := parseUsageBodyWithCursor(`module app;

fn void? test()
{
	int? optional_value = maybe();
	if (catch excuse = optional_value)
	{
		return excuse~;
	}
	optional_va|||lue;
}`)
	appURI := "file:///tmp/app.c3"
	registerUsageTestDoc(t, server, "/tmp/app.c3", source)

	hover, err := server.TextDocumentHover(nil, &protocol.HoverParams{
		TextDocumentPositionParams: protocol.TextDocumentPositionParams{
			TextDocument: protocol.TextDocumentIdentifier{URI: appURI},
			Position:     position.ToLSPPosition(),
		},
	})

	require.NoError(t, err)
	require.NotNil(t, hover)
	contents, ok := hover.Contents.(protocol.MarkupContent)
	require.True(t, ok)
	assert.Contains(t, contents.Value, "int optional_value")
	assert.NotContains(t, contents.Value, "int? optional_value")
}

func TestTextDocumentHoverKeepsOptionalTypeAfterNonEscapingCatchCondition(t *testing.T) {
	server := newUsageTestServer(t)
	source, position := parseUsageBodyWithCursor(`module app;

struct YearHarness {}

fn void test()
{
	YearHarness? year = initialize_year();
	if (catch err = year)
	{
		io::eprintfn("failed: %s", err);
	}
	ye|||ar;
}`)
	appURI := "file:///tmp/app.c3"
	registerUsageTestDoc(t, server, "/tmp/app.c3", source)

	hover, err := server.TextDocumentHover(nil, &protocol.HoverParams{
		TextDocumentPositionParams: protocol.TextDocumentPositionParams{
			TextDocument: protocol.TextDocumentIdentifier{URI: appURI},
			Position:     position.ToLSPPosition(),
		},
	})

	require.NoError(t, err)
	require.NotNil(t, hover)
	contents, ok := hover.Contents.(protocol.MarkupContent)
	require.True(t, ok)
	assert.Contains(t, contents.Value, "YearHarness? year")
}

func TestTextDocumentHoverShowsUnwrappedTypeInsideCatchElseBody(t *testing.T) {
	server := newUsageTestServer(t)
	source, position := parseUsageBodyWithCursor(`module app;

struct YearHarness {}

fn void test()
{
	YearHarness? year = initialize_year();
	if (catch err = year)
	{
		io::eprintfn("failed: %s", err);
	}
	else
	{
		ye|||ar;
	}
}`)
	appURI := "file:///tmp/app.c3"
	registerUsageTestDoc(t, server, "/tmp/app.c3", source)

	hover, err := server.TextDocumentHover(nil, &protocol.HoverParams{
		TextDocumentPositionParams: protocol.TextDocumentPositionParams{
			TextDocument: protocol.TextDocumentIdentifier{URI: appURI},
			Position:     position.ToLSPPosition(),
		},
	})

	require.NoError(t, err)
	require.NotNil(t, hover)
	contents, ok := hover.Contents.(protocol.MarkupContent)
	require.True(t, ok)
	assert.Contains(t, contents.Value, "YearHarness year")
	assert.NotContains(t, contents.Value, "YearHarness? year")
}
