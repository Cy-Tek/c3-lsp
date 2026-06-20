package search

import (
	"strings"

	"github.com/pherrymason/c3-lsp/internal/lsp/project_state"
	"github.com/pherrymason/c3-lsp/pkg/document"
	"github.com/pherrymason/c3-lsp/pkg/option"
	p "github.com/pherrymason/c3-lsp/pkg/parser"
	"github.com/pherrymason/c3-lsp/pkg/symbols"
	"github.com/pherrymason/c3-lsp/pkg/utils"
	"github.com/tliron/commonlog"
)

type TestState struct {
	state  project_state.ProjectState
	docs   map[string]document.Document
	parser p.Parser
}

func NewSearchWithoutLog() Search {
	logger := &MockLogger{
		tracker: make(map[string][]string),
	}
	search := NewSearch(logger, true)

	return search
}

func (t TestState) GetDoc(docId string) document.Document {
	return t.docs[docId]
}

func NewTestState(loggers ...commonlog.Logger) TestState {
	var logger commonlog.Logger

	if len(loggers) == 0 {
		logger = commonlog.MockLogger{}
	} else {
		logger = loggers[0]
	}

	l := project_state.NewProjectState(logger, option.Some("dummy"), false)

	s := TestState{
		state:  l,
		docs:   make(map[string]document.Document, 0),
		parser: p.NewParser(logger),
	}
	return s
}

func NewTestStateWithStdLibVersion(version string, loggers ...commonlog.Logger) TestState {
	var logger commonlog.Logger

	if len(loggers) == 0 {
		logger = commonlog.MockLogger{}
	} else {
		logger = loggers[0]
	}

	l := project_state.NewProjectState(logger, option.Some(version), false)

	s := TestState{
		state:  l,
		docs:   make(map[string]document.Document, 0),
		parser: p.NewParser(logger),
	}
	return s
}

func (s *TestState) clearDocs() {
	s.docs = make(map[string]document.Document, 0)
}

func (s *TestState) registerDoc(docId string, source string) {
	s.docs[docId] = document.NewDocument(docId, source)
	doc := s.docs[docId]
	s.state.RefreshDocumentIdentifiers(&doc, &s.parser)
}

func buildPosition(line uint, character uint) symbols.Position {
	return symbols.Position{Line: line - 1, Character: character}
}

// Parses a test body with a '|||' cursor, returning the body without
// the cursor and the position of that cursor.
//
// Useful for tests where we check what the language server responds if the
// user cursor is at a certain position.
func parseBodyWithCursor(body string) (string, symbols.Position) {
	cursorLine, cursorCol := utils.FindLineColOfSubstring(body, "|||")
	if cursorLine == 0 {
		panic("Please add the cursor position to the test body with '|||'")
	}
	if strings.Count(body, "|||") > 1 {
		panic("There are multiple '|||' cursors in the test body, please add only one")
	}

	cursorlessBody := strings.ReplaceAll(body, "|||", "")
	position := buildPosition(cursorLine, cursorCol)

	return cursorlessBody, position
}

func registerIndexedSignatureFixture(state *TestState, markedSource string) (string, symbols.Position) {
	source, position := parseBodyWithCursor(markedSource)
	state.registerDoc("registry.c3", source)
	state.registerDoc("list.c3", `module std::collections::list <Type>;

struct List
{
	Type* entries;
}

macro Type List.@item_at(&self, sz index) @operator([]) {}
fn void List.set(&self, sz index, Type value) @operator([]=) {}
fn sz List.len(&self) {}
`)
	state.registerDoc("bitset.c3", `module std::collections::bitset <SIZE>;

struct BitSet
{
	uint data;
}

fn void BitSet.set(&self, sz i) {}
fn bool BitSet.get(&self, sz i) {}
`)
	state.registerDoc("mem.c3", `module std::core::mem;

macro void set(void* dst, char val, sz len) {}
`)

	return source, position
}

// registerMacroReturnChainFixture registers a single C3 document containing the
// macro-return-chain cursor under test.
//
// The fixture intentionally does not add stdlib documents: the target behavior
// is local receiver-method lookup through untyped macros, so every declaration
// needed by completion, hover, and definition is expected to live in the marked
// source.
func registerMacroReturnChainFixture(state *TestState, markedSource string) (string, symbols.Position) {
	source, position := parseBodyWithCursor(markedSource)
	state.registerDoc("registry.c3", source)

	return source, position
}

