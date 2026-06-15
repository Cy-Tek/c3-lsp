package parser

import (
	"fmt"
	"testing"

	"github.com/pherrymason/c3-lsp/pkg/cast"
	"github.com/pherrymason/c3-lsp/pkg/document"
	"github.com/pherrymason/c3-lsp/pkg/option"
	idx "github.com/pherrymason/c3-lsp/pkg/symbols"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/tliron/commonlog"
)

func createParser() Parser {
	logger := &commonlog.MockLogger{}
	return NewParser(logger)
}

// Helper functions for auto-calculating ranges in tests

// findRange searches for the first occurrence of text in source and returns its range.
// Returns the range where the text appears.
func findRange(source string, text string) idx.Range {
	return findNthRange(source, text, 1)
}

// findNthRange searches for the nth occurrence of text in source (1-indexed).
// Returns idx.Range{} if not found or n is invalid.
func findNthRange(source string, text string, n int) idx.Range {
	if n < 1 {
		return idx.Range{}
	}

	lines := splitLines(source)
	occurrences := 0

	for lineIdx, line := range lines {
		col := 0
		for {
			foundIdx := findInString(line[col:], text)
			if foundIdx == -1 {
				break
			}
			occurrences++
			if occurrences == n {
				startCol := col + foundIdx
				endCol := startCol + len(text)
				return idx.NewRange(uint(lineIdx), uint(startCol), uint(lineIdx), uint(endCol))
			}
			col += foundIdx + 1
		}
	}

	return idx.Range{}
}

// findRangeAfter searches for text that appears after a context string.
// Useful when the same text appears multiple times.
func findRangeAfter(source string, text string, afterContext string) idx.Range {
	contextIdx := findInString(source, afterContext)
	if contextIdx == -1 {
		return idx.Range{}
	}

	afterSource := source[contextIdx+len(afterContext):]
	textIdx := findInString(afterSource, text)
	if textIdx == -1 {
		return idx.Range{}
	}

	// Calculate position in original source
	beforeText := source[:contextIdx+len(afterContext)+textIdx]
	lines := splitLines(beforeText)
	line := uint(len(lines) - 1)
	col := uint(len(lines[len(lines)-1]))

	return idx.NewRange(line, col, line, col+uint(len(text)))
}

func splitLines(s string) []string {
	lines := []string{}
	current := ""
	for _, ch := range s {
		if ch == '\n' {
			lines = append(lines, current)
			current = ""
		} else {
			current += string(ch)
		}
	}
	if current != "" || len(s) > 0 {
		lines = append(lines, current)
	}
	return lines
}

func findInString(s string, substr string) int {
	for i := 0; i <= len(s)-len(substr); i++ {
		if s[i:i+len(substr)] == substr {
			return i
		}
	}
	return -1
}

func TestParses_empty_document(t *testing.T) {
	doc := document.NewDocument("empty", "")
	parser := createParser()

	symbols, _ := parser.ParseSymbols(&doc)

	assert.Equal(t, 0, len(symbols.ModuleIds()))
}

