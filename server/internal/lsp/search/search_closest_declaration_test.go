package search

import (
	"fmt"
	"os"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/pherrymason/c3-lsp/internal/lsp/project_state"
	"github.com/pherrymason/c3-lsp/internal/lsp/search_params"
	"github.com/pherrymason/c3-lsp/pkg/document"
	"github.com/pherrymason/c3-lsp/pkg/option"

	idx "github.com/pherrymason/c3-lsp/pkg/symbols"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func readC3File(filePath string) string {
	contentBytes, err := os.ReadFile(filePath)
	if err != nil {
		panic(fmt.Sprintf("Error reading file: %v\n", err))
	}

	// Convierte el slice de bytes a un string
	return string(contentBytes)
}

func TestFindSymbolDeclarationInWorkspace_initializer_bitstruct_member(t *testing.T) {
	state := NewTestState()
	search := NewSearchWithoutLog()

	source, position := parseBodyWithCursor(`module app;

bitstruct WindowFlags : ulong
{
	bool borderless : 4;
	bool resizable : 5;
}

fn void main()
{
	WindowFlags flags = { .bor|||derless };
	}`)
	state.registerDoc("app.c3", source)

	symbolOption := search.FindSymbolDeclarationInWorkspace("app.c3", position, &state.state)

	require.True(t, symbolOption.IsSome(), "bitstruct initializer member should resolve")
	member, ok := symbolOption.Get().(*idx.StructMember)
	require.True(t, ok, "expected bitstruct member, got %T", symbolOption.Get())
	assert.Equal(t, "borderless", member.GetName())
	assert.Equal(t, findRange(source, "borderless"), member.GetIdRange())
}

// A dot-designated member of a cast-typed compound literal, `(Type){ .field }`,
// must resolve to its declaration so hover and go-to-definition work on the
// field, matching the completion inference for the same construct.
func TestFindSymbolDeclarationInWorkspace_initializer_cast_literal_member(t *testing.T) {
	state := NewTestState()
	search := NewSearchWithoutLog()

	source, position := parseBodyWithCursor(`module app;

struct Entity { int id; }
struct TransformComponent
{
	int position;
	int rotation;
}
macro void Entity.addComponent(&self, value) {}

fn void main(Entity tank)
{
	tank.addComponent((TransformComponent) { .pos|||ition = 1 });
}`)
	state.registerDoc("app.c3", source)

	symbolOption := search.FindSymbolDeclarationInWorkspace("app.c3", position, &state.state)

	require.True(t, symbolOption.IsSome(), "cast literal initializer member should resolve")
	member, ok := symbolOption.Get().(*idx.StructMember)
	require.True(t, ok, "expected struct member, got %T", symbolOption.Get())
	assert.Equal(t, "position", member.GetName())
}

func TestFindSymbolDeclarationInWorkspace_concurrentRefreshDoesNotLoseModulePathDefinition(t *testing.T) {
	state := NewTestState()
	search := NewSearchWithoutLog()

	state.registerDoc("sdl3.c3", `module sdl3;

fn void create_window()
{
}`)

	appSource, position := parseBodyWithCursor(`module app;
import sdl3;

fn void render()
{
	sdl3::create_wi|||ndow();
	int body_only = 1;
}`)
	state.registerDoc("app.c3", appSource)

	const iterations = 200
	start := make(chan struct{})
	var wg sync.WaitGroup
	var missed atomic.Int32

	wg.Add(2)
	go func() {
		defer wg.Done()
		<-start

		for i := range iterations {
			nextSource := strings.Replace(appSource, "int body_only = 1;", fmt.Sprintf("int body_only = %d;", i), 1)
			refreshTestDocument(&state, "app.c3", nextSource)
		}
	}()
	go func() {
		defer wg.Done()
		<-start

		for range iterations {
			unlockState := state.state.LockRead()
			symbolOption := search.FindSymbolDeclarationInWorkspace("app.c3", position, &state.state)
			unlockState()
			if symbolOption.IsNone() || symbolOption.Get().GetName() != "create_window" {
				missed.Add(1)
			}
		}
	}()

	close(start)
	wg.Wait()

	assert.Zero(t, missed.Load(), "definition lookup should stay stable during unrelated body-only reparses")
}

func refreshTestDocument(state *TestState, docID string, source string) {
	doc := document.NewDocument(docID, source)
	state.state.RefreshDocumentIdentifiers(&doc, &state.parser)
}

func TestFindSymbolDeclarationInWorkspace_foreach_pointer_item_from_generic_alias_member(t *testing.T) {
	state := NewTestState()
	search := NewSearchWithoutLog()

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

	symbolOption := search.FindSymbolDeclarationInWorkspace("app.c3", position, &state.state)

	require.True(t, symbolOption.IsSome(), "foreach item should resolve")
	variable, ok := symbolOption.Get().(*idx.Variable)
	require.True(t, ok, "expected foreach item variable, got %T", symbolOption.Get())
	assert.Equal(t, "pixel", variable.GetName())
	assert.Equal(t, "uint*", variable.GetType().String())
	assert.Equal(t, idx.NewRange(6, 11, 6, 16), variable.GetIdRange())
}

func TestFindSymbolDeclarationInWorkspace_macroReturnChainMethod(t *testing.T) {
	state := NewTestState()
	search := NewSearchWithoutLog()
	source, position := registerMacroReturnChainFixture(&state, macroReturnChainFixtureSource(
		"return self.get_pool($component_type).get_|||ref(entity.id);",
	))

	symbolOption := search.FindSymbolDeclarationInWorkspace("registry.c3", position, &state.state)

	require.True(t, symbolOption.IsSome(), "get_ref should resolve through the inferred Pool return type")
	function, ok := symbolOption.Get().(*idx.Function)
	require.True(t, ok, "expected Pool.get_ref function, got %T", symbolOption.Get())
	assert.Equal(t, "Pool.get_ref", function.GetName())
	assert.Equal(t, findNthRange(source, "get_ref", 2), function.GetIdRange())
}

func TestFindSymbolDeclarationInWorkspace_aliasReceiverMethodOnResolvedAlias(t *testing.T) {
	state := NewTestState()
	search := NewSearchWithoutLog()
	source, position := registerIndexedSignatureFixture(&state, `module ge2d::ecs;
import std::collections::bitset;

const int MAX_COMPONENTS = 64;
alias Signature = bitset::BitSet{MAX_COMPONENTS};

fn bool Signature.contains_all(&self, Signature other) { return true; }

fn void system_ready()
{
	Signature signature;
	signature.contains_|||all(signature);
}`)

	symbolOption := search.FindSymbolDeclarationInWorkspace("registry.c3", position, &state.state)

	require.True(t, symbolOption.IsSome(), "alias receiver method should resolve through the alias namespace")
	function, ok := symbolOption.Get().(*idx.Function)
	require.True(t, ok, "expected Signature.contains_all function, got %T", symbolOption.Get())
	assert.Equal(t, "Signature.contains_all", function.GetName())
	assert.Equal(t, findNthRange(source, "contains_all", 1), function.GetIdRange())
}

func TestFindSymbolDeclarationInWorkspace_macroReturnInferenceBoundaries(t *testing.T) {
	tests := []struct {
		name       string
		source     string
		wantMethod bool
	}{
		{
			name: "untyped macro returning cast infers cast type",
			source: `module app;

struct Box {}
fn int Box.read(&self) { return 1; }

macro make_box() {
	return (Box*)source;
}

fn void run() {
	make_box().r|||ead();
}`,
			wantMethod: true,
		},
		{
			name: "untyped macro follows nested direct macro call",
			source: `module app;

struct Box {}
fn int Box.read(&self) { return 1; }

macro make_inner_box() {
	return (Box*)source;
}

macro make_box() {
	return make_inner_box();
}

fn void run() {
	make_box().r|||ead();
}`,
			wantMethod: true,
		},
		{
			name: "explicit macro return type wins over inferred body",
			source: `module app;

struct Box {}
fn int Box.read(&self) { return 1; }

macro int make_box() {
	return (Box*)source;
}

fn void run() {
	make_box().r|||ead();
}`,
			wantMethod: false,
		},
		{
			name: "multiple returns do not infer",
			source: `module app;

struct Box {}
struct Other {}
fn int Box.read(&self) { return 1; }

macro make_box() {
	if (ready) return (Box*)source;
	return (Other*)source;
}

fn void run() {
	make_box().r|||ead();
}`,
			wantMethod: false,
		},
		{
			name: "missing return does not infer",
			source: `module app;

struct Box {}
fn int Box.read(&self) { return 1; }

macro make_box() {
	int value = 1;
}

fn void run() {
	make_box().r|||ead();
}`,
			wantMethod: false,
		},
		{
			name: "arbitrary expression return does not infer",
			source: `module app;

struct Box {}
fn int Box.read(&self) { return 1; }

macro make_box() {
	return source;
}

fn void run() {
	make_box().r|||ead();
}`,
			wantMethod: false,
		},
		{
			name: "recursive macro return chain does not hang or infer",
			source: `module app;

struct Box {}
fn int Box.read(&self) { return 1; }

macro make_box() {
	return make_box();
}

fn void run() {
	make_box().r|||ead();
}`,
			wantMethod: false,
		},
	}

	search := NewSearchWithoutLog()
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			state := NewTestState()
			source, position := parseBodyWithCursor(tt.source)
			state.registerDoc("app.c3", source)

			symbolOption := search.FindSymbolDeclarationInWorkspace("app.c3", position, &state.state)
			if !tt.wantMethod {
				if symbolOption.IsSome() {
					t.Fatalf("expected no inferred method, got %T %q", symbolOption.Get(), symbolOption.Get().GetName())
				}
				return
			}

			require.True(t, symbolOption.IsSome(), "expected inferred method")
			function, ok := symbolOption.Get().(*idx.Function)
			require.True(t, ok, "expected function, got %T", symbolOption.Get())
			assert.Equal(t, "Box.read", function.GetName())
		})
	}
}