// macroReturnChainFixtureSource builds the local ECS-style macro chain used to
// prove untyped macro return inference across completion, hover, and definition.
//
// useLine must contain exactly one `|||` cursor marker. It is inserted inside
// `Registry.get_component`, where `self.get_pool($component_type)` should infer
// the `Pool{$Type}*` returned by the nested `PoolDescriptor.get_pool($Type)`
// macro call.
func macroReturnChainFixtureSource(useLine string) string {
	return `module ge2d::ecs;

struct ComponentType {
	typeid linked_type;
	int ordinal;
}

struct Entity {
	int id;
}

struct PoolDescriptor {
	void* inner_pool;
}

struct Registry {
	PoolDescriptor[64] component_pools;
}

macro PoolDescriptor.get_pool(&self, $Type) {
	return (Pool{$Type}*)self.inner_pool;
}

macro Registry.get_pool(&self, ComponentType $component_type) {
	var $Type = $Typefrom($component_type.linked_type);
	const int COMPONENT_ID = $component_type.ordinal;
	PoolDescriptor* descriptor = &self.component_pools[COMPONENT_ID];

	return descriptor.get_pool($Type);
}

macro Registry.get_component(&self, ComponentType $component_type, Entity entity) {
	` + useLine + `
}

struct Pool<Type> {
	List{Type} data;
}

fn Type Pool.get(&self, int index) @operator([]) {
	return self.data[index];
}

fn Type* Pool.get_ref(&self, int index) @operator(&[]) {
	return &self.data[index];
}

fn void Pool.set(&self, int index, Type object) @operator([]=) {
	self.data[index] = object;
}
`
}

// registerDuplicateEnumCallFixture registers an ECS-shaped workspace where the
// current module and an imported module both expose enum members with the same
// names. Signature-aware call argument lookup should prefer the imported
// ComponentType enum when a Registry method requires that parameter type.
func registerDuplicateEnumCallFixture(state *TestState, markedRegistrySource string) (string, symbols.Position) {
	registrySource, position := parseBodyWithCursor(markedRegistrySource)
	state.registerDoc("component.c3", `module ge2d::components;

enum ComponentType : int
{
	TRANSFORM,
	VELOCITY,
}
`)
	state.registerDoc("ecs.c3", `module ge2d::ecs;

enum Component : int
{
	TRANSFORM,
	VELOCITY,
}
`)
	state.registerDoc("registry.c3", registrySource)

	return registrySource, position
}

// duplicateEnumRegistrySource wraps a marked call site in the minimum
// Registry-like declarations needed to exercise member macro argument typing.
func duplicateEnumRegistrySource(markedUseLine string) string {
	return `module ge2d::ecs;

import ge2d::components;

struct Entity
{
	int id;
}

struct TransformComponent
{
	int x;
}

struct VelocityComponent
{
	int dx;
}

struct Registry
{
	int count;
}

macro Registry.add_component(&self, ComponentType $component_type, Entity entity, ...)
{
}

macro Registry.get_component(&self, ComponentType $component_type, Entity entity)
{
	return null;
}

fn void test_registry()
{
	Registry r;
	Entity e;
` + markedUseLine + `
}
`
}

// registerSystemEnumCallFixture registers an ECS system-shaped workspace where
// `System.require_component` expects the imported `ComponentType` enum. It
// mirrors the game_engine_2d call site so completion tests exercise receiver
// macro argument inference through the user's real access pattern.
func registerSystemEnumCallFixture(state *TestState, markedUseLine string) (string, symbols.Position) {
	systemSource, position := parseBodyWithCursor(`module ge2d::ecs;

import ge2d::components;

struct System
{
	int component_signature;
}

macro void System.require_component(&self, ComponentType $component_type)
{
}

fn void test_system_bitset()
{
	System movement_system;
	movement_system.tinit();

` + markedUseLine + `
}
`)
	state.registerDoc("component.c3", `module ge2d::components;

enum ComponentType : int
{
	TRANSFORM,
	VELOCITY,
}
`)
	state.registerDoc("system.c3", systemSource)

	return systemSource, position
}

// registerRegistryOptionalDescriptorFixture registers the small ECS registry
// shape needed for optional-pointer descriptor flow tests. The cursor marker
// belongs in markedUseLine, which is inserted after the escaping catch guard in
// Registry.remove_system.
func registerRegistryOptionalDescriptorFixture(state *TestState, markedUseLine string) (string, symbols.Position) {
	registrySource, position := parseBodyWithCursor(`module ge2d::ecs;
import std::collections::map;

	struct SystemDescriptor
	{
		void* internal;
	}

	struct PoolDescriptor
	{
		void* inner_pool;
	}

	fn void SystemDescriptor.free(&self, Allocator allocator, SystemDescriptor* other) {}
	fn bool PoolDescriptor.initialized(&self) { return true; }
	fn void PoolDescriptor.free_pool(&self, Allocator allocator, void* inner_pool) {}

	struct Registry
	{
		Allocator allocator;
		PoolDescriptor[MAX_COMPONENTS] component_pools;
		HashMap{typeid, SystemDescriptor} systems;
	}

	fn void Registry.free(&self)
	{
		foreach (&descriptor : self.component_pools)
		{
			if (descriptor.initialized())
			{
				descriptor.free_pool(self.allocator, descriptor.inner_pool);
			}
		}

		self.systems.@each(; typeid id, SystemDescriptor descriptor)
		{
			descriptor.free(self.allocator, descriptor.internal);
		};
	}

	macro Registry.get_pool(&self, ComponentType $component_type)
	{
		var $Type = $Typefrom($component_type.linked_type);
		const int COMPONENT_ID = component_type_id($component_type);

		PoolDescriptor* descriptor = &self.component_pools[COMPONENT_ID];

		if (!descriptor.initialized())
		{
			*descriptor = create_pool_descriptor($component_type, self.allocator);
		}

		return descriptor.get_pool($Type);
	}

	macro bool Registry.remove_system(&self, $SystemType)
	{
		SystemDescriptor*? descriptor = self.systems.get_ref($SystemType::typeid);
		if (catch descriptor) return false;

` + markedUseLine + `
	return @ok(self.systems.remove($SystemType::typeid));
}`)
	state.registerDoc("registry.c3", registrySource)
	state.registerDoc("hashmap.c3", `module std::collections::map <Key, Value>;

struct HashMap
{
	int count;
}

fn Value*? HashMap.get_ref(&map, Key key) @operator(&[]) { return null; }
fn void? HashMap.remove(&map, Key key) { return; }
`)

	return registrySource, position
}