func TestParses_TypedEnums(t *testing.T) {
	docId := "doc"
	source := `
	<* abc *>
	enum Colors:int { RED, BLUE, GREEN }
	fn bool Colors.hasRed(Colors color)
	{}
	`
	doc := document.NewDocument(docId, source)
	parser := createParser()

	t.Run("finds Colors enum identifier", func(t *testing.T) {
		symbols, _ := parser.ParseSymbols(&doc)

		module := symbols.Get("doc")

		assert.NotNil(t, module.Enums["Colors"])
		assert.Equal(t, "Colors", module.Enums["Colors"].GetName())
		assert.Equal(t, "int", module.Enums["Colors"].GetType())
		assert.Same(t, module.Enums["Colors"], module.Children()[0])
	})

	t.Run("reads ranges for enum", func(t *testing.T) {
		symbols, _ := parser.ParseSymbols(&doc)

		scope := symbols.Get("doc")
		enum := scope.Enums["Colors"]

		assert.Equal(t, findRange(source, "enum Colors:int { RED, BLUE, GREEN }"), enum.GetDocumentRange(), "Wrong document rage")
		assert.Equal(t, findRange(source, "Colors"), enum.GetIdRange(), "Wrong identifier range")
	})

	t.Run("finds doc comment", func(t *testing.T) {
		symbols, _ := parser.ParseSymbols(&doc)

		scope := symbols.Get("doc")
		enum := scope.Enums["Colors"]

		assert.Equal(t, "abc", enum.GetDocComment().GetBody())
	})

	t.Run("finds defined enumerators", func(t *testing.T) {
		symbols, _ := parser.ParseSymbols(&doc)

		enum := symbols.Get("doc").Enums["Colors"]

		e := enum.GetEnumerator("RED")
		assert.Equal(t, "RED", e.GetName())
		assert.Equal(t, findRange(source, "RED"), e.GetIdRange())
		assert.Equal(t, "Colors", e.GetEnumName())
		assert.Same(t, enum.Children()[0], e)

		e = enum.GetEnumerator("BLUE")
		assert.Equal(t, "BLUE", e.GetName())
		assert.Equal(t, findRange(source, "BLUE"), e.GetIdRange())
		assert.Equal(t, "Colors", e.GetEnumName())
		assert.Same(t, enum.Children()[1], e)

		e = enum.GetEnumerator("GREEN")
		assert.Equal(t, "GREEN", e.GetName())
		assert.Equal(t, findRange(source, "GREEN"), e.GetIdRange())
		assert.Equal(t, "Colors", e.GetEnumName())
		assert.Same(t, enum.Children()[2], e)
	})

	t.Run("associate values >= v0.6.0", func(t *testing.T) {
		source := `
		enum State : int (String state_desc, bool active)
		{
			PENDING = {"pending start", false},
			RUNNING = {"running", true},
			TERMINATED = {"ended", false}
		}`
		doc := document.NewDocument("ass.c3", source)
		parser := createParser()

		symbols, _ := parser.ParseSymbols(&doc)

		scope := symbols.Get("ass")
		assert.NotNil(t, scope.Enums["State"])
		enum := scope.Enums["State"]
		enumerators := enum.GetEnumerators()

		assert.Len(t, enumerators, 3, "Missing enumerators")

		expectedAssocValues := []struct {
			type_ string
			name  string
		}{
			{
				type_: "String",
				name:  "state_desc",
			},
			{
				type_: "bool",
				name:  "active",
			},
		}

		t.Run("GetAssociatedValues", func(t *testing.T) {
			assocs := enum.GetAssociatedValues()
			assert.Equal(t, len(expectedAssocValues), len(assocs))
			for i, assoc := range assocs {
				assocIndex := fmt.Sprintf("Associated value #%d", i)
				expected := expectedAssocValues[i]
				assert.Equal(t, expected.name, assoc.GetName(), assocIndex+" didn't match")
				assert.Equal(t, expected.type_, assoc.GetType().GetName(), assocIndex+" didn't match")
			}
		})

		for enum_i, enumerator := range enumerators {
			t.Run(fmt.Sprintf("Enumerator #%d", enum_i), func(t *testing.T) {
				assert.Equal(t, len(expectedAssocValues), len(enumerator.AssociatedValues))
				for i, assoc := range enumerator.AssociatedValues {
					assocIndex := fmt.Sprintf("Associated value #%d", i)
					expected := expectedAssocValues[i]
					assert.Equal(t, expected.name, assoc.GetName(), assocIndex+" didn't match")
					assert.Equal(t, expected.type_, assoc.GetType().GetName(), assocIndex+" didn't match")
				}
			})
		}
	})

	t.Run("associated values >= 0.6.0 without backing type", func(t *testing.T) {
		source := `
		enum State : (String state_desc, bool active)
		{
			PENDING = {"pending start", false},
			RUNNING = {"running", true},
			TERMINATED = {"ended", false}
		}`
		doc := document.NewDocument("ass.c3", source)
		parser := createParser()

		symbols, _ := parser.ParseSymbols(&doc)

		scope := symbols.Get("ass")
		assert.NotNil(t, scope.Enums["State"])
		enum := scope.Enums["State"]
		enumerators := enum.GetEnumerators()

		assert.Len(t, enumerators, 3, "Missing enumerators")

		expectedAssocValues := []struct {
			type_ string
			name  string
		}{
			{
				type_: "String",
				name:  "state_desc",
			},
			{
				type_: "bool",
				name:  "active",
			},
		}

		t.Run("GetAssociatedValues", func(t *testing.T) {
			assocs := enum.GetAssociatedValues()
			assert.Equal(t, len(expectedAssocValues), len(assocs))
			for i, assoc := range assocs {
				assocIndex := fmt.Sprintf("Associated value #%d", i)
				expected := expectedAssocValues[i]
				assert.Equal(t, expected.name, assoc.GetName(), assocIndex+" didn't match")
				assert.Equal(t, expected.type_, assoc.GetType().GetName(), assocIndex+" didn't match")
			}
		})

		for enum_i, enumerator := range enumerators {
			t.Run(fmt.Sprintf("Enumerator #%d", enum_i), func(t *testing.T) {
				assert.Equal(t, len(expectedAssocValues), len(enumerator.AssociatedValues))
				for i, assoc := range enumerator.AssociatedValues {
					assocIndex := fmt.Sprintf("Associated value #%d", i)
					expected := expectedAssocValues[i]
					assert.Equal(t, expected.name, assoc.GetName(), assocIndex+" didn't match")
					assert.Equal(t, expected.type_, assoc.GetType().GetName(), assocIndex+" didn't match")
				}
			})
		}
	})

	t.Run("finds enum method", func(t *testing.T) {
		symbols, _ := parser.ParseSymbols(&doc)

		f := symbols.Get("doc").GetChildrenFunctionByName("Colors.hasRed")
		assert.True(t, f.IsSome())
	})
}

func TestParses_UnTypedEnums(t *testing.T) {
	docId := "doc"
	source := `<*
		abc
	*>
	enum Colors { RED, BLUE, GREEN };`
	doc := document.NewDocument(docId, source)
	parser := createParser()

	t.Run("finds Colors enum identifier", func(t *testing.T) {
		symbols, _ := parser.ParseSymbols(&doc)

		scope := symbols.Get("doc")

		assert.NotNil(t, scope.Enums["Colors"])
		assert.Equal(t, "Colors", scope.Enums["Colors"].GetName())
		assert.Equal(t, "", scope.Enums["Colors"].GetType())
		assert.Same(t, scope.Children()[0], scope.Enums["Colors"])
	})

	t.Run("reads ranges for enum", func(t *testing.T) {
		symbols, _ := parser.ParseSymbols(&doc)

		enum := symbols.Get("doc").Enums["Colors"]
		assert.Equal(t, findRange(source, "enum Colors { RED, BLUE, GREEN }"), enum.GetDocumentRange(), "Wrong document rage")
		assert.Equal(t, findRange(source, "Colors"), enum.GetIdRange(), "Wrong identifier range")
	})

	t.Run("finds doc comment", func(t *testing.T) {
		symbols, _ := parser.ParseSymbols(&doc)

		scope := symbols.Get("doc")
		enum := scope.Enums["Colors"]

		assert.Equal(t, "abc", enum.GetDocComment().GetBody())
	})

	t.Run("finds defined enumerators", func(t *testing.T) {
		symbols, _ := parser.ParseSymbols(&doc)

		enum := symbols.Get("doc").Enums["Colors"]
		e := enum.GetEnumerator("RED")
		assert.Equal(t, "RED", e.GetName())
		assert.Equal(t, findRange(source, "RED"), e.GetIdRange())

		e = enum.GetEnumerator("BLUE")
		assert.Equal(t, "BLUE", e.GetName())
		assert.Equal(t, findRange(source, "BLUE"), e.GetIdRange())

		e = enum.GetEnumerator("GREEN")
		assert.Equal(t, "GREEN", e.GetName())
		assert.Equal(t, findRange(source, "GREEN"), e.GetIdRange())
	})
}