func TestFindSymbolDeclarationInWorkspace_enumMemberUsesExpectedCallArgumentType(t *testing.T) {
	state := NewTestState()
	search := NewSearchWithoutLog()
	_, position := registerDuplicateEnumCallFixture(&state, duplicateEnumRegistrySource(
		"	r.get_component(TR|||ANSFORM, e);",
	))

	symbolOption := search.FindSymbolDeclarationInWorkspace("registry.c3", position, &state.state)

	require.True(t, symbolOption.IsSome(), "enum member should resolve from call argument type")
	enumerator, ok := symbolOption.Get().(*idx.Enumerator)
	require.True(t, ok, "expected enumerator, got %T", symbolOption.Get())
	assert.Equal(t, "TRANSFORM", enumerator.GetName())
	assert.Equal(t, "ComponentType", enumerator.GetEnumName())
	assert.Equal(t, "ge2d::components", enumerator.GetModuleString())
}

func TestFindSymbolDeclarationsInWorkspace_ambiguousBareEnumMemberReturnsVisibleMatches(t *testing.T) {
	state := NewTestState()
	search := NewSearchWithoutLog()
	_, position := registerDuplicateEnumCallFixture(&state, duplicateEnumRegistrySource(
		"	TR|||ANSFORM;",
	))

	declarations := search.FindSymbolDeclarationsInWorkspace("registry.c3", position, &state.state)

	require.Len(t, declarations, 2)
	enumNames := []string{}
	for _, declaration := range declarations {
		enumerator, ok := declaration.(*idx.Enumerator)
		require.True(t, ok, "expected enumerator, got %T", declaration)
		enumNames = append(enumNames, enumerator.GetModuleString()+"::"+enumerator.GetEnumName())
	}
	assert.ElementsMatch(t, []string{
		"ge2d::components::ComponentType",
		"ge2d::ecs::Component",
	}, enumNames)
}

func TestFindSymbolDeclarationInWorkspace_genericMethodChainResolvesReturnedMember(t *testing.T) {
	state := NewTestState()
	search := NewSearchWithoutLog()

	state.registerDoc(
		"list.c3",
		`module std::collections::list <Type>;

struct List
{
	Type* entries;
}

fn Type? List.last(&self) {}
`,
	)

	source, position := parseBodyWithCursor(`module app;
import std::collections::list;

struct Token
{
	int pos;
	int len;
}

fn void parse()
{
	List{Token} contract_tokens;
	contract_tokens.last().le|||n;
}`)
	state.registerDoc("app.c3", source)

	symbolOption := search.FindSymbolDeclarationInWorkspace("app.c3", position, &state.state)

	require.True(t, symbolOption.IsSome(), "generic method return member should resolve without panicking")
	member, ok := symbolOption.Get().(*idx.StructMember)
	require.True(t, ok, "expected Token.len struct member, got %T", symbolOption.Get())
	assert.Equal(t, "len", member.GetName())
	assert.Equal(t, findNthRange(source, "len", 1), member.GetIdRange())
}

func TestFindSymbolDeclarationInWorkspace_nestedStructMemberAndMethodChains(t *testing.T) {
	state := NewTestState()
	search := NewSearchWithoutLog()

	sourceWithCursors := `module app;

struct Lexer
{
	String buffer;
}

struct ContractLexer
{
	Lexer lexer;
	String description;
}

fn void ContractLexer.init(&self, String contract) {}

fn void parse()
{
	ContractLexer cl;
	cl.in|||it("value");
	cl.lexer.bu@@@ffer;
	cl.de###scription;
}`
	source, initPosition := parseBodyWithCursor(sourceWithCursors)
	bufferSource, bufferPosition := parseBodyWithCursor(strings.Replace(strings.Replace(sourceWithCursors, "|||", "", 1), "@@@", "|||", 1))
	descriptionSource, descriptionPosition := parseBodyWithCursor(strings.Replace(strings.ReplaceAll(strings.Replace(sourceWithCursors, "|||", "", 1), "@@@", ""), "###", "|||", 1))
	source = strings.ReplaceAll(strings.ReplaceAll(source, "@@@", ""), "###", "")
	require.Equal(t, source, strings.ReplaceAll(bufferSource, "###", ""))
	require.Equal(t, source, descriptionSource)
	state.registerDoc("app.c3", source)

	initSymbol := search.FindSymbolDeclarationInWorkspace("app.c3", initPosition, &state.state)
	require.True(t, initSymbol.IsSome(), "receiver method should resolve")
	assert.Equal(t, "ContractLexer.init", initSymbol.Get().GetName())

	bufferSymbol := search.FindSymbolDeclarationInWorkspace("app.c3", bufferPosition, &state.state)
	require.True(t, bufferSymbol.IsSome(), "nested struct member should resolve")
	assert.Equal(t, "buffer", bufferSymbol.Get().GetName())

	descriptionSymbol := search.FindSymbolDeclarationInWorkspace("app.c3", descriptionPosition, &state.state)
	require.True(t, descriptionSymbol.IsSome(), "direct receiver member should resolve")
	assert.Equal(t, "description", descriptionSymbol.Get().GetName())
}

func TestFindSymbolDeclarationInWorkspace_builtinStringLenMember(t *testing.T) {
	state := NewTestState()
	search := NewSearchWithoutLog()

	source, position := parseBodyWithCursor(`module app;

struct Lexer
{
	String buffer;
}

fn void parse()
{
	Lexer lexer;
	lexer.buffer.le|||n;
}`)
	state.registerDoc("app.c3", source)

	symbolOption := search.FindSymbolDeclarationInWorkspace("app.c3", position, &state.state)

	require.True(t, symbolOption.IsSome(), "String.len should resolve as a semantic member")
	member, ok := symbolOption.Get().(*idx.StructMember)
	require.True(t, ok, "expected synthetic len member, got %T", symbolOption.Get())
	assert.Equal(t, "len", member.GetName())
	assert.Equal(t, "usz", member.GetType().String())
	assert.False(t, member.HasSourceCode(), "synthetic builtin member should not claim a source location")
}

func TestFindSymbolDeclarationInWorkspace_builtinStringLenWithIndexedStringType(t *testing.T) {
	state := NewTestState()
	search := NewSearchWithoutLog()

	state.registerDoc("string.c3", `module std::core;

struct String
{
	char* ptr;
}

fn bool String.contains(String self, char c) {}`)

	source, position := parseBodyWithCursor(`module app;

struct Lexer
{
	String buffer;
}

fn void parse()
{
	Lexer lexer;
	lexer.buffer.le|||n;
}`)
	state.registerDoc("app.c3", source)

	symbolOption := search.FindSymbolDeclarationInWorkspace("app.c3", position, &state.state)

	require.True(t, symbolOption.IsSome(), "String.len should resolve even when String has indexed methods")
	member, ok := symbolOption.Get().(*idx.StructMember)
	require.True(t, ok, "expected synthetic len member, got %T", symbolOption.Get())
	assert.Equal(t, "len", member.GetName())
	assert.Equal(t, "usz", member.GetType().String())
}

func TestFindSymbolDeclarationInWorkspace_builtinStringLenThroughNestedIndexedMembers(t *testing.T) {
	state := NewTestState()
	search := NewSearchWithoutLog()

	state.registerDoc("string.c3", `module std::core;

typedef String = inline char[];
fn bool String.contains(String self, char c) {}`)

	state.registerDoc("lexer.c3", `module lexer;

struct Lexer
{
	String buffer;
}

struct ContractLexer
{
	Lexer lexer;
}
`)

	source, position := parseBodyWithCursor(`module app;
import lexer;

fn void parse()
{
	ContractLexer cl;
	int first_at_index = total_inner_len - cl.lexer.buffer.le|||n;
	}`)
	state.registerDoc("app.c3", source)

	symbolOption := search.FindSymbolDeclarationInWorkspace("app.c3", position, &state.state)

	require.True(t, symbolOption.IsSome(), "nested ContractLexer.lexer.buffer.len should resolve")
	member, ok := symbolOption.Get().(*idx.StructMember)
	require.True(t, ok, "expected synthetic len member, got %T", symbolOption.Get())
	assert.Equal(t, "len", member.GetName())
	assert.Equal(t, "usz", member.GetType().String())
}

