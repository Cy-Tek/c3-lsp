package project_state

import (
	"testing"

	"github.com/pherrymason/c3-lsp/internal/lsp/usage"
	"github.com/pherrymason/c3-lsp/pkg/document"
	"github.com/pherrymason/c3-lsp/pkg/option"
	"github.com/pherrymason/c3-lsp/pkg/parser"
	"github.com/pherrymason/c3-lsp/pkg/symbols"
	"github.com/stretchr/testify/assert"
	"github.com/tliron/commonlog"
	protocol "github.com/tliron/glsp/protocol_3_16"
)

func TestRefreshDocumentIdentifiers_should_clear_cached_stuff_test(t *testing.T) {

	var logger commonlog.Logger
	s := NewProjectState(logger, option.Some("dummy"), false)
	p := parser.NewParser(logger)
	doc := document.NewDocumentFromString(
		"doc-id",
		`module app::something_app;
		fn void main() {}
		`)
	s.RefreshDocumentIdentifiers(&doc, &p)
	result := s.fqnIndex.Search("app::something_app.main")
	assert.Equal(t, 1, len(result))

	// Force a modification
	doc = document.NewDocumentFromString(
		"doc-id",
		`module app::something_new;
		fn void main() {}
		`)
	s.RefreshDocumentIdentifiers(&doc, &p)

	result = s.fqnIndex.Search("app::something_app.main")
	assert.Equal(t, 0, len(result))

	result = s.fqnIndex.Search("app::something_new.main")
	assert.Equal(t, 1, len(result))
}

func TestRefreshDocumentIdentifiers_indexes_bitstructs_by_fqn(t *testing.T) {
	s := NewProjectState(commonlog.MockLogger{}, option.Some("dummy"), false)
	p := parser.NewParser(commonlog.MockLogger{})
	doc := document.NewDocument(
		"app.c3",
		`module app;

bitstruct WindowFlags : ulong
{
	bool borderless : 4;
}`,
	)

	s.RefreshDocumentIdentifiers(&doc, &p)

	result := s.SearchByFQN("app::WindowFlags")
	if assert.Len(t, result, 1) {
		assert.Equal(t, "WindowFlags", result[0].GetName())
	}
}

func TestProjectStateRefreshDocumentIdentifiersIndexesUsageCandidates(t *testing.T) {
	s := NewProjectState(commonlog.MockLogger{}, option.Some("dummy"), false)
	p := parser.NewParser(commonlog.MockLogger{})
	doc := document.NewDocument("app.c3", `module app;

int value = 1;

fn int read()
{
	return value;
}`)

	s.RefreshDocumentIdentifiers(&doc, &p)

	assert.Contains(t, usageOccurrenceNames(s.GetUsageIndex().OccurrencesNamed("value")), "value")
	assert.NotEmpty(t, s.GetUsageIndex().UnresolvedInDocument("app.c3"))
}

func TestProjectStateDeleteAndRenameDocumentMaintainUsageIndex(t *testing.T) {
	s := NewProjectState(commonlog.MockLogger{}, option.Some("dummy"), false)
	p := parser.NewParser(commonlog.MockLogger{})
	doc := document.NewDocument("old.c3", `module app;

int value = 1;
`)

	s.RefreshDocumentIdentifiers(&doc, &p)
	s.RenameDocument("old.c3", "new.c3")

	assert.NotNil(t, s.GetDocument("new.c3"))
	assert.Empty(t, s.GetUsageIndex().UnresolvedInDocument("old.c3"))
	assert.NotEmpty(t, s.GetUsageIndex().UnresolvedInDocument("new.c3"))

	s.DeleteDocument("new.c3")

	assert.Empty(t, s.GetUsageIndex().UnresolvedInDocument("new.c3"))
	assert.Empty(t, s.GetUsageIndex().OccurrencesNamed("value"))
}