func TestParse_fault(t *testing.T) {
	docId := "doc"
	source := `<* docs *>
	faultdef IO_ERROR, PARSE_ERROR;
	`

	doc := document.NewDocument(docId, source)
	parser := createParser()

	t.Run("finds Fault identifier", func(t *testing.T) {
		symbols, _ := parser.ParseSymbols(&doc)

		scope := symbols.Get("doc")
		if scope == nil {
			t.Fatalf("scope is nil")
		}
		if !assert.Equal(t, len(scope.Faults), 1) {
			return
		}
		assert.NotNil(t, scope.Faults[0], "faults: %v", scope.Faults)
		assert.Equal(t, "", scope.Faults[0].GetName())
		assert.Equal(t, "", scope.Faults[0].GetType())
		assert.Same(t, scope.Children()[0], scope.Faults[0])
	})

	t.Run("reads ranges for fault", func(t *testing.T) {
		symbols, _ := parser.ParseSymbols(&doc)

		found := symbols.Get("doc").Faults[0]
		assert.Equal(t, findRange(source, "faultdef IO_ERROR, PARSE_ERROR;"), found.GetDocumentRange(), "Wrong document rage")
		assert.Equal(t, idx.NewRange(0, 0, 0, 0), found.GetIdRange(), "Wrong identifier range")
	})

	t.Run("finds doc comment", func(t *testing.T) {
		symbols, _ := parser.ParseSymbols(&doc)

		fault := symbols.Get("doc").Faults[0]

		assert.Equal(t, "docs", fault.GetDocComment().GetBody())
	})

	t.Run("finds defined fault constants", func(t *testing.T) {
		symbols, _ := parser.ParseSymbols(&doc)

		fault := symbols.Get("doc").Faults[0]
		e := fault.GetConstant("IO_ERROR")
		assert.Equal(t, "IO_ERROR", e.GetName())
		ioErrorRange := findRange(source, "IO_ERROR")
		assert.Equal(t, ioErrorRange, e.GetIdRange())
		assert.Equal(t, ioErrorRange, e.GetDocumentRange())
		assert.Equal(t, "", e.GetFaultName())
		assert.Same(t, fault.Children()[0], e)

		e = fault.GetConstant("PARSE_ERROR")
		assert.Equal(t, "PARSE_ERROR", e.GetName())
		parseErrorRange := findRange(source, "PARSE_ERROR")
		assert.Equal(t, parseErrorRange, e.GetIdRange())
		assert.Equal(t, parseErrorRange, e.GetDocumentRange())
		assert.Equal(t, "", e.GetFaultName())
		assert.Same(t, fault.Children()[1], e)
	})
}

func TestParse_interface(t *testing.T) {
	module := "x"
	docId := "doc"
	source := `<* docs *>
	interface MyName
	{
		fn String method();
	};`

	doc := document.NewDocument(docId, source)
	parser := createParser()

	t.Run("finds interface", func(t *testing.T) {
		symbols, _ := parser.ParseSymbols(&doc)

		expected := idx.NewInterfaceBuilder("MyName", module, doc.URI).
			Build()

		module := symbols.Get("doc")
		interfac := module.Interfaces["MyName"]
		assert.NotNil(t, interfac)
		assert.Same(t, module.Children()[0], interfac)

		assert.Equal(t, expected.GetName(), interfac.GetName())
	})

	t.Run("reads ranges for interface", func(t *testing.T) {
		symbols, _ := parser.ParseSymbols(&doc)

		found := symbols.Get("doc").Interfaces["MyName"]
		assert.Equal(t, idx.NewRange(1, 1, 4, 2), found.GetDocumentRange(), "Wrong document rage")
		assert.Equal(t, findRange(source, "MyName"), found.GetIdRange(), "Wrong identifier range")
	})

	t.Run("finds doc comment", func(t *testing.T) {
		symbols, _ := parser.ParseSymbols(&doc)

		found := symbols.Get("doc").Interfaces["MyName"]
		assert.Equal(t, "docs", found.GetDocComment().GetBody())
	})

	t.Run("finds defined methods in interface", func(t *testing.T) {
		symbols, _ := parser.ParseSymbols(&doc)

		module := symbols.Get("doc")
		_interface := module.Interfaces["MyName"]
		m := _interface.GetMethod("method")
		assert.Equal(t, "method", m.GetName())
		assert.Equal(t, "String", m.GetReturnType().GetName())
		assert.Equal(t, findRange(source, "method"), m.GetIdRange())
		assert.Equal(t, module.Children()[0], _interface)
	})
}