func TestFindSymbolDeclarationInWorkspace_anonymousUnionSubstructMembers(t *testing.T) {
	state := NewTestState()
	search := NewSearchWithoutLog()

	sourceWithCursors := `module app;

alias NodeArray = Node*[];

struct Node {}

struct TypeExpr
{
	TypeKind kind;
	union
	{
		struct unresolved
		{
			StringID name;
		}

		struct generic
		{
			Node*[] params;
		}

		struct func
		{
			NodeArray params;
		}
	}
}

fn void parse()
{
	TypeExpr* type_target;
	type_target.generic.par|||ams.le$$$n;

	TypeExpr* type_base;
	type_base.unresolved.na@@@me;

	TypeExpr* fn_ptr_type;
	fn_ptr_type.func.params.le###n;
}`
	source, genericParamsPosition := parseBodyWithCursor(sourceWithCursors)
	genericParamsLenSource, genericParamsLenPosition := parseBodyWithCursor(strings.Replace(strings.Replace(sourceWithCursors, "|||", "", 1), "$$$", "|||", 1))
	unresolvedNameSource, unresolvedNamePosition := parseBodyWithCursor(strings.Replace(strings.ReplaceAll(strings.Replace(sourceWithCursors, "|||", "", 1), "$$$", ""), "@@@", "|||", 1))
	funcParamsLenSource, funcParamsLenPosition := parseBodyWithCursor(strings.Replace(strings.ReplaceAll(strings.ReplaceAll(strings.Replace(sourceWithCursors, "|||", "", 1), "$$$", ""), "@@@", ""), "###", "|||", 1))
	source = strings.ReplaceAll(strings.ReplaceAll(strings.ReplaceAll(source, "$$$", ""), "@@@", ""), "###", "")
	require.Equal(t, source, strings.ReplaceAll(strings.ReplaceAll(unresolvedNameSource, "$$$", ""), "###", ""))
	require.Equal(t, source, strings.ReplaceAll(strings.ReplaceAll(genericParamsLenSource, "@@@", ""), "###", ""))
	require.Equal(t, source, funcParamsLenSource)
	state.registerDoc("app.c3", source)

	genericParamsSymbol := search.FindSymbolDeclarationInWorkspace("app.c3", genericParamsPosition, &state.state)
	require.True(t, genericParamsSymbol.IsSome(), "TypeExpr.generic.params should resolve")
	assert.Equal(t, "params", genericParamsSymbol.Get().GetName())

	genericParamsLenSymbol := search.FindSymbolDeclarationInWorkspace("app.c3", genericParamsLenPosition, &state.state)
	require.True(t, genericParamsLenSymbol.IsSome(), "TypeExpr.generic.params.len should resolve")
	assert.Equal(t, "len", genericParamsLenSymbol.Get().GetName())

	unresolvedNameSymbol := search.FindSymbolDeclarationInWorkspace("app.c3", unresolvedNamePosition, &state.state)
	require.True(t, unresolvedNameSymbol.IsSome(), "TypeExpr.unresolved.name should resolve")
	assert.Equal(t, "name", unresolvedNameSymbol.Get().GetName())

	funcParamsLenSymbol := search.FindSymbolDeclarationInWorkspace("app.c3", funcParamsLenPosition, &state.state)
	require.True(t, funcParamsLenSymbol.IsSome(), "TypeExpr.func.params.len should resolve")
	assert.Equal(t, "len", funcParamsLenSymbol.Get().GetName())
}

func TestFindSymbolDeclarationInWorkspace_moduleQualifiedProjectHelpers(t *testing.T) {
	state := NewTestState()
	search := NewSearchWithoutLog()

	state.registerDoc(
		"parser.c3",
		`module parser::parser;

fn ParseResult parse(Workspace* ws, String name, String source) {}
`,
	)
	state.registerDoc(
		"parser_tests.c3",
		`module parser_tests;

fn int count_kind(ModuleSection* section, NodeKind kind) {}
macro Attribute* @attr(AliasDecl* decl, int index) {}
`,
	)

	source, parsePosition := parseBodyWithCursor(`module decl_tests @test;
import parser::parser;
import parser_tests;

fn void alias_declarations_parse()
{
	parser::pa|||rse(null, "name", "");
	parser_tests::count_kind(null, 0);
	parser_tests::@attr(null, 0);
}`)
	state.registerDoc("app.c3", source)

	parseSymbol := search.FindSymbolDeclarationInWorkspace("app.c3", parsePosition, &state.state)
	require.True(t, parseSymbol.IsSome(), "module-qualified parser::parse should resolve")
	assert.Equal(t, "parse", parseSymbol.Get().GetName())

	countKindSymbol := search.FindSymbolDeclarationInWorkspace("app.c3", buildPosition(8, 17), &state.state)
	require.True(t, countKindSymbol.IsSome(), "imported parser_tests::count_kind should resolve")
	assert.Equal(t, "count_kind", countKindSymbol.Get().GetName())

	attrSymbol := search.FindSymbolDeclarationInWorkspace("app.c3", buildPosition(9, 17), &state.state)
	require.True(t, attrSymbol.IsSome(), "imported parser_tests::@attr should resolve")
	assert.Equal(t, "@attr", attrSymbol.Get().GetName())
}

func TestFindSymbolDeclarationInWorkspace_importedImplicitEnumMembers(t *testing.T) {
	state := NewTestState()
	search := NewSearchWithoutLog()

	state.registerDoc("lexer.c3", `module lexer;

enum TokenKind : ushort
{
	IDENT,
	RETURN,
}

struct Token
{
	TokenKind kind;
}`)

	source, returnPosition := parseBodyWithCursor(`module parser::decl;
import lexer;

fn void parse(Token next)
{
	if (next.kind == RET|||URN) {}
	if (next.kind == IDENT) {}
}`)
	identSource, identPosition := parseBodyWithCursor(strings.Replace(source, "IDENT", "IDE|||NT", 1))
	source = strings.Replace(source, "|||", "", 1)
	require.Equal(t, source, identSource)
	state.registerDoc("decl.c3", source)

	returnSymbol := search.FindSymbolDeclarationInWorkspace("decl.c3", returnPosition, &state.state)
	require.True(t, returnSymbol.IsSome(), "imported enum member RETURN should resolve implicitly")
	require.IsType(t, &idx.Enumerator{}, returnSymbol.Get())
	assert.Equal(t, "RETURN", returnSymbol.Get().GetName())

	identSymbol := search.FindSymbolDeclarationInWorkspace("decl.c3", identPosition, &state.state)
	require.True(t, identSymbol.IsSome(), "imported enum member IDENT should resolve implicitly")
	require.IsType(t, &idx.Enumerator{}, identSymbol.Get())
	assert.Equal(t, "IDENT", identSymbol.Get().GetName())
}

func TestFindSymbolDeclarationInWorkspace_stdCoreTestModuleAlias(t *testing.T) {
	state := NewTestState()
	search := NewSearchWithoutLog()
	state.registerDoc(
		"test.c3",
		`module std::core::test;

macro void eq(left, right) {}
macro void ne(left, right) {}
`,
	)
	source, position := parseBodyWithCursor(`module decl_tests @test;

fn void parse()
{
	test::e|||q(1, 1);
}`)
	state.registerDoc("app.c3", source)

	symbol := search.FindSymbolDeclarationInWorkspace("app.c3", position, &state.state)

	require.True(t, symbol.IsSome(), "test::eq should resolve through std::core::test")
	assert.Equal(t, "eq", symbol.Get().GetName())
}

func TestFindSymbolDeclarationInWorkspace_stdCoreTestModuleTokenAlias(t *testing.T) {
	state := NewTestState()
	search := NewSearchWithoutLog()
	state.registerDoc(
		"test.c3",
		`module std::core::test;

macro void eq(left, right) {}
macro void ne(left, right) {}
`,
	)
	source, position := parseBodyWithCursor(`module decl_tests @test;

fn void parse()
{
	te|||st::eq(1, 1);
}`)
	state.registerDoc("app.c3", source)

	symbol := search.FindSymbolDeclarationInWorkspace("app.c3", position, &state.state)

	require.True(t, symbol.IsSome(), "test token should resolve through std::core::test")
	assert.Equal(t, "std::core::test", symbol.Get().GetName())
}

func TestFindSymbolDeclarationInWorkspace_stdCoreMemAllocAlias(t *testing.T) {
	state := NewTestState()
	search := NewSearchWithoutLog()
	state.registerDoc(
		"alloc.c3",
		`module std::core::mem::alloc;

macro clone_slice(Allocator allocator, slice) {}
`,
	)
	source, position := parseBodyWithCursor(`module app;

fn void parse()
{
	alloc::clone_sl|||ice(mem, data);
}`)
	state.registerDoc("app.c3", source)

	symbol := search.FindSymbolDeclarationInWorkspace("app.c3", position, &state.state)

	require.True(t, symbol.IsSome(), "alloc::clone_slice should resolve through std::core::mem::alloc")
	assert.Equal(t, "clone_slice", symbol.Get().GetName())
}

func TestFindSymbolDeclarationInWorkspace_moduleNamespacePrefix(t *testing.T) {
	tests := []struct {
		name     string
		source   string
		expected string
	}{
		{
			name: "std root namespace",
			source: `module app;

import st|||d::collections::list;
`,
			expected: "std",
		},
		{
			name: "std collections namespace",
			source: `module app;

import std::collect|||ions::list;
`,
			expected: "std::collections",
		},
	}

	search := NewSearchWithoutLog()
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			state := NewTestState()
			state.registerDoc("list.c3", `module std::collections::list <Type>;`)
			source, position := parseBodyWithCursor(tt.source)
			state.registerDoc("app.c3", source)

			symbol := search.FindSymbolDeclarationInWorkspace("app.c3", position, &state.state)

			require.True(t, symbol.IsSome(), "namespace prefix should resolve through an indexed child module")
			assert.Equal(t, tt.expected, symbol.Get().GetName())
			assert.True(t, symbol.Get().HasSourceCode(), "namespace prefix should be backed by the child module location")
		})
	}
}