// registerRegistryEachDescriptorFixture registers the repeated-descriptor
// registry shape used by game_engine_2d. The cursor marker belongs in
// markedUseLine, which is inserted inside Registry.update's HashMap.@each
// callback. Earlier methods intentionally declare PoolDescriptor locals with
// the same name so tests catch parser-backed scope recovery that binds to the
// wrong sibling declaration instead of the current callback parameter.
func registerRegistryEachDescriptorFixture(state *TestState, markedUseLine string) (string, symbols.Position) {
	registrySource, position := parseBodyWithCursor(`module ge2d::ecs;
import std::collections::map;

struct SystemDescriptor
{
	void* internal;
}

struct PoolDescriptor
{
	void* inner_pool;
}

fn bool SystemDescriptor.initialized(&self) { return true; }
fn void SystemDescriptor.update(&self, Registry* registry, double delta_time) {}
fn bool PoolDescriptor.initialized(&self) { return true; }
fn void PoolDescriptor.free_pool(&self, Allocator allocator, void* inner_pool) {}

struct Registry
{
	Allocator allocator;
	PoolDescriptor[MAX_COMPONENTS] component_pools;
	HashMap{typeid, SystemDescriptor} systems;
}

fn void Registry.free(&self)
{
	foreach (&descriptor : self.component_pools)
	{
		if (descriptor.initialized())
		{
			descriptor.free_pool(self.allocator, descriptor.inner_pool);
		}
	}

	self.systems.@each(; typeid id, SystemDescriptor descriptor)
	{
		descriptor.initialized();
	};
}

macro Registry.get_pool(&self, ComponentType $component_type)
{
	var $Type = $Typefrom($component_type.linked_type);
	const int COMPONENT_ID = component_type_id($component_type);
	PoolDescriptor* descriptor = &self.component_pools[COMPONENT_ID];

	if (!descriptor.initialized())
	{
		*descriptor = create_pool_descriptor($component_type, self.allocator);
	}

	return descriptor.get_pool($Type);
}

fn void Registry.update(&self, double delta_time = 0.0)
{
	self.systems.@each(; typeid id, SystemDescriptor descriptor)
	{
` + markedUseLine + `
	};
}`)
	state.registerDoc("registry.c3", registrySource)
	state.registerDoc("hashmap.c3", `module std::collections::map <Key, Value>;

struct HashMap
{
	int count;
}
`)

	return registrySource, position
}

func createParser() p.Parser {
	logger := &commonlog.MockLogger{}
	return p.NewParser(logger)
}

// Helper functions for auto-calculating ranges in tests

// findRange searches for the first occurrence of text in source and returns its range.
// Returns the range where the text appears (0-indexed line numbers).
func findRange(source string, text string) symbols.Range {
	return findNthRange(source, text, 1)
}

// findNthRange searches for the nth occurrence of text in source (1-indexed).
// Returns symbols.Range{} if not found or n is invalid.
func findNthRange(source string, text string, n int) symbols.Range {
	if n < 1 {
		return symbols.Range{}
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
				return symbols.NewRange(uint(lineIdx), uint(startCol), uint(lineIdx), uint(endCol))
			}
			col += foundIdx + 1
		}
	}

	return symbols.Range{}
}

// findRangeAfter searches for text that appears after a context string.
// Useful when the same text appears multiple times.
func findRangeAfter(source string, text string, afterContext string) symbols.Range {
	contextIdx := findInString(source, afterContext)
	if contextIdx == -1 {
		return symbols.Range{}
	}

	afterSource := source[contextIdx+len(afterContext):]
	textIdx := findInString(afterSource, text)
	if textIdx == -1 {
		return symbols.Range{}
	}

	// Calculate position in original source
	beforeText := source[:contextIdx+len(afterContext)+textIdx]
	lines := splitLines(beforeText)
	line := uint(len(lines) - 1)
	col := uint(len(lines[len(lines)-1]))

	return symbols.NewRange(line, col, line, col+uint(len(text)))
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