func TestExtractSymbols_finds_definition(t *testing.T) {
	source := `module mod;
	<* docs *>
	alias Kilo = int;
	alias KiloPtr = Kilo*;
	alias MyFunction = fn void (Allocator*, JSONRPCRequest*, JSONRPCResponse*);
	alias MyMap = HashMap{String, Feature};
	alias Camera = raylib::Camera;

	int global_var = 10;
	const int MY_CONST = 5;
	macro @ad(; @body) { @body(); }
	fn void a() {}

	alias func = a{String};
	alias aliased_global = global_var;
	alias CONST_ALIAS = MY_CONST;
	alias @macro_alias = @a;
	`
	// TODO: Missing def different definition examples. See parser.nodeToDef
	mod := "mod"
	doc := document.NewDocument("x", source)
	parser := createParser()

	symbols, _ := parser.ParseSymbols(&doc)
	module := symbols.Get(mod)

	expectedDefKilo := idx.NewDefBuilder("Kilo", mod, doc.URI).
		WithResolvesToType(
			idx.NewType(true, "int", 0, false, false, option.None[int](), "mod"),
		).
		WithIdentifierRange(2, 7, 2, 11).
		WithDocumentRange(2, 1, 2, 18).
		Build()
	setExpectedModuleDeclaration(expectedDefKilo, module)
	expectedDefKilo.SetDocComment(cast.ToPtr(idx.NewDocComment("docs")))
	assert.Equal(t, expectedDefKilo, module.Defs["Kilo"])
	assert.Same(t, module.Children()[0], module.Defs["Kilo"])

	expectedDefKiloPtr := idx.NewDefBuilder("KiloPtr", mod, doc.URI).
		WithResolvesToType(
			idx.NewType(false, "Kilo", 1, false, false, option.None[int](), "mod"),
		).
		WithIdentifierRange(3, 7, 3, 14).
		WithDocumentRange(3, 1, 3, 23).
		Build()
	setExpectedModuleDeclaration(expectedDefKiloPtr, module)
	assert.Equal(t, expectedDefKiloPtr, module.Defs["KiloPtr"])
	assert.Same(t, module.Children()[1], module.Defs["KiloPtr"])

	expectedDefFunction := idx.NewDefBuilder("MyFunction", mod, doc.URI).
		WithResolvesTo("fn void (Allocator*, JSONRPCRequest*, JSONRPCResponse*)").
		WithIdentifierRange(4, 7, 4, 17).
		WithDocumentRange(4, 1, 4, 76).
		Build()
	setExpectedModuleDeclaration(expectedDefFunction, module)

	assert.Equal(t, expectedDefFunction, module.Defs["MyFunction"])
	assert.Same(t, module.Children()[2], module.Defs["MyFunction"])

	expectedDefTypeWithGenerics := idx.NewDefBuilder("MyMap", mod, doc.URI).
		WithResolvesToType(
			idx.NewTypeWithGeneric(
				false,
				false,
				"HashMap",
				0,
				[]idx.Type{
					idx.NewType(false, "String", 0, false, false, option.None[int](), "mod"),
					idx.NewType(false, "Feature", 0, false, false, option.None[int](), "mod"),
				}, "mod"),
		).
		WithIdentifierRange(5, 7, 5, 12).
		WithDocumentRange(5, 1, 5, 40).
		Build()
	setExpectedModuleDeclaration(expectedDefTypeWithGenerics, module)

	assert.Equal(t, expectedDefTypeWithGenerics, module.Defs["MyMap"])
	assert.Same(t, module.Children()[3], module.Defs["MyMap"])

	expectedDefTypeWithModulePath := idx.NewDefBuilder("Camera", mod, doc.URI).
		WithResolvesToType(
			idx.NewType(false, "Camera", 0, false, false, option.None[int](), "raylib"),
		).
		WithIdentifierRange(6, 7, 6, 13).
		WithDocumentRange(6, 1, 6, 31).
		Build()
	setExpectedModuleDeclaration(expectedDefTypeWithModulePath, module)

	assert.Equal(t, expectedDefTypeWithModulePath, module.Defs["Camera"])
	assert.Same(t, module.Children()[4], module.Defs["Camera"])

	expectedDefTypeAliasingToFunc := idx.NewDefBuilder("func", mod, doc.URI).
		WithResolvesTo("a{String}").
		WithIdentifierRange(13, 7, 13, 11).
		WithDocumentRange(13, 1, 13, 24).
		Build()
	setExpectedModuleDeclaration(expectedDefTypeAliasingToFunc, module)

	assert.Equal(t, expectedDefTypeAliasingToFunc, module.Defs["func"])
	assert.Same(t, module.Children()[7], module.Defs["func"])

	expectedDefTypeAliasingToGlobalVar := idx.NewDefBuilder("aliased_global", mod, doc.URI).
		WithResolvesTo("global_var").
		WithIdentifierRange(14, 7, 14, 21).
		WithDocumentRange(14, 1, 14, 35).
		Build()
	setExpectedModuleDeclaration(expectedDefTypeAliasingToGlobalVar, module)

	assert.Equal(t, expectedDefTypeAliasingToGlobalVar, module.Defs["aliased_global"])
	assert.Same(t, module.Children()[8], module.Defs["aliased_global"])

	expectedDefTypeAliasingToConst := idx.NewDefBuilder("CONST_ALIAS", mod, doc.URI).
		WithResolvesTo("MY_CONST").
		WithIdentifierRange(15, 7, 15, 18).
		WithDocumentRange(15, 1, 15, 30).
		Build()
	setExpectedModuleDeclaration(expectedDefTypeAliasingToConst, module)

	assert.Equal(t, expectedDefTypeAliasingToConst, module.Defs["CONST_ALIAS"])
	assert.Same(t, module.Children()[9], module.Defs["CONST_ALIAS"])

	expectedDefTypeAliasingToMacro := idx.NewDefBuilder("@macro_alias", mod, doc.URI).
		WithResolvesTo("@a").
		WithIdentifierRange(16, 7, 16, 19).
		WithDocumentRange(16, 1, 16, 25).
		Build()
	setExpectedModuleDeclaration(expectedDefTypeAliasingToMacro, module)

	assert.Equal(t, expectedDefTypeAliasingToMacro, module.Defs["@macro_alias"])
	assert.Same(t, module.Children()[10], module.Defs["@macro_alias"])
}

func TestExtractSymbols_finds_definition_for_function_alias_with_named_parameters(t *testing.T) {
	source := `module lua;
alias CFunction = fn int(State* state);
const OK = 0;
extern fn State* newstate(CFunction f, void* ud) @cname("lua_newstate");
extern fn void close(State* state) @cname("lua_close");
`
	doc := document.NewDocument("lua.c3i", source)
	parser := createParser()

	symbols, _ := parser.ParseSymbols(&doc)
	module := symbols.Get("lua")

	assert.Contains(t, module.Defs, "CFunction")
	assert.Contains(t, module.Variables, "OK")
	newstate := module.GetChildrenFunctionByName("newstate")
	assert.True(t, newstate.IsSome(), "newstate extern function was not found")
	close := module.GetChildrenFunctionByName("close")
	assert.True(t, close.IsSome(), "close extern function was not found")
}