func TestFindSymbolDeclarationInWorkspace_nodeAsTypeExprNarrowsReturnType(t *testing.T) {
	state := NewTestState()
	search := NewSearchWithoutLog()
	state.registerDoc(
		"ast.c3",
		`module parser::ast;

enum NodeKind
{
	TYPE_EXPR,
	VAR_DECL,
}

struct TypeExpr
{
	Unresolved unresolved;
}

struct Unresolved
{
	StringID name;
}

struct Node
{
	TypeExpr type_expr;
	VarDecl var_decl;
}

struct VarDecl
{
	Node* type;
}

macro Node.as(&self, NodeKind $kind) {}
`,
	)
	source, position := parseBodyWithCursor(`module parser::decl;
import parser::ast;

fn void parse(VarDecl* decl)
{
	decl.type.as(TYPE_EXPR).unresolved.na|||me;
}`)
	state.registerDoc("decl.c3", source)

	symbol := search.FindSymbolDeclarationInWorkspace("decl.c3", position, &state.state)

	require.True(t, symbol.IsSome(), "Node.as(TYPE_EXPR) should narrow to TypeExpr before resolving unresolved.name")
	require.IsType(t, &idx.StructMember{}, symbol.Get())
	assert.Equal(t, "name", symbol.Get().GetName())
}

func TestFindSymbolDeclarationInWorkspace_optional_try_alias_has_unwrapped_type(t *testing.T) {
	symbolOption := SearchUnderCursor_ClosestDecl(`module app;

fn void test()
{
	int? optional_value = maybe();
	if (try unwrapped_value = optional_value)
	{
		unwrapped_va|||lue;
	}
}`)

	require.True(t, symbolOption.IsSome(), "try alias should resolve")
	variable, ok := symbolOption.Get().(*idx.Variable)
	require.True(t, ok, "expected variable, got %T", symbolOption.Get())
	assert.Equal(t, "unwrapped_value", variable.GetName())
	assert.Equal(t, "int", variable.GetType().String())
}

func TestFindSymbolDeclarationInWorkspace_optional_catch_alias_has_fault_type(t *testing.T) {
	symbolOption := SearchUnderCursor_ClosestDecl(`module app;

fn void test()
{
	int? optional_value = maybe();
	if (catch excuse = optional_value)
	{
		exc|||use;
	}
}`)

	require.True(t, symbolOption.IsSome(), "catch alias should resolve")
	variable, ok := symbolOption.Get().(*idx.Variable)
	require.True(t, ok, "expected variable, got %T", symbolOption.Get())
	assert.Equal(t, "excuse", variable.GetName())
	assert.Equal(t, "fault", variable.GetType().String())
}

func TestFindSymbolDeclarationInWorkspace_optional_try_condition_unwraps_original_inside_body(t *testing.T) {
	symbolOption := SearchUnderCursor_ClosestDecl(`module app;

fn void test()
{
	int? optional_value = maybe();
	if (try optional_value)
	{
		optional_va|||lue;
	}
}`)

	require.True(t, symbolOption.IsSome(), "try condition variable should resolve")
	variable, ok := symbolOption.Get().(*idx.Variable)
	require.True(t, ok, "expected variable, got %T", symbolOption.Get())
	assert.Equal(t, "optional_value", variable.GetName())
	assert.Equal(t, "int", variable.GetType().String())
}

func TestFindSymbolDeclarationInWorkspace_optional_try_condition_does_not_unwrap_after_body(t *testing.T) {
	symbolOption := SearchUnderCursor_ClosestDecl(`module app;

fn void test()
{
	int? optional_value = maybe();
	if (try optional_value)
	{
		optional_value;
	}
	optional_va|||lue;
}`)

	require.True(t, symbolOption.IsSome(), "optional variable should resolve after try body")
	variable, ok := symbolOption.Get().(*idx.Variable)
	require.True(t, ok, "expected variable, got %T", symbolOption.Get())
	assert.Equal(t, "optional_value", variable.GetName())
	assert.Equal(t, "int?", variable.GetType().String())
}

func TestFindSymbolDeclarationInWorkspace_optional_catch_escape_unwraps_original_after_if(t *testing.T) {
	symbolOption := SearchUnderCursor_ClosestDecl(`module app;

fn void? test()
{
	int? optional_value = maybe();
	if (catch excuse = optional_value)
	{
		return excuse~;
	}
	optional_va|||lue;
}`)

	require.True(t, symbolOption.IsSome(), "catch-handled variable should resolve")
	variable, ok := symbolOption.Get().(*idx.Variable)
	require.True(t, ok, "expected variable, got %T", symbolOption.Get())
	assert.Equal(t, "optional_value", variable.GetName())
	assert.Equal(t, "int", variable.GetType().String())
}

func TestFindSymbolDeclarationInWorkspace_optionalPointerInlineCatchNestedMemberPrefix(t *testing.T) {
	state := NewTestState()
	search := NewSearchWithoutLog()
	_, position := registerRegistryOptionalDescriptorFixture(&state, "\tdescriptor.free(self.allocator, desc|||riptor.)")

	symbolOption := search.FindSymbolDeclarationInWorkspace("registry.c3", position, &state.state)

	require.True(t, symbolOption.IsSome(), "descriptor should resolve inside incomplete nested member access")
	variable, ok := symbolOption.Get().(*idx.Variable)
	require.True(t, ok, "expected variable, got %T", symbolOption.Get())
	assert.Equal(t, "descriptor", variable.GetName())
	assert.Equal(t, "SystemDescriptor*", variable.GetType().String())
}

func TestFindDeepFirst_prefersNearestContainingScopeWhenFunctionRangesOverlap(t *testing.T) {
	module := idx.NewModule("app", "app.c3", idx.NewRange(0, 0, 0, 10), idx.NewRange(0, 0, 90, 1))
	olderFunction := idx.NewFunction(
		"old",
		idx.NewTypeFromString("void", "app"),
		nil,
		"app",
		"app.c3",
		idx.NewRange(5, 8, 5, 11),
		idx.NewRange(5, 0, 90, 1),
	)
	olderDescriptor := idx.NewVariable(
		"descriptor",
		idx.NewTypeFromString("PoolDescriptor*", "app"),
		"app",
		"app.c3",
		idx.NewRange(10, 20, 10, 30),
		idx.NewRange(10, 2, 10, 31),
	)
	olderFunction.AddVariable(&olderDescriptor)
	module.AddFunction(&olderFunction)

	nearestFunction := idx.NewFunction(
		"current",
		idx.NewTypeFromString("void", "app"),
		nil,
		"app",
		"app.c3",
		idx.NewRange(50, 8, 50, 15),
		idx.NewRange(50, 0, 60, 1),
	)
	nearestDescriptor := idx.NewVariable(
		"descriptor",
		idx.NewTypeFromString("SystemDescriptor*", "app"),
		"app",
		"app.c3",
		idx.NewRange(53, 20, 53, 30),
		idx.NewRange(53, 2, 53, 31),
	)
	nearestFunction.AddVariable(&nearestDescriptor)
	module.AddFunction(&nearestFunction)

	result, _ := findDeepFirst(
		"descriptor",
		idx.NewPosition(55, 40),
		module,
		0,
		true,
		search_params.InScope,
	)

	require.NotNil(t, result)
	variable, ok := result.(*idx.Variable)
	require.True(t, ok, "expected variable, got %T", result)
	assert.Equal(t, "SystemDescriptor*", variable.GetType().String())
	assert.Equal(t, nearestDescriptor.GetIdRange(), variable.GetIdRange())
}

func TestFindSymbolDeclarationInWorkspace_prefersLexicalLocalWhenCurrentFunctionIsLost(t *testing.T) {
	state := NewTestState()
	search := NewSearchWithoutLog()
	registrySource, position := registerRegistryOptionalDescriptorFixture(&state, "\tdescriptor.free(self.allocator, desc|||riptor.)")
	unitModules := state.state.GetUnitModulesByDoc("registry.c3")
	require.NotNil(t, unitModules)
	module := unitModules.Get("ge2d::ecs")
	require.NotNil(t, module)

	overWideFunction := idx.NewFunction(
		"Registry.free",
		idx.NewTypeFromString("void", "ge2d::ecs"),
		nil,
		"ge2d::ecs",
		"registry.c3",
		findRange(registrySource, "free"),
		idx.NewRange(0, 0, position.Line+10, 1),
	)
	olderDescriptor := idx.NewVariable(
		"descriptor",
		idx.NewTypeFromString("PoolDescriptor*", "ge2d::ecs"),
		"ge2d::ecs",
		"registry.c3",
		findRange(registrySource, "descriptor"),
		findRange(registrySource, "descriptor"),
	)
	overWideFunction.AddVariable(&olderDescriptor)

	module.ChildrenFunctions = []*idx.Function{&overWideFunction}
	module.NestedScopes_ = []idx.Indexable{&overWideFunction}

	symbolOption := search.FindSymbolDeclarationInWorkspace("registry.c3", position, &state.state)

	require.True(t, symbolOption.IsSome(), "descriptor should resolve from the textual current function")
	variable, ok := symbolOption.Get().(*idx.Variable)
	require.True(t, ok, "expected variable, got %T", symbolOption.Get())
	assert.Equal(t, "descriptor", variable.GetName())
	assert.Equal(t, "SystemDescriptor*", variable.GetType().String())
	assert.Equal(t, findRangeAfter(registrySource, "descriptor", "SystemDescriptor*?"), variable.GetIdRange())
}