func TestProjectStateRefreshDocumentIdentifiersKeepsResolvedUsageCandidatesWhenDeclarationSurfaceIsStable(t *testing.T) {
	s := NewProjectState(commonlog.MockLogger{}, option.Some("dummy"), false)
	p := parser.NewParser(commonlog.MockLogger{})
	first := document.NewDocument("first.c3", `module app;

int value = 1;
`)
	second := document.NewDocument("second.c3", `module app;

fn void other()
{
	int body_only = 1;
}
`)
	s.RefreshDocumentIdentifiers(&first, &p)
	s.RefreshDocumentIdentifiers(&second, &p)
	resolved := s.GetUsageIndex().ResolvedInDocument("first.c3")
	resolved = append(resolved, usage.Occurrence{
		Symbol: usage.SymbolKey{
			Name:        "value",
			DocumentURI: "first.c3",
			IDRange:     symbols.NewRange(2, 4, 2, 9),
		},
		DocID:      "first.c3",
		Range:      symbols.NewRange(2, 4, 2, 9),
		Role:       usage.ValueReference,
		IsResolved: true,
	})
	s.GetUsageIndex().ReplaceDocument("first.c3", resolved)
	assert.Empty(t, s.GetUsageIndex().UnresolvedInDocument("first.c3"))

	secondBodyOnlyChange := document.NewDocument("second.c3", `module app;

fn void other()
{
	int body_only = 2;
}
`)
	s.RefreshDocumentIdentifiers(&secondBodyOnlyChange, &p)

	assert.Empty(t, s.GetUsageIndex().UnresolvedInDocument("first.c3"))
}

func TestProjectStateRefreshDocumentIdentifiersRequeuesLoadedUsageCandidatesWhenDeclarationSurfaceChanges(t *testing.T) {
	s := NewProjectState(commonlog.MockLogger{}, option.Some("dummy"), false)
	p := parser.NewParser(commonlog.MockLogger{})
	first := document.NewDocument("first.c3", `module app;

int value = 1;
`)
	second := document.NewDocument("second.c3", `module app;

int other = 1;
`)
	s.RefreshDocumentIdentifiers(&first, &p)
	s.RefreshDocumentIdentifiers(&second, &p)
	resolved := s.GetUsageIndex().ResolvedInDocument("first.c3")
	resolved = append(resolved, usage.Occurrence{
		Symbol: usage.SymbolKey{
			Name:        "value",
			DocumentURI: "first.c3",
			IDRange:     symbols.NewRange(2, 4, 2, 9),
		},
		DocID:      "first.c3",
		Range:      symbols.NewRange(2, 4, 2, 9),
		Role:       usage.ValueReference,
		IsResolved: true,
	})
	s.GetUsageIndex().ReplaceDocument("first.c3", resolved)
	assert.Empty(t, s.GetUsageIndex().UnresolvedInDocument("first.c3"))

	secondDeclarationChange := document.NewDocument("second.c3", `module app;

int renamed_other = 1;
`)
	s.RefreshDocumentIdentifiers(&secondDeclarationChange, &p)

	assert.NotEmpty(t, s.GetUsageIndex().UnresolvedInDocument("first.c3"))
}

func TestProjectStateIndexesReceiverMethods(t *testing.T) {
	s := NewProjectState(commonlog.MockLogger{}, option.Some("dummy"), false)
	p := parser.NewParser(commonlog.MockLogger{})
	doc := document.NewDocument("app.c3", `module app;

struct Thing { int value; }
fn void Thing.draw(Thing* self) {}
fn void plain() {}
`)

	s.RefreshDocumentIdentifiers(&doc, &p)

	methods := s.SearchReceiverMethods("Thing", "")
	if assert.Len(t, methods, 1) {
		assert.Equal(t, "draw", methods[0].GetMethodName())
	}
	assert.Empty(t, s.SearchReceiverMethods("Thing", "pl"))
}

func TestProjectStateReceiverMethodIndexClearedOnRefreshAndDelete(t *testing.T) {
	s := NewProjectState(commonlog.MockLogger{}, option.Some("dummy"), false)
	p := parser.NewParser(commonlog.MockLogger{})
	first := document.NewDocument("app.c3", `module app;

struct Thing { int value; }
fn void Thing.old_method(Thing* self) {}
`)
	second := document.NewDocument("app.c3", `module app;

struct Thing { int value; }
fn void Thing.new_method(Thing* self) {}
`)

	s.RefreshDocumentIdentifiers(&first, &p)
	assert.Len(t, s.SearchReceiverMethods("Thing", "old"), 1)

	s.RefreshDocumentIdentifiers(&second, &p)
	assert.Empty(t, s.SearchReceiverMethods("Thing", "old"))
	assert.Len(t, s.SearchReceiverMethods("Thing", "new"), 1)

	s.DeleteDocument("app.c3")
	assert.Empty(t, s.SearchReceiverMethods("Thing", "new"))
}