func TestExtractSymbols_finds_distinct(t *testing.T) {
	source := `module mod;
	<* docs *>
	typedef Kilo = int;
	typedef KiloPtr = Kilo*;
	typedef MyMap = HashMap{String, Feature};
	typedef Camera = raylib::Camera;
	`
	mod := "mod"
	doc := document.NewDocument("x", source)
	parser := createParser()

	symbols, _ := parser.ParseSymbols(&doc)
	module := symbols.Get(mod)

	expectedDistinctKilo := idx.NewDistinctBuilder("Kilo", mod, doc.URI).
		WithInline(false).
		WithBaseType(
			idx.NewType(true, "int", 0, false, false, option.None[int](), "mod"),
		).
		WithIdentifierRange(2, 9, 2, 13).
		WithDocumentRange(2, 1, 2, 20).
		Build()
	setExpectedModuleDeclaration(expectedDistinctKilo, module)
	expectedDistinctKilo.SetDocComment(cast.ToPtr(idx.NewDocComment("docs")))
	assert.Equal(t, expectedDistinctKilo, module.Distincts["Kilo"])
	assert.Same(t, module.Children()[0], module.Distincts["Kilo"])

	expectedDistinctKiloPtr := idx.NewDistinctBuilder("KiloPtr", mod, doc.URI).
		WithInline(false).
		WithBaseType(
			idx.NewType(false, "Kilo", 1, false, false, option.None[int](), "mod"),
		).
		WithIdentifierRange(3, 9, 3, 16).
		WithDocumentRange(3, 1, 3, 25).
		Build()
	setExpectedModuleDeclaration(expectedDistinctKiloPtr, module)
	assert.Equal(t, expectedDistinctKiloPtr, module.Distincts["KiloPtr"])
	assert.Same(t, module.Children()[1], module.Distincts["KiloPtr"])

	expectedDistinctTypeWithGenerics := idx.NewDistinctBuilder("MyMap", mod, doc.URI).
		WithInline(false).
		WithBaseType(
			idx.NewTypeWithGeneric(
				false,
				false,
				"HashMap",
				0,
				[]idx.Type{
					idx.NewType(false, "String", 0, false, false, option.None[int](), "mod"),
					idx.NewType(false, "Feature", 0, false, false, option.None[int](), "mod"),
				}, "mod"),
		).
		WithIdentifierRange(4, 9, 4, 14).
		WithDocumentRange(4, 1, 4, 42).
		Build()
	setExpectedModuleDeclaration(expectedDistinctTypeWithGenerics, module)

	assert.Equal(t, expectedDistinctTypeWithGenerics, module.Distincts["MyMap"])
	assert.Same(t, module.Children()[2], module.Distincts["MyMap"])

	expectedDistinctTypeWithModulePath := idx.NewDistinctBuilder("Camera", mod, doc.URI).
		WithInline(false).
		WithBaseType(
			idx.NewType(false, "Camera", 0, false, false, option.None[int](), "raylib"),
		).
		WithIdentifierRange(5, 9, 5, 15).
		WithDocumentRange(5, 1, 5, 33).
		Build()
	setExpectedModuleDeclaration(expectedDistinctTypeWithModulePath, module)

	assert.Equal(t, expectedDistinctTypeWithModulePath, module.Distincts["Camera"])
	assert.Same(t, module.Children()[3], module.Distincts["Camera"])
}

func TestExtractSymbols_finds_distinct_with_inline(t *testing.T) {
	source := `module mod;
	<* docs *>
	typedef Kilo = inline int;
	typedef KiloPtr = inline Kilo*;
	typedef MyMap = inline HashMap{String, Feature};
	typedef Camera = inline raylib::Camera;
	`
	mod := "mod"
	doc := document.NewDocument("x", source)
	parser := createParser()

	symbols, _ := parser.ParseSymbols(&doc)
	module := symbols.Get(mod)

	expectedDistinctKilo := idx.NewDistinctBuilder("Kilo", mod, doc.URI).
		WithInline(true).
		WithBaseType(
			idx.NewType(true, "int", 0, false, false, option.None[int](), "mod"),
		).
		WithIdentifierRange(2, 9, 2, 13).
		WithDocumentRange(2, 1, 2, 27).
		Build()
	setExpectedModuleDeclaration(expectedDistinctKilo, module)
	expectedDistinctKilo.SetDocComment(cast.ToPtr(idx.NewDocComment("docs")))
	assert.Equal(t, expectedDistinctKilo, module.Distincts["Kilo"])
	assert.Same(t, module.Children()[0], module.Distincts["Kilo"])

	expectedDistinctKiloPtr := idx.NewDistinctBuilder("KiloPtr", mod, doc.URI).
		WithInline(true).
		WithBaseType(
			idx.NewType(false, "Kilo", 1, false, false, option.None[int](), "mod"),
		).
		WithIdentifierRange(3, 9, 3, 16).
		WithDocumentRange(3, 1, 3, 32).
		Build()
	setExpectedModuleDeclaration(expectedDistinctKiloPtr, module)
	assert.Equal(t, expectedDistinctKiloPtr, module.Distincts["KiloPtr"])
	assert.Same(t, module.Children()[1], module.Distincts["KiloPtr"])

	expectedDistinctTypeWithGenerics := idx.NewDistinctBuilder("MyMap", mod, doc.URI).
		WithInline(true).
		WithBaseType(
			idx.NewTypeWithGeneric(
				false,
				false,
				"HashMap",
				0,
				[]idx.Type{
					idx.NewType(false, "String", 0, false, false, option.None[int](), "mod"),
					idx.NewType(false, "Feature", 0, false, false, option.None[int](), "mod"),
				}, "mod"),
		).
		WithIdentifierRange(4, 9, 4, 14).
		WithDocumentRange(4, 1, 4, 49).
		Build()
	setExpectedModuleDeclaration(expectedDistinctTypeWithGenerics, module)

	assert.Equal(t, expectedDistinctTypeWithGenerics, module.Distincts["MyMap"])
	assert.Same(t, module.Children()[2], module.Distincts["MyMap"])

	expectedDistinctTypeWithModulePath := idx.NewDistinctBuilder("Camera", mod, doc.URI).
		WithInline(true).
		WithBaseType(
			idx.NewType(false, "Camera", 0, false, false, option.None[int](), "raylib"),
		).
		WithIdentifierRange(5, 9, 5, 15).
		WithDocumentRange(5, 1, 5, 40).
		Build()
	setExpectedModuleDeclaration(expectedDistinctTypeWithModulePath, module)

	assert.Equal(t, expectedDistinctTypeWithModulePath, module.Distincts["Camera"])
	assert.Same(t, module.Children()[3], module.Distincts["Camera"])
}

func TestExtractSymbols_finds_distinct_with_methods(t *testing.T) {
	source := `module mod;
	typedef SuperInt = inline int;

	fn SuperInt SuperInt.addOne(self) {
	    return self + 1;
	}`
	mod := "mod"
	doc := document.NewDocument("x", source)
	parser := createParser()

	symbols, _ := parser.ParseSymbols(&doc)
	module := symbols.Get(mod)

	_, success := module.Distincts["SuperInt"]
	assert.True(t, success)

	f := module.GetChildrenFunctionByName("SuperInt.addOne")
	assert.True(t, f.IsSome())
}