func TestFindSymbolDeclarationInWorkspace_optional_catch_without_escape_keeps_original_optional_after_if(t *testing.T) {
	symbolOption := SearchUnderCursor_ClosestDecl(`module app;

fn void test()
{
	int? optional_value = maybe();
	if (catch optional_value)
	{
		optional_value;
	}
	optional_va|||lue;
}`)

	require.True(t, symbolOption.IsSome(), "catch-tested variable should resolve")
	variable, ok := symbolOption.Get().(*idx.Variable)
	require.True(t, ok, "expected variable, got %T", symbolOption.Get())
	assert.Equal(t, "optional_value", variable.GetName())
	assert.Equal(t, "int?", variable.GetType().String())
}

func TestFindSymbolDeclarationInWorkspace_optional_catch_alias_without_escape_keeps_original_optional_after_if(t *testing.T) {
	symbolOption := SearchUnderCursor_ClosestDecl(`module app;

fn void test()
{
	int? optional_value = maybe();
	if (catch excuse = optional_value)
	{
		io::eprintfn("failed: %s", excuse);
	}
	optional_va|||lue;
}`)

	require.True(t, symbolOption.IsSome(), "catch-tested variable should resolve")
	variable, ok := symbolOption.Get().(*idx.Variable)
	require.True(t, ok, "expected variable, got %T", symbolOption.Get())
	assert.Equal(t, "optional_value", variable.GetName())
	assert.Equal(t, "int?", variable.GetType().String())
}

func TestFindSymbolDeclarationInWorkspace_optional_catch_else_unwraps_original_inside_else_body(t *testing.T) {
	symbolOption := SearchUnderCursor_ClosestDecl(`module app;

fn void test()
{
	int? optional_value = maybe();
	if (catch excuse = optional_value)
	{
		io::eprintfn("failed: %s", excuse);
	}
	else
	{
		optional_va|||lue;
	}
}`)

	require.True(t, symbolOption.IsSome(), "catch else variable should resolve")
	variable, ok := symbolOption.Get().(*idx.Variable)
	require.True(t, ok, "expected variable, got %T", symbolOption.Get())
	assert.Equal(t, "optional_value", variable.GetName())
	assert.Equal(t, "int", variable.GetType().String())
}

func TestFindSymbolDeclarationInWorkspace_optional_try_and_chain_unwraps_each_original_inside_body(t *testing.T) {
	source := `module app;

fn void test()
{
	int? first_optional = maybe();
	int? second_optional = maybe();
	if (try first_optional && try second_optional && 5 > 2)
	{
		first_op|||tional;
	}
}`
	firstOption := SearchUnderCursor_ClosestDecl(source)
	require.True(t, firstOption.IsSome(), "first try condition variable should resolve")
	firstVariable, ok := firstOption.Get().(*idx.Variable)
	require.True(t, ok, "expected variable, got %T", firstOption.Get())
	assert.Equal(t, "first_optional", firstVariable.GetName())
	assert.Equal(t, "int", firstVariable.GetType().String())

	secondOption := SearchUnderCursor_ClosestDecl(strings.Replace(source, "first_op|||tional", "second_op|||tional", 1))
	require.True(t, secondOption.IsSome(), "second try condition variable should resolve")
	secondVariable, ok := secondOption.Get().(*idx.Variable)
	require.True(t, ok, "expected variable, got %T", secondOption.Get())
	assert.Equal(t, "second_optional", secondVariable.GetName())
	assert.Equal(t, "int", secondVariable.GetType().String())
}

func TestFindSymbolDeclarationInWorkspace_optional_try_alias_from_function_call_has_return_type(t *testing.T) {
	symbolOption := SearchUnderCursor_ClosestDecl(`module app;

fn int? read_byte()
{
	return 1;
}

fn void test()
{
	if (try byte = read_byte())
	{
		by|||te;
	}
}`)

	require.True(t, symbolOption.IsSome(), "try alias from call should resolve")
	variable, ok := symbolOption.Get().(*idx.Variable)
	require.True(t, ok, "expected variable, got %T", symbolOption.Get())
	assert.Equal(t, "byte", variable.GetName())
	assert.Equal(t, "int", variable.GetType().String())
}

func TestFindSymbolDeclarationInWorkspace_optional_try_alias_from_while_call_has_return_type(t *testing.T) {
	symbolOption := SearchUnderCursor_ClosestDecl(`module app;

struct Token
{
	int kind;
}

struct Lexer {}

fn Token? Lexer.next(&self) {}

fn void test()
{
	Lexer lexer;
	while (try next = lexer.next())
	{
		nex|||t;
	}
}`)

	require.True(t, symbolOption.IsSome(), "while try alias should resolve")
	variable, ok := symbolOption.Get().(*idx.Variable)
	require.True(t, ok, "expected variable, got %T", symbolOption.Get())
	assert.Equal(t, "next", variable.GetName())
	assert.Equal(t, "Token", variable.GetType().String())
}

func TestFindSymbolDeclarationInWorkspace_optional_chained_try_aliases_have_unwrapped_types(t *testing.T) {
	source := `module app;

fn int? read_byte()
{
	return 1;
}

fn void test()
{
	if (try first = read_byte() && try second = read_byte())
	{
		fir|||st;
	}
}`
	firstOption := SearchUnderCursor_ClosestDecl(source)
	require.True(t, firstOption.IsSome(), "first try alias should resolve")
	firstVariable, ok := firstOption.Get().(*idx.Variable)
	require.True(t, ok, "expected variable, got %T", firstOption.Get())
	assert.Equal(t, "first", firstVariable.GetName())
	assert.Equal(t, "int", firstVariable.GetType().String())

	secondOption := SearchUnderCursor_ClosestDecl(strings.Replace(source, "fir|||st", "sec|||ond", 1))
	require.True(t, secondOption.IsSome(), "second try alias should resolve")
	secondVariable, ok := secondOption.Get().(*idx.Variable)
	require.True(t, ok, "expected variable, got %T", secondOption.Get())
	assert.Equal(t, "second", secondVariable.GetName())
	assert.Equal(t, "int", secondVariable.GetType().String())
}

func TestFindSymbolDeclarationInWorkspace_optional_catch_rethrow_unwraps_original_after_if(t *testing.T) {
	symbolOption := SearchUnderCursor_ClosestDecl(`module app;

fn void? test()
{
	int? optional_value = maybe();
	if (catch optional_value)
	{
		optional_value!;
	}
	optional_va|||lue;
}`)

	require.True(t, symbolOption.IsSome(), "catch-rethrown variable should resolve")
	variable, ok := symbolOption.Get().(*idx.Variable)
	require.True(t, ok, "expected variable, got %T", symbolOption.Get())
	assert.Equal(t, "optional_value", variable.GetName())
	assert.Equal(t, "int", variable.GetType().String())
}

func TestFindSymbolDeclarationInWorkspace_optional_catch_unreachable_unwraps_original_after_if(t *testing.T) {
	symbolOption := SearchUnderCursor_ClosestDecl(`module app;

fn void test()
{
	int? optional_value = maybe();
	if (catch optional_value)
	{
		unreachable("unexpected excuse");
	}
	optional_va|||lue;
}`)

	require.True(t, symbolOption.IsSome(), "catch-unreachable variable should resolve")
	variable, ok := symbolOption.Get().(*idx.Variable)
	require.True(t, ok, "expected variable, got %T", symbolOption.Get())
	assert.Equal(t, "optional_value", variable.GetName())
	assert.Equal(t, "int", variable.GetType().String())
}

func TestFindSymbolDeclarationInWorkspace_optional_catch_macro_does_not_unwrap_original(t *testing.T) {
	symbolOption := SearchUnderCursor_ClosestDecl(`module app;

fn void test()
{
	int? optional_value = maybe();
	fault excuse = @catch(optional_value);
	if (excuse)
	{
		excuse;
	}
	optional_va|||lue;
}`)

	require.True(t, symbolOption.IsSome(), "@catch-tested variable should resolve")
	variable, ok := symbolOption.Get().(*idx.Variable)
	require.True(t, ok, "expected variable, got %T", symbolOption.Get())
	assert.Equal(t, "optional_value", variable.GetName())
	assert.Equal(t, "int?", variable.GetType().String())
}

func TestFindSymbolDeclarationInWorkspace_optional_ok_macro_does_not_unwrap_original(t *testing.T) {
	symbolOption := SearchUnderCursor_ClosestDecl(`module app;

fn void test()
{
	int? optional_value = maybe();
	bool result_found = @ok(optional_value);
	if (result_found)
	{
		optional_va|||lue;
	}
}`)

	require.True(t, symbolOption.IsSome(), "@ok-tested variable should resolve")
	variable, ok := symbolOption.Get().(*idx.Variable)
	require.True(t, ok, "expected variable, got %T", symbolOption.Get())
	assert.Equal(t, "optional_value", variable.GetName())
	assert.Equal(t, "int?", variable.GetType().String())
}