func TestProjectStateReceiverMethodIndexRetaggedOnRename(t *testing.T) {
	s := NewProjectState(commonlog.MockLogger{}, option.Some("dummy"), false)
	p := parser.NewParser(commonlog.MockLogger{})
	doc := document.NewDocument("old.c3", `module app;

struct Thing { int value; }
fn void Thing.renamed_method(Thing* self) {}
`)

	s.RefreshDocumentIdentifiers(&doc, &p)
	assert.Len(t, s.SearchReceiverMethods("Thing", "renamed"), 1)

	s.RenameDocument("old.c3", "new.c3")
	assert.Len(t, s.SearchReceiverMethods("Thing", "renamed"), 1)

	s.DeleteDocument("new.c3")
	assert.Empty(t, s.SearchReceiverMethods("Thing", "renamed"))
}

func TestBuildSpeculativeDocumentStateUsesIsolatedUsageAndDiagnostics(t *testing.T) {
	s := NewProjectState(commonlog.MockLogger{}, option.Some("dummy"), false)
	p := parser.NewParser(commonlog.MockLogger{})
	doc := document.NewDocument("app.c3", `module app;

int value = 1;
`)
	s.RefreshDocumentIdentifiers(&doc, &p)
	s.SetDocumentDiagnostics("app.c3", []protocol.Diagnostic{{Message: "real diagnostic"}})

	speculativeDoc := document.NewDocument("app.c3", `module app;

int value = 1;
int _z = 2;
`)
	speculativeState := s.BuildSpeculativeDocumentState(&speculativeDoc, &p)
	speculativeState.GetUsageIndex().DeleteDocument("app.c3")
	speculativeState.SetDocumentDiagnostics("app.c3", []protocol.Diagnostic{{Message: "speculative diagnostic"}})

	assert.NotEmpty(t, s.GetUsageIndex().ResolvedInDocument("app.c3"))
	assert.Equal(t, "real diagnostic", s.GetDocumentDiagnostics()["app.c3"][0].Message)
	assert.Contains(t, speculativeState.GetDocument("app.c3").SourceCode.Text, "_z")
	assert.NotContains(t, s.GetDocument("app.c3").SourceCode.Text, "_z")
}

func TestBuildSpeculativeDocumentStateUsesDocumentLocalIndexOverlay(t *testing.T) {
	s := NewProjectState(commonlog.MockLogger{}, option.Some("dummy"), false)
	p := parser.NewParser(commonlog.MockLogger{})
	appDoc := document.NewDocument("app.c3", `module app;

int old_value;

struct Thing {
	int old_field;
}

fn void Thing.old_method(&self) {}
`)
	externalDoc := document.NewDocument("external.c3", `module external;

int helper_value;

struct Helper {
	int field;
}

fn void Helper.assist(&self) {}
`)
	s.RefreshDocumentIdentifiers(&appDoc, &p)
	s.RefreshDocumentIdentifiers(&externalDoc, &p)

	speculativeDoc := document.NewDocument("app.c3", `module app;

int new_value;

struct Thing {
	int new_field;
}

fn void Thing.new_method(&self) {}
`)
	speculativeState := s.BuildSpeculativeDocumentState(&speculativeDoc, &p)

	assert.Empty(t, speculativeState.SearchByFQN("app::old_value"))
	assert.NotEmpty(t, speculativeState.SearchByFQN("app::new_value"))
	assert.NotEmpty(t, speculativeState.SearchByFQN("external::helper_value"))
	assert.Empty(t, speculativeState.SearchReceiverMethods("Thing", "old"))
	assert.Len(t, speculativeState.SearchReceiverMethods("Thing", "new"), 1)
	assert.Len(t, speculativeState.SearchReceiverMethods("Helper", "assist"), 1)
}

func usageOccurrenceNames(occurrences []usage.Occurrence) []string {
	names := make([]string, 0, len(occurrences))
	for _, occurrence := range occurrences {
		names = append(names, occurrence.Symbol.Name)
	}

	return names
}