func TestExtractSymbols_find_macro(t *testing.T) {
	/*
		sourceCode := `
		macro void log(LogLevel $level, String format, args...) {
			if (log_level != OFF && $level <= log_level) {
				io::fprintf(&log_file, "[%s] ", $level)!!;
				io::fprintfn(&log_file, format, ...args)!!;
			}
		}`*/
	source := `
	<* docs *>
	macro m(x) {
    	return x + 2;
	}`

	doc := document.NewDocument("docId", source)
	parser := createParser()
	symbols, _ := parser.ParseSymbols(&doc)

	module := symbols.Get("docid")
	fn := module.GetChildrenFunctionByName("m")
	assert.True(t, fn.IsSome())
	assert.Equal(t, "macro m(x)", fn.Get().GetHoverInfo())
	assert.Equal(t, "m", fn.Get().GetName())
	assert.Equal(t, "", fn.Get().GetReturnType().String())
	assert.Equal(t, "x", fn.Get().Variables["x"].GetName())
	assert.Equal(t, "", fn.Get().Variables["x"].GetType().String())
	assert.Equal(t, "docs", fn.Get().GetDocComment().GetBody())
	assert.Same(t, module.NestedScopes()[0], fn.Get())
}

func TestExtractSymbols_find_macro_with_return_type(t *testing.T) {
	/*
		sourceCode := `
		macro void log(LogLevel $level, String format, args...) {
			if (log_level != OFF && $level <= log_level) {
				io::fprintf(&log_file, "[%s] ", $level)!!;
				io::fprintfn(&log_file, format, ...args)!!;
			}
		}`*/
	source := `
	<* docs *>
	macro int m(int x) {
    	return x + 2;
	}`

	doc := document.NewDocument("docId", source)
	parser := createParser()
	symbols, _ := parser.ParseSymbols(&doc)

	module := symbols.Get("docid")
	fn := module.GetChildrenFunctionByName("m")
	assert.True(t, fn.IsSome())
	assert.Equal(t, "macro int m(int x)", fn.Get().GetHoverInfo())
	assert.Equal(t, "m", fn.Get().GetName())
	assert.Equal(t, "int", fn.Get().GetReturnType().String())
	assert.Equal(t, "x", fn.Get().Variables["x"].GetName())
	assert.Equal(t, "int", fn.Get().Variables["x"].GetType().String())
	assert.Equal(t, "docs", fn.Get().GetDocComment().GetBody())
	assert.Same(t, module.NestedScopes()[0], fn.Get())
}

func TestExtractSymbols_handle_invalid_macro_signature(t *testing.T) {
	source := `
	<* docs *>
	macro fn void scary() {

	}`

	doc := document.NewDocument("docId", source)
	parser := createParser()
	symbols, _ := parser.ParseSymbols(&doc)

	module := symbols.Get("docid")
	assert.Empty(t, module.ChildrenFunctions)
	assert.True(t, cast.ToPtr(module.GetChildrenFunctionByName("scary")).IsNone())
	assert.True(t, cast.ToPtr(module.GetChildrenFunctionByName("void")).IsNone())
	assert.True(t, cast.ToPtr(module.GetChildrenFunctionByName("fn")).IsNone())
}