func TestFindSymbolDeclarationInWorkspace_optional_fallback_result_uses_declared_regular_type(t *testing.T) {
	symbolOption := SearchUnderCursor_ClosestDecl(`module app;

fn int? foo_may_error()
{
	return 1;
}

fn void test()
{
	int regular_value = foo_may_error() ?? -1;
	regular_va|||lue;
}`)

	require.True(t, symbolOption.IsSome(), "fallback-assigned variable should resolve")
	variable, ok := symbolOption.Get().(*idx.Variable)
	require.True(t, ok, "expected variable, got %T", symbolOption.Get())
	assert.Equal(t, "regular_value", variable.GetName())
	assert.Equal(t, "int", variable.GetType().String())
}

func TestFindSymbolDeclarationInWorkspace_optional_expression_result_uses_declared_optional_type(t *testing.T) {
	symbolOption := SearchUnderCursor_ClosestDecl(`module app;

fn void test()
{
	int? first_optional = 7;
	int? second_optional = first_optional + 1;
	second_op|||tional;
}`)

	require.True(t, symbolOption.IsSome(), "optional expression variable should resolve")
	variable, ok := symbolOption.Get().(*idx.Variable)
	require.True(t, ok, "expected variable, got %T", symbolOption.Get())
	assert.Equal(t, "second_optional", variable.GetName())
	assert.Equal(t, "int?", variable.GetType().String())
}

/*
func initTestEnv() (*project_state.ProjectState, map[string]document.Document) {
	parser := createParser()
	language := project_state.NewProjectState(commonlog.MockLogger{}, option.Some("dummy"), false)

	documents := installDocuments(&language, &parser)

	return &language, documents
}*/

func SearchUnderCursor_ClosestDecl(body string, optionalState ...TestState) option.Option[idx.Indexable] {
	state := NewTestState()
	search := NewSearchWithoutLog()

	if len(optionalState) > 0 {
		state = optionalState[0]
	}

	cursorlessBody, position := parseBodyWithCursor(body)
	state.registerDoc(
		"app.c3",
		cursorlessBody,
	)

	return search.FindSymbolDeclarationInWorkspace("app.c3", position, &state.state)
}

var debugger = NewFindDebugger(true)

func TestLanguage_findClosestSymbolDeclaration_ignores_keywords(t *testing.T) {
	cases := []struct {
		source string
	}{
		{"void"}, {"bool"}, {"char"}, {"double"},
		{"float"}, {"float16"}, {"int128"}, {"ichar"},
		{"int"}, {"iptr"}, {"sz"}, {"long"},
		{"short"}, {"uint128"}, {"uint"}, {"ulong"},
		{"uptr"}, {"ushort"}, {"usz"}, {"float128"},
		{"untypedlist"},
		{"any"}, {"fault"}, {"typeid"}, {"assert"},
		{"asm"}, {"bitstruct"}, {"break"}, {"case"},
		{"catch"}, {"const"}, {"continue"}, {"alias"},
		{"default"}, {"defer"}, {"typedef"}, {"do"},
		{"else"}, {"enum"}, {"extern"}, {"false"},
		{"for"}, {"foreach"}, {"foreach_r"}, {"fn"},
		{"tlocal"}, {"if"}, {"inline"}, {"import"},
		{"macro"}, {"module"}, {"nextcase"}, {"null"},
		{"return"}, {"static"}, {"struct"}, {"switch"},
		{"true"}, {"try"}, {"union"}, {"var"},
		{"while"}, {"attrdef"},
		{"$alignof"}, {"$assert"}, {"$case"}, {"$default"},
		{"$defined"}, {"$echo"}, {"$embed"}, {"$exec"},
		{"$else"}, {"$endfor"}, {"$endforeach"}, {"$endif"},
		{"$endswitch"}, {"$eval"}, {"$error"}, {"$expand"},
		{"$for"}, {"$foreach"}, {"$if"},
		{"$include"}, {"$reflect"},
		{"$stringify"}, {"$switch"}, {"$Typefrom"},
		{"$Typeof"}, {"$vaarg"},
	}
	parser := createParser()
	logger := &MockLogger{
		tracker: make(map[string][]string),
	}
	search := NewSearch(logger, true)
	state := project_state.NewProjectState(logger, option.Some("dummy"), true)

	doc := document.NewDocument("x", "module foo;")
	state.RefreshDocumentIdentifiers(&doc, &parser)

	doc = document.NewDocument("z", "module bar;import foo;")
	state.RefreshDocumentIdentifiers(&doc, &parser)

	for _, tt := range cases {
		t.Run(tt.source, func(t *testing.T) {
			logger.tracker = make(map[string][]string)
			doc := document.NewDocument("y", "module foo;\n"+tt.source)
			state.RefreshDocumentIdentifiers(&doc, &parser)
			position := buildPosition(2, 1) // Cursor at keyword on second line
			symbol := search.FindSymbolDeclarationInWorkspace(doc.URI, position, &state)

			assert.True(t, symbol.IsNone(), fmt.Sprintf("\"%s\" Symbol should not be found", tt.source))
			assert.Equal(t, 1, len(logger.tracker["debug"]))
			assert.Equal(t, "| Ignore because C3 keyword", logger.tracker["debug"][0])
		})
	}
}

func TestLanguage_findClosestSymbolDeclaration_variables(t *testing.T) {
	t.Run("Find global variable definition, with cursor in usage", func(t *testing.T) {
		symbolOption := SearchUnderCursor_ClosestDecl(
			`int number = 0;
			fn void newNumber(){
				int result = n|||umber + 10;
			}`,
		)

		assert.False(t, symbolOption.IsNone(), "Symbol not found")
		symbol := symbolOption.Get()

		variable := symbol.(*idx.Variable)
		assert.Equal(t, "number", symbol.GetName())
		assert.Equal(t, "int", variable.GetType().String())
	})

	t.Run("Find local variable definition, with cursor in same declaration", func(t *testing.T) {
		symbolOption := SearchUnderCursor_ClosestDecl(
			`fn void newNumber(){
				int n|||umber;
			}`,
		)

		assert.False(t, symbolOption.IsNone(), "Symbol not found")
		symbol := symbolOption.Get()

		variable := symbol.(*idx.Variable)
		assert.Equal(t, "number", symbol.GetName())
		assert.Equal(t, "int", variable.GetType().String())
	})

	t.Run("Find local variable definition from usage", func(t *testing.T) {
		symbolOption := SearchUnderCursor_ClosestDecl(
			`fn Emu newEmulator(){
				Emu emulator;
				e|||mulator = 2;
			}`,
		)

		assert.False(t, symbolOption.IsNone(), "Symbol not found")
		symbol := symbolOption.Get()

		variable := symbol.(*idx.Variable)
		assert.Equal(t, "emulator", symbol.GetName())
		assert.Equal(t, "Emu", variable.GetType().String())
	})

	t.Run("Should find the right element when there is a different element with the same name up in the scope", func(t *testing.T) {
		symbolOption := SearchUnderCursor_ClosestDecl(
			`char ambiguousVariable = 'C';
			fn void main() {
				int a|||mbiguousVariable = 3;
			}`,
		)

		assert.False(t, symbolOption.IsNone(), "Symbol not found")
		symbol := symbolOption.Get()

		variable := symbol.(*idx.Variable)
		assert.Equal(t, "ambiguousVariable", symbol.GetName())
		assert.Equal(t, "int", variable.GetType().String())
	})

	t.Run("Find local variable definition in function arguments", func(t *testing.T) {
		symbolOption := SearchUnderCursor_ClosestDecl(
			`fn void run(int tick) {
				t|||ick = tick + 3;
			}`,
		)

		assert.True(t, symbolOption.IsSome(), "Element not found")

		variable := symbolOption.Get().(*idx.Variable)
		assert.Equal(t, "tick", symbolOption.Get().GetName())
		assert.Equal(t, "int", variable.GetType().String())
	})
}

// Tests related to structs:
func TestLanguage_findClosestSymbolDeclaration_structs(t *testing.T) {
	t.Run("Should find struct declaration in variable declaration", func(t *testing.T) {
		symbolOption := SearchUnderCursor_ClosestDecl(
			`struct Emu {
				bool a;
			}
			fn void main() {
				E|||mu emulator;
			}`,
		)

		assert.False(t, symbolOption.IsNone(), "Symbol not found")
		symbol := symbolOption.Get()

		_struct := symbol.(*idx.Struct)
		assert.Equal(t, "Emu", _struct.GetName())
	})

	t.Run("Should find struct declaration in function return type", func(t *testing.T) {
		symbolOption := SearchUnderCursor_ClosestDecl(
			`struct Emu {
				bool a;
			}
			fn E|||mu main() {
				Emu emulator;
			}`,
		)

		assert.False(t, symbolOption.IsNone(), "Symbol not found")
		symbol := symbolOption.Get()
		_struct := symbol.(*idx.Struct)
		assert.Equal(t, "Emu", _struct.GetName())
	})

	t.Run("Should find interface struct is implementing", func(t *testing.T) {
		symbolOption := SearchUnderCursor_ClosestDecl(
			`interface EmulatorConsole
			{
				fn void run();
			}
			struct Emu (|||EmulatorConsole) {
				bool a;
			}`,
		)

		assert.False(t, symbolOption.IsNone(), "Element not found")
		_interface, ok := symbolOption.Get().(*idx.Interface)
		assert.True(t, ok, "Element found should be an Interface")
		assert.Equal(t, "EmulatorConsole", _interface.GetName())
	})

	// TODO test finding interface method
}

