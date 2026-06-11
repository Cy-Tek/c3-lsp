package parser

import (
	"testing"

	"github.com/pherrymason/c3-lsp/pkg/document"
	idx "github.com/pherrymason/c3-lsp/pkg/symbols"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func assertVariableFound(t *testing.T, name string, symbols idx.Function) {
	_, ok := symbols.Variables[name]
	assert.True(t, ok)
}

func setExpectedModuleDeclaration(symbol interface{ SetModuleDeclarationID(string) }, module *idx.Module) {
	symbol.SetModuleDeclarationID(module.GetModuleDeclarationID())
}

func TestExtractSymbols_find_variables(t *testing.T) {
	source := `
	<* docs *>
	int value = 1;
	char* character;
	<* multidocs *>
	int foo, foo2;
	char[] message;
	char[4] message2;
	fn void test() { int value = 1; }
	fn void test2() { int value, value2; }
	`
	docId := "x"
	doc := document.NewDocument(docId, source)
	parser := createParser()

	t.Run("finds global basic type variable declarations", func(t *testing.T) {
		symbols, pendingToResolve := parser.ParseSymbols(&doc)

		found := symbols.Get("x").Variables["value"]
		assert.Equal(t, "value", found.GetName(), "Variable name")
		assert.Equal(t, "int", found.GetType().String(), "Variable type")
		assert.Equal(t, true, found.GetType().IsBaseTypeLanguage(), "Variable Type should be base type")
		assert.Equal(t, findRange(source, "int value = 1"), found.GetDocumentRange())
		assert.Equal(t, findRange(source, "value"), found.GetIdRange())
		assert.Equal(t, "docs", found.GetDocComment().GetBody(), "Variable docs")
		assert.Equal(t, 0, len(pendingToResolve.GetTypesByModule(docId)), "Basic types should not be registered as pending to resolve.")
	})

	t.Run("finds global pointer variable declarations", func(t *testing.T) {
		symbols, _ := parser.ParseSymbols(&doc)

		found := symbols.Get("x").Variables["character"]
		assert.Equal(t, "character", found.GetName(), "Variable name")
		assert.Equal(t, "char*", found.GetType().String(), "Variable type")
		assert.Equal(t, true, found.GetType().IsBaseTypeLanguage(), "Variable Type should be base type")
		assert.Equal(t, findRange(source, "char* character"), found.GetDocumentRange())
		assert.Equal(t, findRange(source, "character"), found.GetIdRange())
	})

	t.Run("finds global variable collection declarations", func(t *testing.T) {
		symbols, _ := parser.ParseSymbols(&doc)

		found := symbols.Get("x").Variables["message"]
		assert.Equal(t, "message", found.GetName(), "Variable name")
		assert.Equal(t, "char[]", found.GetType().String(), "Variable type")
		assert.Equal(t, true, found.GetType().IsBaseTypeLanguage(), "Variable Type should be base type")
		assert.Equal(t, findRange(source, "char[] message"), found.GetDocumentRange())
		assert.Equal(t, findRange(source, "message"), found.GetIdRange())
	})

	t.Run("finds global variable static collection declarations", func(t *testing.T) {
		symbols, _ := parser.ParseSymbols(&doc)

		found := symbols.Get("x").Variables["message2"]
		assert.Equal(t, "message2", found.GetName(), "Variable name")
		assert.Equal(t, "char[4]", found.GetType().String(), "Variable type")
		assert.Equal(t, true, found.GetType().IsBaseTypeLanguage(), "Variable Type should be base type")
		assert.Equal(t, findRange(source, "char[4] message2"), found.GetDocumentRange())
		assert.Equal(t, findRange(source, "message2"), found.GetIdRange())
	})

	t.Run("finds multiple global variables declared in single sentence", func(t *testing.T) {
		symbols, _ := parser.ParseSymbols(&doc)

		symbol := symbols.Get("x")
		if !assert.NotNil(t, symbol, "Symbol x not found") {
			return
		}
		found := symbol.Variables["foo"]
		if !assert.NotNil(t, found, "Variable foo not found") {
			return
		}
		assert.Equal(t, "foo", found.GetName(), "First Variable name")
		assert.Equal(t, "int", found.GetType().String(), "First Variable type")
		assert.Equal(t, true, found.GetType().IsBaseTypeLanguage(), "Variable Type should be base type")
		assert.Equal(t, findRange(source, "foo"), found.GetIdRange(), "First variable identifier range")
		assert.Equal(t, findRange(source, "int foo, foo2"), found.GetDocumentRange(), "First variable declaration range")
		assert.Equal(t, "multidocs", found.GetDocComment().GetBody())

		found = symbols.Get("x").Variables["foo2"]
		assert.Equal(t, "foo2", found.GetName(), "Second variable name")
		assert.Equal(t, "int", found.GetType().String(), "Second variable type")
		assert.Equal(t, true, found.GetType().IsBaseTypeLanguage(), "Variable Type should be base type")
		assert.Equal(t, findRange(source, "foo2"), found.GetIdRange(), "Second variable identifier range")
		assert.Equal(t, findRange(source, "int foo, foo2"), found.GetDocumentRange(), "Second variable declaration range")
		assert.Equal(t, "multidocs", found.GetDocComment().GetBody())
	})

	t.Run("finds variables declared inside function", func(t *testing.T) {
		symbols, _ := parser.ParseSymbols(&doc)

		function := symbols.Get("x").GetChildrenFunctionByName("test")
		assert.True(t, function.IsSome())

		variable := function.Get().Variables["value"]
		if !assert.NotNil(t, variable, "Couldnt find variable 'value' inside function") {
			return
		}
		assert.Equal(t, "value", variable.GetName(), "variable name")
		assert.Equal(t, "int", variable.GetType().String(), "variable type")
		assert.Equal(t, true, variable.GetType().IsBaseTypeLanguage(), "Variable Type should be base type")
		assert.Equal(t, idx.NewRange(8, 22, 8, 27), variable.GetIdRange(), "variable identifier range")
		assert.Equal(t, idx.NewRange(8, 18, 8, 31), variable.GetDocumentRange(), "variable declaration range")
	})

	t.Run("finds constants declared inside function", func(t *testing.T) {
		source := `module app;

fn void main() {
	const int MAX_FAILURES = 10;
	MAX_FAILURES;
}`
		doc := document.NewDocument("x", source)
		parser := createParser()
		symbols, _ := parser.ParseSymbols(&doc)

		function := symbols.Get("app").GetChildrenFunctionByName("main")
		require.True(t, function.IsSome())

		constant := function.Get().Variables["MAX_FAILURES"]
		require.NotNil(t, constant, "Couldnt find constant 'MAX_FAILURES' inside function")
		assert.Equal(t, "MAX_FAILURES", constant.GetName(), "constant name")
		assert.Equal(t, "int", constant.GetType().String(), "constant type")
		assert.True(t, constant.IsConstant(), "local const should keep constant completion kind")
		assert.Equal(t, idx.NewRange(3, 11, 3, 23), constant.GetIdRange(), "constant identifier range")
		assert.Equal(t, idx.NewRange(3, 1, 3, 28), constant.GetDocumentRange(), "constant declaration range")
	})

	t.Run("finds multiple local variables declared in single sentence", func(t *testing.T) {
		symbols, _ := parser.ParseSymbols(&doc)

		function := symbols.Get("x").GetChildrenFunctionByName("test2")
		assert.True(t, function.IsSome())
		variable := function.Get().Variables["value"]
		assert.Equal(t, "value", variable.GetName(), "First Variable name")
		assert.Equal(t, "int", variable.GetType().String(), "First Variable type")
		assert.Equal(t, true, variable.GetType().IsBaseTypeLanguage(), "Variable Type should be base type")
		assert.Equal(t, idx.NewRange(9, 23, 9, 28), variable.GetIdRange(), "First variable identifier range")
		assert.Equal(t, idx.NewRange(9, 19, 9, 36), variable.GetDocumentRange(), "First variable declaration range")

		variable = function.Get().Variables["value2"]
		assert.Equal(t, "value2", variable.GetName(), "Second variable name")
		assert.Equal(t, "int", variable.GetType().String(), "Second variable type")
		assert.Equal(t, true, variable.GetType().IsBaseTypeLanguage(), "Variable Type should be base type")
		assert.Equal(t, idx.NewRange(9, 30, 9, 36), variable.GetIdRange(), "Second variable identifier range")
		assert.Equal(t, idx.NewRange(9, 19, 9, 36), variable.GetDocumentRange(), "Second variable declaration range")
	})
}

func TestExtractSymbols_find_variables_in_nested_blocks(t *testing.T) {
	t.Run("finds foreach variable declared from collection expression", func(t *testing.T) {
		source := `module app;

typedef ColorBuffer = List{uint};

fn void ColorBuffer.clear_color(&self, uint color) {
	foreach (&pixel : self.entries) {
		*pixel = color;
	}
}`
		doc := document.NewDocument("x", source)
		parser := createParser()
		symbols, _ := parser.ParseSymbols(&doc)

		function := symbols.Get("app").GetChildrenFunctionByName("ColorBuffer.clear_color")
		require.True(t, function.IsSome())

		variable := function.Get().Variables["pixel"]
		require.NotNil(t, variable, "variables: %v", function.Get().Variables)
		assert.Equal(t, "pixel", variable.GetName())
		assert.Equal(t, idx.NewRange(5, 11, 5, 16), variable.GetIdRange())
		assert.Equal(t, idx.NewRange(5, 10, 5, 16), variable.GetDocumentRange())
		require.True(t, variable.HasForeachInfo())
		assert.Equal(t, "self.entries", variable.GetForeachInfo().Get().CollectionExpression)
		assert.Equal(t, idx.NewRange(5, 19, 5, 31), variable.GetForeachInfo().Get().CollectionRange)
		assert.True(t, variable.GetForeachInfo().Get().ByReference)
	})

	t.Run("finds indexed foreach variables and marks only the item as iterable", func(t *testing.T) {
		source := `module app;

fn void visit(int[] values) {
	foreach (i, value : values) {
		value;
	}
}`
		doc := document.NewDocument("x", source)
		parser := createParser()
		symbols, _ := parser.ParseSymbols(&doc)

		function := symbols.Get("app").GetChildrenFunctionByName("visit")
		require.True(t, function.IsSome())

		indexVariable := function.Get().Variables["i"]
		require.NotNil(t, indexVariable, "variables: %v", function.Get().Variables)
		assert.Equal(t, "usz", indexVariable.GetType().String())
		assert.False(t, indexVariable.HasForeachInfo())

		itemVariable := function.Get().Variables["value"]
		require.NotNil(t, itemVariable, "variables: %v", function.Get().Variables)
		require.True(t, itemVariable.HasForeachInfo())
		assert.Equal(t, "values", itemVariable.GetForeachInfo().Get().CollectionExpression)
		assert.False(t, itemVariable.GetForeachInfo().Get().ByReference)
	})

	t.Run("finds variable declared inside while block", func(t *testing.T) {
		source := `fn void test() {
	int top_level = 1;
	while (top_level > 0) {
		int inside_while = 2;
	}
}`
		doc := document.NewDocument("x", source)
		parser := createParser()
		symbols, _ := parser.ParseSymbols(&doc)

		function := symbols.Get("x").GetChildrenFunctionByName("test")
		assert.True(t, function.IsSome())

		assertVariableFound(t, "top_level", *function.Get())
		assertVariableFound(t, "inside_while", *function.Get())
	})

	t.Run("finds variable declared inside for block", func(t *testing.T) {
		source := `fn void test() {
	for (int i = 0; i < 10; i++) {
		int inside_for = 3;
	}
}`
		doc := document.NewDocument("x", source)
		parser := createParser()
		symbols, _ := parser.ParseSymbols(&doc)

		function := symbols.Get("x").GetChildrenFunctionByName("test")
		assert.True(t, function.IsSome())

		assertVariableFound(t, "inside_for", *function.Get())
	})

	t.Run("finds variable declared inside if block", func(t *testing.T) {
		source := `fn void test() {
	if (true) {
		int inside_if = 4;
	}
}`
		doc := document.NewDocument("x", source)
		parser := createParser()
		symbols, _ := parser.ParseSymbols(&doc)

		function := symbols.Get("x").GetChildrenFunctionByName("test")
		assert.True(t, function.IsSome())

		assertVariableFound(t, "inside_if", *function.Get())
	})

	t.Run("finds variable declared inside if-else blocks", func(t *testing.T) {
		source := `fn void test() {
	if (true) {
		int in_if = 1;
	} else {
		int in_else = 2;
	}
}`
		doc := document.NewDocument("x", source)
		parser := createParser()
		symbols, _ := parser.ParseSymbols(&doc)

		function := symbols.Get("x").GetChildrenFunctionByName("test")
		assert.True(t, function.IsSome())

		assertVariableFound(t, "in_if", *function.Get())
		assertVariableFound(t, "in_else", *function.Get())
	})

	t.Run("finds variable declared inside nested blocks (2 levels)", func(t *testing.T) {
		source := `fn void test() {
	while (true) {
		if (true) {
			int deeply_nested = 5;
		}
	}
}`
		doc := document.NewDocument("x", source)
		parser := createParser()
		symbols, _ := parser.ParseSymbols(&doc)

		function := symbols.Get("x").GetChildrenFunctionByName("test")
		assert.True(t, function.IsSome())

		assertVariableFound(t, "deeply_nested", *function.Get())
	})

	t.Run("finds variable declared inside nested blocks (3 levels)", func(t *testing.T) {
		source := `fn void test() {
	while (true) {
		for (int i = 0; i < 10; i++) {
			if (true) {
				int very_deep = 6;
			}
		}
	}
}`
		doc := document.NewDocument("x", source)
		parser := createParser()
		symbols, _ := parser.ParseSymbols(&doc)

		function := symbols.Get("x").GetChildrenFunctionByName("test")
		assert.True(t, function.IsSome())

		assertVariableFound(t, "very_deep", *function.Get())
	})

	t.Run("finds variable declared inside do-while block", func(t *testing.T) {
		source := `fn void test() {
	do {
		int inside_do = 7;
	} while (true);
}`
		doc := document.NewDocument("x", source)
		parser := createParser()
		symbols, _ := parser.ParseSymbols(&doc)

		function := symbols.Get("x").GetChildrenFunctionByName("test")
		assert.True(t, function.IsSome())

		assertVariableFound(t, "inside_do", *function.Get())
	})

	t.Run("finds variable declared inside defer block", func(t *testing.T) {
		source := `fn void test() {
	defer {
		int inside_defer = 8;
	};
}`
		doc := document.NewDocument("x", source)
		parser := createParser()
		symbols, _ := parser.ParseSymbols(&doc)

		function := symbols.Get("x").GetChildrenFunctionByName("test")
		assert.True(t, function.IsSome())

		assertVariableFound(t, "inside_defer", *function.Get())
	})

	t.Run("finds variable declared inside plain nested block", func(t *testing.T) {
		source := `fn void test() {
	{
		int inside_block = 9;
	}
}`
		doc := document.NewDocument("x", source)
		parser := createParser()
		symbols, _ := parser.ParseSymbols(&doc)

		function := symbols.Get("x").GetChildrenFunctionByName("test")
		assert.True(t, function.IsSome())

		assertVariableFound(t, "inside_block", *function.Get())
	})

	t.Run("finds variable declared inside switch case", func(t *testing.T) {
		source := `fn void test() {
	int x = 1;
	switch (x) {
		case 1:
			int inside_case = 10;
		default:
			int inside_default = 11;
	}
}`
		doc := document.NewDocument("x", source)
		parser := createParser()
		symbols, _ := parser.ParseSymbols(&doc)

		function := symbols.Get("x").GetChildrenFunctionByName("test")
		assert.True(t, function.IsSome())

		assertVariableFound(t, "inside_case", *function.Get())
		assertVariableFound(t, "inside_default", *function.Get())
	})
}

func TestExtractSymbols_find_constants(t *testing.T) {

	source := `<* docs *>
	const int A_VALUE = 12;`

	doc := document.NewDocument("docId", source)
	parser := createParser()

	symbols, _ := parser.ParseSymbols(&doc)

	found := symbols.Get("docid").Variables["A_VALUE"]
	assert.Equal(t, "A_VALUE", found.GetName(), "Variable name")
	assert.Equal(t, "int", found.GetType().String(), "Variable type")
	assert.True(t, found.IsConstant())
	assert.Equal(t, idx.NewRange(1, 1, 1, 23), found.GetDocumentRange())
	assert.Equal(t, idx.NewRange(1, 11, 1, 18), found.GetIdRange())
	assert.Equal(t, "docs", found.GetDocComment().GetBody(), "Variable doc comment")
}

func TestExtractSymbols_find_variables_flag_pending_to_resolve(t *testing.T) {
	t.Run("resolves basic type declaration should not flag type as pending to be resolved", func(t *testing.T) {
		source := `int value = 1;`
		docId := "x"
		doc := document.NewDocument(docId, source)
		parser := createParser()
		symbols, pendingToResolve := parser.ParseSymbols(&doc)

		found := symbols.Get(docId).Variables["value"]
		assert.NotNil(t, found)

		assert.Equal(t, 0, len(pendingToResolve.GetTypesByModule(docId)), "Basic types should not be registered as pending to resolve.")
	})
}