func TestExtractSymbols_find_module(t *testing.T) {
	t.Run("finds anonymous module", func(t *testing.T) {
		source := `int value = 1;`

		doc := document.NewDocument("file name.c3", source)
		parser := createParser()
		symbols, _ := parser.ParseSymbols(&doc)
		fn := symbols.Get("file_name")

		assert.Equal(t, "file_name", fn.GetModuleString(), "Function module is wrong")
	})

	t.Run("finds single module in single file", func(t *testing.T) {
		source := `
	<* docs *>
	module foo;
	int value = 1;
	`

		doc := document.NewDocument("docId", source)
		parser := createParser()
		symbols, _ := parser.ParseSymbols(&doc)

		module := symbols.Get("foo")
		assert.Equal(t, "foo", module.GetModuleString(), "module name is wrong")
		assert.Equal(t, "docs", module.GetDocComment().GetBody(), "module doc comment is wrong")
	})

	t.Run("finds different modules defined in single file", func(t *testing.T) {
		source := `
	<* docs foo *>
	module foo;
	int value = 1;

	<* docs foo2 *>
	module foo2;
	int value = 2;`

		doc := document.NewDocument("docid", source)
		parser := createParser()
		symbols, _ := parser.ParseSymbols(&doc)

		module := symbols.Get("foo")
		assert.Equal(t, "foo", module.GetModuleString(), "module name is wrong")
		assert.Equal(t, "foo", module.GetName(), "module name is wrong")
		assert.Equal(t, "docs foo", module.GetDocComment().GetBody(), "module doc comment is wrong")
		assert.Equal(t, idx.NewRange(2, 1, 6, 1), module.GetDocumentRange(), "Wrong range for foo module")

		module = symbols.Get("foo2")
		assert.Equal(t, "foo2", module.GetModuleString(), "module name is wrong")
		assert.Equal(t, "foo2", module.GetName(), "module name is wrong")
		assert.Equal(t, "docs foo2", module.GetDocComment().GetBody(), "module doc comment is wrong")
		assert.Equal(t, idx.NewRange(6, 1, 7, 15), module.GetDocumentRange(), "Wrong range for foo2 module")
	})

	t.Run("finds named module with attributes", func(t *testing.T) {
		source := `module std::core @if(env::DARWIN) @private;`

		doc := document.NewDocument("filename.c3", source)
		parser := createParser()
		symbols, _ := parser.ParseSymbols(&doc)
		module := symbols.Get("std::core")

		assert.Equal(t, "std::core", module.GetName(), "module name is wrong")
		assert.Equal(t, true, module.IsPrivate(), "module should be marked as private")
	})

	t.Run("module declaration identity separates repeated module declarations", func(t *testing.T) {
		source := `module app;
int first @local;
const int FIRST @local = 1;
struct Thing {}
fn void Thing.first_method(&self) @local {}

module app;
int second @local;`

		doc := document.NewDocument("filename.c3", source)
		parser := createParser()
		symbols, _ := parser.ParseSymbols(&doc)
		modules := symbols.Modules()

		require.Len(t, modules, 2)
		require.NotEmpty(t, modules[0].GetModuleDeclarationID())
		require.NotEmpty(t, modules[1].GetModuleDeclarationID())
		assert.NotEqual(t, modules[0].GetModuleDeclarationID(), modules[1].GetModuleDeclarationID())
		assert.Equal(t, modules[0].GetModuleDeclarationID(), modules[0].Variables["first"].GetModuleDeclarationID())
		assert.Equal(t, modules[0].GetModuleDeclarationID(), modules[0].Variables["FIRST"].GetModuleDeclarationID())
		assert.Equal(t, modules[0].GetModuleDeclarationID(), modules[0].ChildrenFunctions[0].GetModuleDeclarationID())
		assert.Equal(t, modules[1].GetModuleDeclarationID(), modules[1].Variables["second"].GetModuleDeclarationID())
		assert.True(t, modules[0].Variables["first"].IsLocal())
		assert.True(t, modules[0].Variables["FIRST"].IsLocal())
		assert.True(t, modules[0].ChildrenFunctions[0].IsLocal())
		assert.True(t, modules[1].Variables["second"].IsLocal())
	})

	t.Run("module visibility is inherited by child declarations unless overridden", func(t *testing.T) {
		source := `module app @private;
int hidden_global;
int visible_global @public;
struct HiddenStruct {}
struct VisibleStruct @public {}
enum HiddenEnum { A }
enum VisibleEnum @public { B }
constdef HiddenConstDef : int { VALUE = 1 }
constdef VisibleConstDef : int @public { VALUE = 1 }
fn void hidden_function() {}
fn void visible_function() @public {}

module local_app @local;
int local_global;
fn void local_function() {}
fn void public_function() @public {}`

		doc := document.NewDocument("filename.c3", source)
		parser := createParser()
		symbols, _ := parser.ParseSymbols(&doc)

		privateModule := symbols.Get("app")
		assert.True(t, privateModule.Variables["hidden_global"].IsPrivate())
		assert.False(t, privateModule.Variables["visible_global"].IsPrivate())
		assert.False(t, privateModule.Variables["visible_global"].IsLocal())
		assert.True(t, privateModule.Structs["HiddenStruct"].IsPrivate())
		assert.False(t, privateModule.Structs["VisibleStruct"].IsPrivate())
		assert.True(t, privateModule.Enums["HiddenEnum"].IsPrivate())
		assert.False(t, privateModule.Enums["VisibleEnum"].IsPrivate())
		assert.True(t, privateModule.ConstDefs["HiddenConstDef"].IsPrivate())
		assert.False(t, privateModule.ConstDefs["VisibleConstDef"].IsPrivate())
		assert.True(t, privateModule.GetChildrenFunctionByName("hidden_function").Get().IsPrivate())
		assert.False(t, privateModule.GetChildrenFunctionByName("visible_function").Get().IsPrivate())

		localModule := symbols.Get("local_app")
		assert.True(t, localModule.Variables["local_global"].IsLocal())
		assert.True(t, localModule.GetChildrenFunctionByName("local_function").Get().IsLocal())
		assert.False(t, localModule.GetChildrenFunctionByName("public_function").Get().IsLocal())
		assert.False(t, localModule.GetChildrenFunctionByName("public_function").Get().IsPrivate())
	})
}

func TestExtractSymbols_find_imports(t *testing.T) {
	source := `
	module foo;
	import some, other, foo::bar::final;
	import another;
	import another2;
	import hidden @public;
	import hidden::child @public @norecurse;
	int value = 1;
	`

	doc := document.NewDocument("docid", source)
	parser := createParser()
	symbols, _ := parser.ParseSymbols(&doc)

	module := symbols.Get("foo")
	assert.Equal(t, []string{"some", "other", "foo::bar::final", "another", "another2", "hidden", "hidden::child"}, module.Imports)
	require.Len(t, module.ImportDeclarations, 7)
	assert.Equal(t, idx.ImportDeclaration{
		Path:       "hidden",
		Attributes: []string{"@public"},
	}, module.ImportDeclarations[5])
	assert.Equal(t, idx.ImportDeclaration{
		Path:       "hidden::child",
		Attributes: []string{"@public", "@norecurse"},
	}, module.ImportDeclarations[6])
}

func TestExtractSymbols_module_with_generics(t *testing.T) {

	//module std::atomic::types{Type};
	source := `module foo_test<Type1, Type2>;
		struct Foo
		{
			Type1 a;
		}
		fn Type2 test(Type2 b, Foo *foo)
		{
			return foo.a + b;
		}

		module foo::another::deep<Type>;
		int bar = 0;`

	doc := document.NewDocument("docid", source)
	parser := createParser()
	symbols, _ := parser.ParseSymbols(&doc)

	module := symbols.Get("foo_test")
	assert.Equal(t, "foo_test", module.GetName())

	// Generic parameter was found
	generic, ok := module.GenericParameters["Type1"]
	assert.True(t, ok, "genericParams: %v", module.GenericParameters)
	assert.Equal(t, "Type1", generic.GetName())
	type1Range := findRange(source, "Type1")
	assert.Equal(t, type1Range, generic.GetIdRange())
	assert.Equal(t, type1Range, generic.GetDocumentRange())

	// Generic parameter was found
	generic, ok = module.GenericParameters["Type2"]
	assert.True(t, ok)
	assert.Equal(t, "Type2", generic.GetName())
	type2Range := findRange(source, "Type2")
	assert.Equal(t, type2Range, generic.GetIdRange())
	assert.Equal(t, type2Range, generic.GetDocumentRange())

	// Usages of generic parameters are flagged as such
	strukt := module.Structs["Foo"]
	sms := strukt.GetMembers()
	assert.Equal(t, true, sms[0].GetType().IsGenericArgument())

	module = symbols.Get("foo::another::deep")
	assert.Equal(t, "foo::another::deep", module.GetName())
}