func TestLanguage_findClosestSymbolDeclaration_enums(t *testing.T) {
	t.Run("Find local enum variable definition when cursor is in enum declaration", func(t *testing.T) {
		symbolOption := SearchUnderCursor_ClosestDecl(
			`enum WindowStatus { OPEN, BACKGROUND, MINIMIZED }
			fn void main() {
				WindowStatus st|||atus;
			}`,
		)

		assert.False(t, symbolOption.IsNone(), "Element not found")

		variable := symbolOption.Get().(*idx.Variable)
		assert.Equal(t, "status", symbolOption.Get().GetName())
		assert.Equal(t, "WindowStatus", variable.GetType().String())
	})

	t.Run("Should find enum definition", func(t *testing.T) {
		symbolOption := SearchUnderCursor_ClosestDecl(
			`enum WindowStatus { OPEN, BACKGROUND, MINIMIZED }
			fn void main() {
				W|||indowStatus status;
			}`,
		)

		assert.False(t, symbolOption.IsNone(), "Element not found")

		enum := symbolOption.Get().(*idx.Enum)
		assert.Equal(t, "WindowStatus", enum.GetName())
	})

	t.Run("Should find local explicit enumerator definition", func(t *testing.T) {
		symbolOption := SearchUnderCursor_ClosestDecl(
			`enum WindowStatus { OPEN, BACKGROUND, MINIMIZED }
			fn void main() {
				WindowStatus status;
				status = WindowStatus.B|||ACKGROUND;
			}`,
		)

		assert.False(t, symbolOption.IsNone(), "Element not found")
		_, ok := symbolOption.Get().(*idx.Enumerator)
		assert.Equal(t, true, ok, fmt.Sprintf("The symbol is not an enumerator, %s was found", reflect.TypeOf(symbolOption.Get())))
		assert.Equal(t, "BACKGROUND", symbolOption.Get().GetName())
	})

	t.Run("Should not find enumerator on enumerator", func(t *testing.T) {
		symbolOption := SearchUnderCursor_ClosestDecl(
			`enum WindowStatus { OPEN, BACKGROUND, MINIMIZED }
			fn void main() {
				WindowStatus status;
				status = WindowStatus.BACKGROUND.M|||INIMIZED;
			}`,
		)

		assert.True(t, symbolOption.IsNone(), "Element found")
	})

	t.Run("Should not find enumerator on enumerator variable", func(t *testing.T) {
		symbolOption := SearchUnderCursor_ClosestDecl(
			`enum WindowStatus { OPEN, BACKGROUND, MINIMIZED }
			fn void main() {
				WindowStatus status = WindowStatus.BACKGROUND;
				status = status.M|||INIMIZED;
			}`,
		)

		assert.True(t, symbolOption.IsNone(), "Element found")
	})

	t.Run("Should find local enumerator definition associated value", func(t *testing.T) {
		symbolOption := SearchUnderCursor_ClosestDecl(
			`enum WindowStatus : int (int counter) {
				OPEN = 1,
				BACKGROUND = 2,
				MINIMIZED = 3
			}
			fn void main() {
				int status = WindowStatus.BACKGROUND.c|||ounter;
			}`,
		)

		assert.False(t, symbolOption.IsNone(), "Element not found")
		variable, ok := symbolOption.Get().(*idx.Variable)
		assert.Equal(t, true, ok, fmt.Sprintf("The symbol is not an associated value, %s was found", reflect.TypeOf(symbolOption.Get())))
		assert.Equal(t, "counter", variable.GetName())
		assert.Equal(t, "int", variable.GetType().GetName())
	})

	t.Run("Should find local enumerator definition associated value without custom backing type", func(t *testing.T) {
		symbolOption := SearchUnderCursor_ClosestDecl(
			`enum WindowStatus : (int counter) {
				OPEN = 1,
				BACKGROUND = 2,
				MINIMIZED = 3
			}
			fn void main() {
				int status = WindowStatus.BACKGROUND.c|||ounter;
			}`,
		)

		assert.False(t, symbolOption.IsNone(), "Element not found")
		variable, ok := symbolOption.Get().(*idx.Variable)
		assert.Equal(t, true, ok, fmt.Sprintf("The symbol is not an associated value, %s was found", reflect.TypeOf(symbolOption.Get())))
		assert.Equal(t, "counter", variable.GetName())
		assert.Equal(t, "int", variable.GetType().GetName())
	})

	t.Run("Should find associated value on enum instance variable", func(t *testing.T) {
		symbolOption := SearchUnderCursor_ClosestDecl(
			`enum WindowStatus : int (int counter) {
				OPEN = 1,
				BACKGROUND = 2,
				MINIMIZED = 3
			}
			fn void main() {
				WindowStatus status = WindowStatus.BACKGROUND;
				int value = status.c|||ounter;
			}`,
		)

		assert.False(t, symbolOption.IsNone(), "Element not found")
		variable, ok := symbolOption.Get().(*idx.Variable)
		assert.True(t, ok, fmt.Sprintf("The symbol is not an associated value, %s was found", reflect.TypeOf(symbolOption.Get())))
		assert.Equal(t, "counter", variable.GetName())
		assert.Equal(t, "int", variable.GetType().GetName())
	})

	t.Run("Should find associated value on enum instance struct member", func(t *testing.T) {
		symbolOption := SearchUnderCursor_ClosestDecl(
			`enum WindowStatus : int (int counter) {
				OPEN = 1,
				BACKGROUND = 2,
				MINIMIZED = 3
			}
			struct MyStruct { WindowStatus stat; }
			fn void main() {
				MyStruct wrapper = { WindowStatus.BACKGROUND };
				int value = wrapper.stat.c|||ounter;
			}`,
		)

		assert.False(t, symbolOption.IsNone(), "Element not found")
		variable, ok := symbolOption.Get().(*idx.Variable)
		assert.True(t, ok, fmt.Sprintf("The symbol is not an associated value, %s was found", reflect.TypeOf(symbolOption.Get())))
		assert.Equal(t, "counter", variable.GetName())
		assert.Equal(t, "int", variable.GetType().GetName())
	})

	t.Run("Should not find associated value on enum type", func(t *testing.T) {
		symbolOption := SearchUnderCursor_ClosestDecl(
			`enum WindowStatus : int (int counter) {
				OPEN = 1,
				BACKGROUND = 2,
				MINIMIZED = 3
			}
			fn void main() {
				WindowStatus.c|||ounter;
			}`,
		)

		assert.True(t, symbolOption.IsNone(), "Element was found")
	})

	t.Run("Should find local implicit enumerator definition", func(t *testing.T) {
		symbolOption := SearchUnderCursor_ClosestDecl(
			`enum WindowStatus { OPEN, BACKGROUND, MINIMIZED }
			fn void main() {
				WindowStatus status;
				status = |||BACKGROUND;
			}`,
		)

		assert.False(t, symbolOption.IsNone(), "Element not found")
		_, ok := symbolOption.Get().(*idx.Enumerator)
		assert.Equal(t, true, ok, fmt.Sprintf("The symbol is not an enumerator, %s was found", reflect.TypeOf(symbolOption.Get())))
		assert.Equal(t, "BACKGROUND", symbolOption.Get().GetName())
	})

	t.Run("Should find enum method definition on instance variable", func(t *testing.T) {
		symbolOption := SearchUnderCursor_ClosestDecl(
			`enum WindowStatus { OPEN, BACKGROUND, MINIMIZED }
			fn bool WindowStatus.isOpen(){}

			fn void main() {
				WindowStatus val = OPEN;
				val.is|||Open();
			}
			`,
		)

		assert.False(t, symbolOption.IsNone(), "Element not found")
		_, ok := symbolOption.Get().(*idx.Function)
		assert.Equal(t, true, ok, fmt.Sprintf("The symbol is not a method, %s was found", reflect.TypeOf(symbolOption.Get())))
		assert.Equal(t, "WindowStatus.isOpen", symbolOption.Get().GetName())
	})

	t.Run("Should find enum method definition on explicit enumerator", func(t *testing.T) {
		symbolOption := SearchUnderCursor_ClosestDecl(
			`enum WindowStatus { OPEN, BACKGROUND, MINIMIZED }
			fn bool WindowStatus.isOpen(){}

			fn void main() {
				WindowStatus.OPEN.isO|||pen();
			}
			`,
		)

		assert.False(t, symbolOption.IsNone(), "Element not found")
		_, ok := symbolOption.Get().(*idx.Function)
		assert.True(t, ok, fmt.Sprintf("The symbol is not a method, %s was found", reflect.TypeOf(symbolOption.Get())))
		assert.Equal(t, "WindowStatus.isOpen", symbolOption.Get().GetName())
	})
}

func TestLanguage_findClosestSymbolDeclaration_faults(t *testing.T) {
	t.Run("Find local fault definition in type declaration", func(t *testing.T) {
		symbolOption := SearchUnderCursor_ClosestDecl(
			`faultdef UNEXPECTED_ERROR, SOMETHING_HAPPENED;
			fn void main() {
				int? error = SOMETH|||ING_HAPPENED?;
				error = UNEXPECTED_ERROR;
			}`,
		)

		if !assert.False(t, symbolOption.IsNone(), "Fault not found") {
			return
		}

		fault := symbolOption.Get().(*idx.FaultConstant)
		assert.Equal(t, "SOMETHING_HAPPENED", fault.GetName())
	})

	t.Run("Find local fault variable definition", func(t *testing.T) {
		symbolOption := SearchUnderCursor_ClosestDecl(
			`faultdef UNEXPECTED_ERROR, SOMETHING_HAPPENED;
			fn void main() {
				int? error = SOMETHING_HAPPENED?;
				er|||ror = UNEXPECTED_ERROR;
			}`,
		)

		assert.False(t, symbolOption.IsNone(), "Fault not found")

		fault := symbolOption.Get().(*idx.Variable)
		assert.Equal(t, "error", fault.GetName())
	})

	t.Run("Should find implicit fault constant definition", func(t *testing.T) {
		symbolOption := SearchUnderCursor_ClosestDecl(
			`faultdef UNEXPECTED_ERROR, SOMETHING_HAPPENED;
			fn void main() {
				int? error = SOMETHING_HAPPENED?;
				error = UNEXPECTED_|||ERROR;
			}`,
		)

		assert.False(t, symbolOption.IsNone(), "Element not found")
		_, ok := symbolOption.Get().(*idx.FaultConstant)
		assert.Equal(t, true, ok, fmt.Sprintf("The symbol is not an fault constant, %s was found", reflect.TypeOf(symbolOption.Get())))
		assert.Equal(t, "UNEXPECTED_ERROR", symbolOption.Get().GetName())
	})

	t.Run("Should not find fault constant on fault constant", func(t *testing.T) {
		symbolOption := SearchUnderCursor_ClosestDecl(
			`fault WindowError { UNEXPECTED_ERROR, SOMETHING_HAPPENED }
			fn void main() {
				WindowError.SOMETHING_HAPPENED.U|||NEXPECTED_ERROR;
			}`,
		)

		assert.True(t, symbolOption.IsNone(), "Element found")
	})

	t.Run("Should not find fault constant on fault instance", func(t *testing.T) {
		symbolOption := SearchUnderCursor_ClosestDecl(
			`fault WindowError { UNEXPECTED_ERROR, SOMETHING_HAPPENED }
			fn void main() {
				WindowError error = WindowError.SOMETHING_HAPPENED;
				error.U|||NEXPECTED_ERROR;
			}`,
		)

		assert.True(t, symbolOption.IsNone(), "Element found")
	})

}

func TestLanguage_findClosestSymbolDeclaration_def(t *testing.T) {
	t.Run("Find local definition definition", func(t *testing.T) {
		symbolOption := SearchUnderCursor_ClosestDecl(
			`alias Kilo = int;
			K|||ilo value = 3;`,
		)

		assert.False(t, symbolOption.IsNone(), "Element not found")
		assert.Equal(t, "Kilo", symbolOption.Get().GetName())
	})
}

func TestLanguage_findClosestSymbolDeclaration_typedef(t *testing.T) {
	t.Run("Find local typedef definition", func(t *testing.T) {
		symbolOption := SearchUnderCursor_ClosestDecl(
			`typedef Kilo = int;
			K|||ilo value = 3;`,
		)

		assert.False(t, symbolOption.IsNone(), "Element not found")
		assert.Equal(t, "Kilo", symbolOption.Get().GetName())
	})

	t.Run("Find local typedef inline definition", func(t *testing.T) {
		symbolOption := SearchUnderCursor_ClosestDecl(
			`typedef Kilo = inline int;
			K|||ilo value = 3;`,
		)

		assert.False(t, symbolOption.IsNone(), "Element not found")
		assert.Equal(t, "Kilo", symbolOption.Get().GetName())
	})

	t.Run("Should find typedef method definition", func(t *testing.T) {
		symbolOption := SearchUnderCursor_ClosestDecl(
			`typedef Kilo = int;
			fn bool Kilo.isLarge(){ return true; }

			fn void func(Kilo val) {
				val.is|||Large();
			}
			`,
		)

		assert.False(t, symbolOption.IsNone(), "Element not found")
		_, ok := symbolOption.Get().(*idx.Function)
		assert.Equal(t, true, ok, fmt.Sprintf("The symbol is not a method, %s was found", reflect.TypeOf(symbolOption.Get())))
		assert.Equal(t, "Kilo.isLarge", symbolOption.Get().GetName())
	})

	t.Run("Should not find non-inline distinct base type method definition", func(t *testing.T) {
		symbolOption := SearchUnderCursor_ClosestDecl(
			`struct Abc { int a; }
			distinct Kilo = Abc;
			fn bool Abc.isLarge(){ return false; }

			fn void func(Kilo val) {
				val.is|||Large();
			}
			`,
		)

		assert.True(t, symbolOption.IsNone(), "Element found despite non-inline")
	})

	t.Run("Should find inline typedef base type method definition", func(t *testing.T) {
		symbolOption := SearchUnderCursor_ClosestDecl(
			`struct Abc { int a; }
			typedef Kilo = inline Abc;
			fn bool Abc.isLarge(){ return false; }

			fn void func(Kilo val) {
				val.is|||Large();
			}
			`,
		)

		assert.False(t, symbolOption.IsNone(), "Element not found")
		_, ok := symbolOption.Get().(*idx.Function)
		assert.Equal(t, true, ok, fmt.Sprintf("The symbol is not a method, %s was found", reflect.TypeOf(symbolOption.Get())))
		assert.Equal(t, "Abc.isLarge", symbolOption.Get().GetName())
	})

	t.Run("Should find inline typedef's own method definition", func(t *testing.T) {
		symbolOption := SearchUnderCursor_ClosestDecl(
			`struct Abc { int a; }
			typedef Kilo = inline Abc;
			fn bool Abc.isLarge(){ return false; }
			fn bool Kilo.isEvenLarger(){ return true; }

			fn void func(Kilo val) {
				val.is|||EvenLarger();
			}
			`,
		)

		assert.False(t, symbolOption.IsNone(), "Element not found")
		_, ok := symbolOption.Get().(*idx.Function)
		assert.Equal(t, true, ok, fmt.Sprintf("The symbol is not a method, %s was found", reflect.TypeOf(symbolOption.Get())))
		assert.Equal(t, "Kilo.isEvenLarger", symbolOption.Get().GetName())
	})

	t.Run("Should prioritize clashing inline typedef method name", func(t *testing.T) {
		symbolOption := SearchUnderCursor_ClosestDecl(
			`struct Unrelated { int b; }
			struct Abc { int a; }
			typedef Kilo = inline Abc;
			fn bool Unrelated.isLarge() { return false; }
			fn bool Abc.isLarge(){ return false; }
			fn bool Kilo.isLarge(){ return true; }

			fn void func(Kilo val) {
				val.is|||Large();
			}
			`,
		)

		assert.False(t, symbolOption.IsNone(), "Element not found")
		_, ok := symbolOption.Get().(*idx.Function)
		assert.Equal(t, true, ok, fmt.Sprintf("The symbol is not a method, %s was found", reflect.TypeOf(symbolOption.Get())))
		assert.Equal(t, "Kilo.isLarge", symbolOption.Get().GetName())
	})
}

func TestLanguage_findClosestSymbolDeclaration_functions(t *testing.T) {
	t.Run("Find local function definition", func(t *testing.T) {
		symbolOption := SearchUnderCursor_ClosestDecl(
			`fn void run(int tick) {
			}
			fn void main() {
				r|||un(3);
			}`,
		)

		assert.False(t, symbolOption.IsNone(), "Element not found")

		fun := symbolOption.Get().(*idx.Function)
		assert.Equal(t, "run", fun.GetName())
		assert.Equal(t, "void", fun.GetReturnType().GetName())
	})

	t.Run("Should not confuse function with virtual root scope function", func(t *testing.T) {
		symbolOption := SearchUnderCursor_ClosestDecl(
			`fn void main() {
				run(3);
			}
			fn void call(){ m|||ain(); }`,
		)

		assert.False(t, symbolOption.IsNone(), "Element not found")

		fun := symbolOption.Get().(*idx.Function)
		assert.Equal(t, "main", fun.GetName())
		assert.Equal(t, idx.FunctionType(idx.UserDefined), fun.FunctionType())
	})

	t.Run("Should find function definition without body", func(t *testing.T) {
		symbolOption := SearchUnderCursor_ClosestDecl(
			`fn void init_window(int width, int height, char* title) @extern("InitWindow");

			i|||nit_window(200, 200, "hello");
			`,
		)

		assert.False(t, symbolOption.IsNone(), "Element not found")

		fun := symbolOption.Get().(*idx.Function)
		assert.Equal(t, "init_window", fun.GetName())
		assert.Equal(t, idx.FunctionType(idx.UserDefined), fun.FunctionType())
	})
}