// TestExtractSymbols_module_with_C3_08_angle_generics verifies the current C3
// generic module declaration form keeps the same symbol-table behavior as the
// deprecated brace form.
func TestExtractSymbols_module_with_C3_08_angle_generics(t *testing.T) {
	source := `module foo_test <Type1, Type2>;
		struct Foo
		{
			Type1 a;
		}
		fn Type2 test(Type2 b, Foo *foo)
		{
			return foo.a + b;
		}`

	doc := document.NewDocument("docid", source)
	parser := createParser()
	symbols, _ := parser.ParseSymbols(&doc)

	module := symbols.Get("foo_test")
	assert.Equal(t, "foo_test", module.GetName())

	generic, ok := module.GenericParameters["Type1"]
	assert.True(t, ok, "genericParams: %v", module.GenericParameters)
	assert.Equal(t, "Type1", generic.GetName())
	assert.Equal(t, findRange(source, "Type1"), generic.GetIdRange())

	generic, ok = module.GenericParameters["Type2"]
	assert.True(t, ok, "genericParams: %v", module.GenericParameters)
	assert.Equal(t, "Type2", generic.GetName())
	assert.Equal(t, findRange(source, "Type2"), generic.GetIdRange())

	strukt := module.Structs["Foo"]
	sms := strukt.GetMembers()
	assert.True(t, sms[0].GetType().IsGenericArgument())
}

// TestExtractSymbols_constdef indexes C3 0.8 constdef declarations as named
// module symbols with addressable constants for completion and definition.
func TestExtractSymbols_constdef(t *testing.T) {
	source := `module input;
		constdef KeyCode
		{
			UNKNOWN = 0,
			RETURN = 13,
			ESCAPE = 27,
		}`

	doc := document.NewDocument("docid", source)
	parser := createParser()
	symbols, _ := parser.ParseSymbols(&doc)

	module := symbols.Get("input")
	constdef, ok := module.ConstDefs["KeyCode"]
	assert.True(t, ok, "constdefs: %v", module.ConstDefs)
	assert.Equal(t, "KeyCode", constdef.GetName())
	assert.Equal(t, findRange(source, "KeyCode"), constdef.GetIdRange())

	assert.True(t, constdef.HasConstant("UNKNOWN"))
	assert.True(t, constdef.HasConstant("RETURN"))
	assert.True(t, constdef.HasConstant("ESCAPE"))
	assert.Equal(t, findRange(source, "RETURN"), constdef.GetConstant("RETURN").GetIdRange())
}

// TestExtractSymbols_keeps_declarations_after_nextcase guards project indexing
// for lexer-style switch fallthrough functions.
//
// The parser does not need to understand every statement in the function body
// to build a useful symbol surface, but it must recover at the next top-level
// declaration. Otherwise valid declarations after a `nextcase;` branch vanish
// from hover, definition, and completion.
func TestExtractSymbols_keeps_declarations_after_nextcase(t *testing.T) {
	source := `module lexer;

struct Before
{
	int value;
}

fn void scan(char c)
{
	switch (c)
	{
		case '$':
			nextcase;
		default:
			return;
	}
}

struct After
{
	int value;
}`

	doc := document.NewDocument("docid", source)
	parser := createParser()
	parsedSymbols, _ := parser.ParseSymbols(&doc)

	module := parsedSymbols.Get("lexer")
	_, beforeOK := module.Structs["Before"]
	_, afterOK := module.Structs["After"]
	assert.True(t, beforeOK, "before struct should be indexed")
	assert.True(t, afterOK, "structs after nextcase should be indexed: %v", module.Structs)
}

// TestExtractSymbols_keeps_declarations_after_explicit_self_default_param
// guards lexer-style receiver methods such as:
//
//	fn char Lexer.peek(Lexer* self, sz ahead = 0) @inline
//
// Even when a function signature uses an explicit pointer receiver parameter
// and a defaulted argument, later top-level declarations must remain visible to
// project indexing.
func TestExtractSymbols_keeps_declarations_after_explicit_self_default_param(t *testing.T) {
	source := `module lexer;

struct Lexer
{
	String buffer;
	int index;
}

fn bool is_all_upper(String text)
{
	bool has_alpha = false;
	if (text == "_") return false;

	for (usz i = 0; i < text.len; i++)
	{
		char c = text[i];
		if (c >= 'a' && c <= 'z') return false;
		if ((c >= 'A' && c <= 'Z') || c == '_') has_alpha = true;
	}
	return has_alpha;
}

fn char Lexer.peek(Lexer* self, sz ahead = 0) @inline
{
	if (self.index + ahead >= self.buffer.len) return 0;
	return self.buffer[self.index + ahead];
}

struct ContractLexer
{
	Lexer lexer;
}`

	doc := document.NewDocument("docid", source)
	parser := createParser()
	parsedSymbols, _ := parser.ParseSymbols(&doc)

	module := parsedSymbols.Get("lexer")
	_, lexerOK := module.Structs["Lexer"]
	_, contractLexerOK := module.Structs["ContractLexer"]
	assert.True(t, lexerOK, "before struct should be indexed")
	assert.True(t, contractLexerOK, "structs after explicit self/default parameter methods should be indexed: %v", module.Structs)
	assert.Contains(t, functionNames(module.ChildrenFunctions), "Lexer.peek")
}

// functionNames returns the indexed names of functions in declaration order for
// tests that need readable failure output from module.ChildrenFunctions.
func functionNames(functions []*idx.Function) []string {
	names := make([]string, 0, len(functions))
	for _, function := range functions {
		names = append(names, function.GetName())
	}
	return names
}

// TestParser_acceptsC3_08GenericDeclarationForms guards the parser refresh
// against common C3 0.8 generic declarations that do not yet have full symbol
// modeling in the MVP.
func TestParser_acceptsC3_08GenericDeclarationForms(t *testing.T) {
	source := `module generic_forms;

		struct Box <Type>
		{
			Type value;
		}

		fn Type identity(Type value) <Type>
		{
			return value;
		}

		alias IntBox = Box {int};
		alias int_identity = identity {int};`

	doc := document.NewDocument("docid", source)

	assert.False(t, doc.ContextSyntaxTree.RootNode().HasError(), doc.ContextSyntaxTree.RootNode().String())
}
