package search

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pherrymason/c3-lsp/internal/lsp/context"
	protocol_utils "github.com/pherrymason/c3-lsp/internal/lsp/protocol"
	"github.com/pherrymason/c3-lsp/internal/lsp/stdlib"
	"github.com/pherrymason/c3-lsp/pkg/cast"
	"github.com/pherrymason/c3-lsp/pkg/document"
	"github.com/pherrymason/c3-lsp/pkg/document/sourcecode"
	"github.com/pherrymason/c3-lsp/pkg/option"
	"github.com/pherrymason/c3-lsp/pkg/symbols"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/tliron/commonlog"
	protocol "github.com/tliron/glsp/protocol_3_16"
)

func filterOutKeywordSuggestions(completionList []protocol.CompletionItem) []protocol.CompletionItem {
	filteredCompletionList := []protocol.CompletionItem{}
	for _, item := range completionList {
		if *item.Kind != protocol.CompletionItemKindKeyword {
			filteredCompletionList = append(filteredCompletionList, item)
		}
	}

	return filteredCompletionList
}

func asMarkdown(text string) protocol.MarkupContent {
	return protocol.MarkupContent{
		Kind:  protocol.MarkupKindMarkdown,
		Value: text,
	}
}

func CompleteAtCursor(body string) []protocol.CompletionItem {
	cursorlessBody, position := parseBodyWithCursor(body)

	state := NewTestState()
	search := NewSearchWithoutLog()
	state.registerDoc(
		"app.c3",
		cursorlessBody,
	)

	return search.BuildCompletionList(
		context.CursorContext{
			Position: position,
			DocURI:   "app.c3",
		},
		&state.state)
}

func TestLexicalReceiverTypeForBareAccess_finds_local_declared_before_bare_dot_after_control_flow(t *testing.T) {
	source, position := parseBodyWithCursor(`module app;
import event;

fn void process_input()
{
	event::Event e;
	while (true) {
		if (e.requests_quit()) {
			return;
		}
		e.|||
	}
}`)
	doc := document.NewDocument("app.c3", source)

	result := lexicalReceiverTypeForBareAccess(&doc, position, "e")

	require.True(t, result.IsSome())
	assert.Equal(t, "event::Event", result.Get())
}

func TestLexicalReceiverTypeForBareAccess_finds_method_self_receiver(t *testing.T) {
	source, position := parseBodyWithCursor(`module app;

struct ColorBuffer {
	int width;
}

fn void ColorBuffer.draw_grid(&self, int size = 10)
{
	self.|||
}`)
	doc := document.NewDocument("app.c3", source)

	result := lexicalReceiverTypeForBareAccess(&doc, position, "self")

	require.True(t, result.IsSome())
	assert.Equal(t, "ColorBuffer", result.Get())
}

func TestLexicalReceiverTypeForBareAccess_finds_custom_named_method_receiver(t *testing.T) {
	// The receiver need not be named `self`; recovery must key off its position
	// as the method's first parameter, not the literal name.
	for _, receiver := range []string{"&g", "g"} {
		source, position := parseBodyWithCursor(`module app;

struct ColorBuffer {
	int width;
}

fn void ColorBuffer.draw_grid(` + receiver + `, int size = 10)
{
	g.|||
}`)
		doc := document.NewDocument("app.c3", source)

		result := lexicalReceiverTypeForBareAccess(&doc, position, "g")

		require.True(t, result.IsSome(), "receiver %q not recovered", receiver)
		assert.Equal(t, "ColorBuffer", result.Get())
	}
}

func TestLexicalReceiverTypeForBareAccess_finds_function_parameter_receiver(t *testing.T) {
	source, position := parseBodyWithCursor(`module app;

struct Texture {
	int width;
}

fn void render(Texture* texture, int pitch)
{
	texture.|||
}`)
	doc := document.NewDocument("app.c3", source)

	result := lexicalReceiverTypeForBareAccess(&doc, position, "texture")

	require.True(t, result.IsSome())
	assert.Equal(t, "Texture", result.Get())
}

func TestLexicalReceiverSemanticTypeForBareAccess_preserves_generic_arguments(t *testing.T) {
	source, position := parseBodyWithCursor(`module app;
import std::collections::list;

struct Answers {
	int day;
}

fn void render()
{
	List{Answers} answers;
	answers.|||
}`)
	doc := document.NewDocument("app.c3", source)

	result := lexicalReceiverSemanticTypeForBareAccess(&doc, position, "answers")

	require.True(t, result.IsSome())
	assert.Equal(t, "List", result.Get().GetName())
	require.True(t, result.Get().HasGenericArguments())
	assert.Equal(t, "Answers", result.Get().GetGenericArgument(0).GetName())
}

func TestLexicalReceiverSemanticTypeForBareAccess_preservesPointerOptionalReceiver(t *testing.T) {
	source, position := parseBodyWithCursor(`module app;

struct SystemDescriptor {}

fn void render()
{
	SystemDescriptor*? descriptor = maybe();
	descriptor.|||
}`)
	doc := document.NewDocument("app.c3", source)

	result := lexicalReceiverSemanticTypeForBareAccess(&doc, position, "descriptor")

	require.True(t, result.IsSome())
	assert.Equal(t, "SystemDescriptor*?", result.Get().String())
}

func TestBuildCompletionList_bare_dot_after_if_uses_lexical_receiver_fallback(t *testing.T) {
	state := NewTestState()
	search := NewSearchWithoutLog()
	state.registerDoc("event.c3", `module sdl3::event;

struct Event {
	int type;
}

fn bool Event.requests_quit(&self)
{
	return false;
}`)
	source, position := parseBodyWithCursor(`module app;
import sdl3::event;

fn void process_input()
{
	event::Event e;
	while (true) {
		if (e.requests_quit()) {
			return;
		}
		e.|||
	}
}`)
	state.registerDoc("app.c3", source)

	completionList := search.BuildCompletionList(
		context.CursorContext{
			Position:          position,
			DocURI:            "app.c3",
			CompletionTrigger: ".",
		},
		&state.state,
	)
	labels := completionLabelsByKind(completionList)

	assert.Contains(t, lexicalReceiverTypeCandidates("event::Event", "app.c3", position, &state.state), "sdl3::event::Event")
	assert.Contains(t, labels, "type")
	assert.Contains(t, labels, "Event.requests_quit")
}

func TestBuildCompletionList_selfMemberPrefixDoesNotReturnKeywordFallback(t *testing.T) {
	state := NewTestState()
	search := NewSearchWithoutLog()
	source, position := parseBodyWithCursor(`module ge2d::ecs;

struct Entity
{
	int id;
}

fn bool Entity.eq(self, Entity other) @operator(==)
{
	self.i|||
}`)
	state.registerDoc("entity.c3", source)

	completionList := search.BuildCompletionList(
		context.CursorContext{
			Position: position,
			DocURI:   "entity.c3",
		},
		&state.state,
	)

	assertCompletionKind(t, completionList, "id", protocol.CompletionItemKindField)
	assertCompletionLabelMissing(t, completionList, "if")

	item := requireCompletionItem(t, completionList, "id")
	textEdit, ok := item.TextEdit.(protocol.TextEdit)
	require.True(t, ok, "member prefix completions should provide explicit replacement ranges for clients")
	assert.Equal(t, "id", textEdit.NewText)
	assert.Equal(t, protocol_utils.NewLSPRange(9, 6, 9, 7), textEdit.Range)
}

func TestLexicalReceiverIndexableForBareAccess_resolves_unqualified_global_receiver_type(t *testing.T) {
	state := NewTestState()
	state.registerDoc("renderer.c3", `module sdl3;

typedef Renderer = void;

fn void Renderer.destroy(&self) {}`)
	source, position := parseBodyWithCursor(`module app;
import sdl3;

Renderer* renderer;

fn void? render()
{
	renderer.|||
}`)
	state.registerDoc("app.c3", source)
	doc := state.GetDoc("app.c3")
	symbolInPosition := doc.SourceCode.SymbolInPosition(
		position.RewindCharacter(),
		state.state.GetUnitModulesByDoc(doc.URI),
	)
	search := NewSearchWithoutLog()

	result := search.lexicalReceiverIndexableForAccess(&doc, position, &state.state, symbolInPosition)
	methods := state.state.SearchReceiverMethods("Renderer", "")

	require.True(t, result.IsSome())
	assert.Equal(t, "sdl3::Renderer", result.Get().GetFQN())
	require.NotEmpty(t, methods)
	assert.Equal(t, "Renderer.destroy", methods[0].GetName())
}

func TestLexicalReceiverIndexableForBareAccess_resolves_primitive_scalar_receiver_type(t *testing.T) {
	state := NewTestState()
	source, position := parseBodyWithCursor(`module app;

fn void main()
{
	double a = 0.5;
	a.|||
}`)
	state.registerDoc("app.c3", source)
	doc := state.GetDoc("app.c3")
	dot := sourcecode.NewWordBuilder(".", symbols.NewRange(position.Line, position.Character-1, position.Line, position.Character)).
		WithAccessPath([]sourcecode.Word{
			sourcecode.NewWord("a", symbols.NewRange(position.Line, position.Character-2, position.Line, position.Character-1)),
		}).
		Build()
	search := NewSearchWithoutLog()

	result := search.lexicalReceiverIndexableForAccess(&doc, position, &state.state, dot)

	require.True(t, result.IsSome())
	assert.Equal(t, "double", result.Get().GetName())
	assert.False(t, result.Get().HasSourceCode())
}

func TestBuildCompletionList_bare_dot_global_pointer_variable_suggests_receiver_methods(t *testing.T) {
	state := NewTestState()
	search := NewSearchWithoutLog()
	state.registerDoc("renderer.c3", `module sdl3;

typedef Renderer = void;

fn void Renderer.destroy(&self) {}
fn void? Renderer.set_draw_color(&self, int r, int g, int b, int a = 255) {}`)
	source, position := parseBodyWithCursor(`module app;
import sdl3;

Renderer* renderer;

fn void? render()
{
	renderer.|||
}`)
	state.registerDoc("app.c3", source)

	completionList := search.BuildCompletionList(
		context.CursorContext{
			Position:          position,
			DocURI:            "app.c3",
			CompletionTrigger: ".",
		},
		&state.state,
	)
	labels := completionLabelsByKind(completionList)

	assert.Contains(t, labels, "Renderer.destroy")
	assert.Contains(t, labels, "Renderer.set_draw_color")
}

func TestBuildCompletionList_bareDotWithoutResolvableAccessPathDoesNotPanic(t *testing.T) {
	tests := []struct {
		name   string
		source string
	}{
		{
			name: "unresolved receiver",
			source: `module app;

fn void log()
{
	unknown.|||
}`,
		},
		{
			name: "naked dot",
			source: `module app;

fn void log()
{
	.|||
}`,
		},
		{
			name: "triggered dot before existing member text",
			source: `module app;

struct Logger {}
Logger logger;

fn void warn(String message, args...) @public => logger.|||warn(message, args);`,
		},
		{
			name: "triggered before dot with existing member text",
			source: `module app;

fn void warn(String message, args...) @public => unknown|||.warn(message, args);`,
		},
		{
			name: "triggered after unresolved dot with existing member text",
			source: `module app;

fn void warn(String message, args...) @public => unknown.|||warn(message, args);`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			source, position := parseBodyWithCursor(tt.source)
			state := NewTestState()
			search := NewSearchWithoutLog()
			state.registerDoc("app.c3", source)

			require.NotPanics(t, func() {
				_ = search.BuildCompletionList(
					context.CursorContext{
						Position:          position,
						DocURI:            "app.c3",
						CompletionTrigger: ".",
					},
					&state.state,
				)
			})
		})
	}
}

func TestPreviousAccessPath(t *testing.T) {
	bareDot := sourcecode.NewWord(".", symbols.NewRange(0, 0, 0, 1))

	require.NotPanics(t, func() {
		result := previousAccessPath(bareDot)
		assert.True(t, result.IsNone())
	})

	receiver := sourcecode.NewWord("logger", symbols.NewRange(0, 0, 0, 6))
	dotted := sourcecode.NewWordBuilder(".", symbols.NewRange(0, 6, 0, 7)).
		WithAccessPath([]sourcecode.Word{receiver}).
		Build()

	result := previousAccessPath(dotted)
	require.True(t, result.IsSome())
	assert.Equal(t, "logger", result.Get().Text())
}

func TestBuildCompletionList_bare_dot_method_self_suggests_members_and_methods(t *testing.T) {
	state := NewTestState()
	search := NewSearchWithoutLog()
	source, position := parseBodyWithCursor(`module app;

struct ColorBuffer {
	int width;
}

fn void ColorBuffer.set_pixel(&self, int x, int y, uint color) {}

fn void ColorBuffer.draw_grid(&self, int size = 10)
{
	self.|||
}`)
	state.registerDoc("app.c3", source)

	completionList := search.BuildCompletionList(
		context.CursorContext{
			Position:          position,
			DocURI:            "app.c3",
			CompletionTrigger: ".",
		},
		&state.state,
	)
	labels := completionLabelsByKind(completionList)

	assert.Contains(t, labels, "width")
	assert.Contains(t, labels, "ColorBuffer.draw_grid")
	assert.Contains(t, labels, "ColorBuffer.set_pixel")
}

func TestBuildCompletionList_bare_dot_method_self_includes_methods_declared_after_incomplete_access(t *testing.T) {
	state := NewTestState()
	search := NewSearchWithoutLog()
	source, position := parseBodyWithCursor(`module ge2d;

import std::io;

struct Game {
	void* data;
}

fn void? Game.init(&self) {
	io::printn("Game initialized");
}

fn void? Game.run(&self) {
	while (true) {
		self.process_input();
		self.update();
		self.|||
	}
}

fn void? Game.process_input(&self) {
}

fn void? Game.update(&self) {
}

fn void? Game.render(&self) {
}

fn void Game.destroy(&self) {
}`)
	state.registerDoc("game.c3", source)

	completionList := filterOutKeywordSuggestions(search.BuildCompletionList(
		context.CursorContext{
			Position:          position,
			DocURI:            "game.c3",
			CompletionTrigger: ".",
		},
		&state.state,
	))

	assertCompletionLabels(
		t,
		completionList,
		"data",
		"Game.init",
		"Game.run",
		"Game.process_input",
		"Game.update",
		"Game.render",
		"Game.destroy",
	)

	for _, item := range completionList {
		if item.Label != "Game.render" {
			continue
		}

		textEdit, ok := item.TextEdit.(protocol.TextEdit)
		require.True(t, ok, "Game.render should insert only the method name after self.")
		assert.Equal(t, "render", textEdit.NewText)
		assert.Equal(
			t,
			protocol_utils.NewLSPRange(uint32(position.Line), uint32(position.Character), uint32(position.Line), uint32(position.Character)),
			textEdit.Range,
			"bare-dot method completion should insert at the cursor without replacing text past the cursor",
		)
		return
	}

	t.Fatalf("completion %q was not found in %v", "Game.render", completionList)
}

func TestBuildCompletionList_self_member_prefix_inside_call_argument_keeps_methods(t *testing.T) {
	state := NewTestState()
	search := NewSearchWithoutLog()
	source, position := parseBodyWithCursor(`module ge2d;

import sdl;

struct Game {
	bool is_running;
	void* renderer;
}

fn void? Game.run(&self) {
}

fn void? Game.render(&self) {
	sdl::renderClear(self.r|||)
}`)
	state.registerDoc("game.c3", source)
	state.registerDoc(
		"sdl.c3",
		`module sdl;

fn void renderClear(void* renderer) {}`,
	)

	completionList := filterOutKeywordSuggestions(search.BuildCompletionList(
		context.CursorContext{
			Position: position,
			DocURI:   "game.c3",
		},
		&state.state,
	))

	assertCompletionLabels(t, completionList, "renderer", "Game.render", "Game.run")
	assertCompletionKind(t, completionList, "renderer", protocol.CompletionItemKindField)
	assertCompletionKind(t, completionList, "Game.render", protocol.CompletionItemKindMethod)
	assertCompletionKind(t, completionList, "Game.run", protocol.CompletionItemKindMethod)
}

func TestBuildCompletionList_self_member_prefix_in_recovered_game_file_keeps_methods(t *testing.T) {
	state := NewTestState()
	search := NewSearchWithoutLog()
	source, position := parseBodyWithCursor(`module ge2d;

import std::io;
import std::math::vector;

import sdl;
import sdl_image;

faultdef SDL_INIT_FAILED;
faultdef SDL_WINDOW_CREATION_FAILED;
faultdef SDL_RENDERER_CREATION_FAILED;

const int FPS              = 60;
const int MILLIS_PER_FRAME = 1000 / FPS;

struct Game {
	bool is_running;
	int window_width;
	int window_height;
	uint millisecs_prev_frame;
	sdl::Window* window;
	sdl::Renderer* renderer;
}

fn void? Game.init(&self) {
	if (sdl::init(sdl::INIT_EVERYTHING) != 0) {
		logger::err("Failed to initialize SDL");
		return SDL_INIT_FAILED~;
	}
	defer catch sdl::quit();

	DisplayMode display_mode;
	sdl::getCurrentDisplayMode(0, &display_mode);
	self.window_width = display_mode.w;
	self.window_height = display_mode.h;

	self.window = sdl::createWindow(
		"2d Game Engine",
		sdl::WINDOWPOS_CENTERED_MASK,
		sdl::WINDOWPOS_CENTERED_MASK,
		self.window_width,
		self.window_height,
		(uint)sdl::WindowFlags.FULLSCREEN_DESKTOP
	);
	if (!self.window) {
		logger::err("Failed to create window: %s", sdl::getError());
		return SDL_WINDOW_CREATION_FAILED~;
	}
	defer catch sdl::destroyWindow(self.window);

	self.renderer = sdl::createRenderer(
		self.window,
		-1,
		(uint)(RendererFlags.ACCELERATED | RendererFlags.PRESENTVSYNC)
	);
	if (!self.renderer) {
		logger::err("Failed to create renderer: %s", sdl::getError());
		return SDL_RENDERER_CREATION_FAILED~;
	}

	self.is_running = true;
	logger::log("Game initialized");
}

Vec2 player_position = { 10.0, 20.0 };
Vec2 player_velocity = { 30.0, 5.0 };

fn void? Game.setup(&self) {
}

fn void? Game.run(&self) {
	while (self.is_running) {
		self.process_input()!;
		self.update()!;
		self.render()!;
	}
}

fn void? Game.process_input(&self) {
	sdl::Event event;
	while (sdl::pollEvent(&event)) {
		switch (event.type) {
			case EventType.QUIT:
				logger::log("tried to quit");

			case EventType.KEYDOWN:
				if (event.key.keysym.sym == Keycode.ESCAPE) {
					self.is_running = false;
				} else {
					logger::warn("Unrecognized key: %s", event.key.keysym.sym);
				}

			default:
		}
	}
}

fn void? Game.update(&self) {
	uint time_to_wait = MILLIS_PER_FRAME - (sdl::getTicks() - self.millisecs_prev_frame);
	if (time_to_wait > 0 && time_to_wait <= MILLIS_PER_FRAME) {
		sdl::delay(time_to_wait);
	}

	double delta_time = (double)(sdl::getTicks() - self.millisecs_prev_frame) / 1000;
	self.millisecs_prev_frame = sdl::getTicks();
	player_position += player_velocity * (Vec2)delta_time;
}

fn void? Game.render(&self) {
	sdl::setRenderDrawColor(self.renderer, 21, 21, 21, 255);
	sdl::renderClear(self.renderer);
	sdl::renderClear(self.r|||)

	Surface* surface = sdl_image::load("./resources/images/tank-tiger-right.png");
	if (!surface) {
		logger::err("Failed to load image resource: %s", sdl_image::get_error());
	}
	defer sdl::freeSurface(surface);

	Texture* texture = sdl::createTextureFromSurface(self.renderer, surface);
	defer sdl::destroyTexture(texture);

	sdl::renderCopy(
		self.renderer,
		texture,
		null,
		&&{ .x = (int)player_position.x, .y = (int)player_position.y, .w = 32, .h = 32 }
	);

	sdl::renderPresent(self.renderer);
}

fn void Game.destroy(&self) {
	sdl::destroyRenderer(self.renderer);
	sdl::destroyWindow(self.window);
	sdl::quit();
}`)
	state.registerDoc("game.c3", source)
	state.registerDoc("sdl.c3", `module sdl;
typedef Window = void;
typedef Renderer = void;
typedef Texture = void;
typedef Surface = void;
enum WindowFlags { FULLSCREEN_DESKTOP }
enum RendererFlags { ACCELERATED, PRESENTVSYNC }
enum EventType { QUIT, KEYDOWN }
enum Keycode { ESCAPE }
struct DisplayMode { int w; int h; }
struct Event { EventType type; KeyEvent key; }
struct KeyEvent { KeySym keysym; }
struct KeySym { Keycode sym; }
fn int init(int flags) {}
fn void quit() {}
fn void getCurrentDisplayMode(int display, DisplayMode* mode) {}
fn Window* createWindow(String title, int x, int y, int w, int h, uint flags) {}
fn void destroyWindow(Window* window) {}
fn Renderer* createRenderer(Window* window, int index, uint flags) {}
fn void destroyRenderer(Renderer* renderer) {}
fn String getError() {}
fn bool pollEvent(Event* event) {}
fn uint getTicks() {}
fn void delay(uint ms) {}
fn void setRenderDrawColor(Renderer* renderer, int r, int g, int b, int a) {}
fn void renderClear(Renderer* renderer) {}
fn void renderPresent(Renderer* renderer) {}
fn void renderCopy(Renderer* renderer, Texture* texture, void* src, void* dst) {}
fn Texture* createTextureFromSurface(Renderer* renderer, Surface* surface) {}
fn void destroyTexture(Texture* texture) {}
fn void freeSurface(Surface* surface) {}
`)
	state.registerDoc("sdl_image.c3", `module sdl_image;
fn Surface* load(String path) {}
fn String get_error() {}
`)
	state.registerDoc("logger.c3", `module ge2d::logger;
fn void log(String message, args...) {}
fn void warn(String message, args...) {}
fn void err(String message, args...) {}
`)

	completionList := filterOutKeywordSuggestions(search.BuildCompletionList(
		context.CursorContext{
			Position: position,
			DocURI:   "game.c3",
		},
		&state.state,
	))

	assertCompletionLabels(t, completionList, "renderer", "Game.render", "Game.run")
	assertCompletionKind(t, completionList, "renderer", protocol.CompletionItemKindField)
	assertCompletionKind(t, completionList, "Game.render", protocol.CompletionItemKindMethod)
	assertCompletionKind(t, completionList, "Game.run", protocol.CompletionItemKindMethod)
}

func TestBuildCompletionList_bare_dot_method_self_in_short_function_suggests_methods(t *testing.T) {
	state := NewTestState()
	search := NewSearchWithoutLog()
	source, position := parseBodyWithCursor(`module app;

struct Logger {
	int allocator;
	int messages;
}

fn void Logger.log(&self, String message, args...) => self.log_internal(message, args);
fn void Logger.log_internal(&self, String message, args...) {}

fn void Logger.warn(&self, String message, args...) => self.|||
`)
	state.registerDoc("app.c3", source)

	completionList := filterOutKeywordSuggestions(search.BuildCompletionList(
		context.CursorContext{
			Position:          position,
			DocURI:            "app.c3",
			CompletionTrigger: ".",
		},
		&state.state,
	))

	assertCompletionLabels(t, completionList, "allocator", "messages", "Logger.log", "Logger.log_internal", "Logger.warn")
}

func TestBuildCompletionList_method_self_member_prefix_uses_lexical_receiver(t *testing.T) {
	state := NewTestState()
	search := NewSearchWithoutLog()
	state.registerDoc("interfacelist.c3", `module std::collections::interfacelist <Type>;

struct InterfaceList
{
	Type* entries;
}

fn void InterfaceList.clear(&self) {}
fn sz InterfaceList.len(&self) {}`)

	source, position := parseBodyWithCursor(`module ge2d::ecs;

import std::collections::interfacelist;

interface Component {}

alias ComponentList = interfacelist::InterfaceList{Component};

struct Entity
{
	ComponentList components;
}

macro void Entity.add_component(&self, Component component)
{
	self.c|||
}`)
	state.registerDoc("entity.c3", source)

	completionList := search.BuildCompletionList(
		context.CursorContext{
			Position: position,
			DocURI:   "entity.c3",
		},
		&state.state,
	)
	labels := completionLabelsByKind(completionList)

	assert.Contains(t, labels, "components")
	assert.NotContains(t, labels, "case")
	assert.NotContains(t, labels, "catch")
	assert.NotContains(t, labels, "continue")
}

func TestContainingFunctionRange_falls_back_to_text_for_bare_dot_after_control_flow_parse_collapse(t *testing.T) {
	state := NewTestState()
	source, position := parseBodyWithCursor(`module app;

fn void process_input()
{
	int e;
	while (true) {
		if (e > 0) {
			return;
		}
		e.|||
	}
}`)
	state.registerDoc("app.c3", source)
	doc := state.GetDoc("app.c3")

	functionRange, ok := containingFunctionRange(&doc, doc.URI, position, &state.state)

	require.True(t, ok)
	assert.Equal(t, symbols.NewRange(2, 0, 11, 1), functionRange)
}

func TestBuildCompletionList_is_safe_past_end_of_file(t *testing.T) {
	state := NewTestState()
	search := NewSearchWithoutLog()
	state.registerDoc(
		"app.c3",
		`module app;
fn void main()
{
}`,
	)

	completionList := search.BuildCompletionList(
		context.CursorContext{
			Position: symbols.Position{Line: 200, Character: 80},
			DocURI:   "app.c3",
		},
		&state.state,
	)

	assert.Empty(t, completionList)
}

// completionLabelsByKind groups completion item kinds by label so tests can
// assert duplicate labels from different scopes without losing kind detail.
func completionLabelsByKind(completionList []protocol.CompletionItem) map[string][]protocol.CompletionItemKind {
	labels := make(map[string][]protocol.CompletionItemKind)
	for _, item := range completionList {
		if item.Kind == nil {
			continue
		}

		labels[item.Label] = append(labels[item.Label], *item.Kind)
	}

	return labels
}

func Test_isCompletingAChain(t *testing.T) {
	cases := []struct {
		name                     string
		input                    string
		position                 symbols.Position
		expected                 bool
		expectedPreviousPosition symbols.Position
	}{
		{
			name:     "Writing blank line",
			input:    "\nw",
			position: buildPosition(3, 0),
			expected: false,
		},
		{
			name:     "Writing with previous sentence behind",
			input:    "w",
			position: buildPosition(2, 16),
			expected: false,
		},
		{
			name:                     "Writing a struct member (including dot)",
			input:                    "\naStruct.",
			position:                 buildPosition(3, 8),
			expected:                 true,
			expectedPreviousPosition: buildPosition(3, 6),
		},
		{
			name:                     "Writing a struct member (including dot + character)",
			input:                    "\naStruct.w",
			position:                 buildPosition(3, 9),
			expected:                 true,
			expectedPreviousPosition: buildPosition(3, 6),
		},
	}

	source := `
	int value = 1;`

	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			doc := document.NewDocument("test.c3", source+tt.input)
			result, previousPosition := isCompletingAChain(&doc, tt.position)

			assert.Equal(
				t,
				tt.expected,
				result,
			)
			assert.Equal(
				t,
				tt.expectedPreviousPosition,
				previousPosition,
				"Previous position should be just before last character.",
			)
		})
	}
}

func Test_isCompletingAModulePath(t *testing.T) {
	cases := []struct {
		name     string
		input    string
		position symbols.Position
		expected bool
	}{
		{
			name:     "Writing blank line",
			input:    "\nw",
			position: buildPosition(2, 1),
			expected: true,
		},
		{
			name:     "Writing single character, may be a module path",
			input:    "w",
			position: buildPosition(1, 1),
			expected: true,
		},
		{
			name:     "Writing a dot character, invalidates writing a path",
			input:    "w.",
			position: buildPosition(1, 2),
			expected: false,
		},
		{
			name:     "Writing a module name (including one :)",
			input:    "aModule:",
			position: buildPosition(1, 8),
			expected: true,
		},
		{
			name:     "Writing a module name (including both ::)",
			input:    "aModule::",
			position: buildPosition(1, 9),
			expected: true,
		},
		{
			name:     "Writing a module name (including :: + character)",
			input:    "aModule::A",
			position: buildPosition(1, 10),
			expected: true,
		},
		{
			name:     "Having a previous sentence with module path does not interfere",
			input:    "app::what=1; a.",
			position: buildPosition(1, 15),
			expected: false,
		},
		{
			name:     "Having a previous sentence with module path does not interfere 2",
			input:    "app::what=1; aModule::A",
			position: buildPosition(1, 23),
			expected: true,
		},
		{
			name:     "Having a previous sentence with module path does not interfere 3",
			input:    "app::what=1; aModule",
			position: buildPosition(1, 20),
			expected: true,
		},
	}

	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			doc := document.NewDocument("test.c3", tt.input)
			result, _ := isCompletingAModulePath(&doc, tt.position)

			assert.Equal(
				t,
				tt.expected,
				result,
			)
		})
	}
}

func Test_extractModulePath(t *testing.T) {
	cases := []struct {
		name     string
		input    string
		expected option.Option[symbols.ModulePath]
	}{
		{
			name:     "Writing single character, may be a module path",
			input:    "w",
			expected: option.None[symbols.ModulePath](),
		},
		{
			name:     "Writing a dot character, invalidates writing a path",
			input:    "w.",
			expected: option.None[symbols.ModulePath](),
		},
		{
			name:     "Writing a module name (including one :)",
			input:    "aModule:",
			expected: option.None[symbols.ModulePath](),
		},
		{
			name:     "Writing a module name (including both ::)",
			input:    "aModule::",
			expected: option.Some[symbols.ModulePath](symbols.NewModulePathFromString("aModule")),
		},
		{
			name:     "Writing a module name (including :: + character)",
			input:    "aModule::A",
			expected: option.Some[symbols.ModulePath](symbols.NewModulePathFromString("aModule")),
		},
		{
			name:     "Writing a nested module path uses last separator",
			input:    "std::io::epr",
			expected: option.Some[symbols.ModulePath](symbols.NewModulePathFromString("std::io")),
		},
	}

	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			result := extractExplicitModulePath(tt.input)

			assert.Equal(
				t,
				tt.expected,
				result,
			)
		})
	}
}

func Test_modulePathCompletionContextFromSentence(t *testing.T) {
	context := modulePathCompletionContextFromSentence("std::io::epr")

	require.True(t, context.modulePath.IsSome())
	assert.Equal(t, symbols.NewModulePathFromString("std::io"), context.modulePath.Get())
	assert.Equal(t, "epr", context.prefix)
}

func TestBuildCompletionList_should_return_nil_when_cursor_is_in_literal(t *testing.T) {
	state := NewTestState()
	search := NewSearchWithoutLog()
	state.registerDoc(
		"test.c3",
		`module foo;
		printf("main.");`,
	)

	completionList := search.BuildCompletionList(
		context.CursorContext{
			Position:  buildPosition(2, 15),
			DocURI:    "test.c3",
			IsLiteral: true,
		},
		&state.state)

	assert.Equal(t, 0, len(completionList))
}

func TestBuildCompletionList_suppressesCommentsStringsAndNonTriggerPunctuation(t *testing.T) {
	cases := []struct {
		name   string
		source string
	}{
		{
			name: "raw string",
			source: `module app;
fn void main()
{
	String text = ` + "`" + `module hello;|||
	` + "`" + `;
}`,
		},
		{
			name: "line comment",
			source: `module app;
fn void main()
{
	int value = 1; // contract[2:^4]|||
}`,
		},
		{
			name: "line comment first delimiter",
			source: `module app;
fn void main()
{
	int value = 1; |||// contract[2:^4]
}`,
		},
		{
			name: "line comment second delimiter",
			source: `module app;
fn void main()
{
	int value = 1; /|||/ contract[2:^4]
}`,
		},
		{
			name: "block comment",
			source: `module app;
fn void main()
{
	/* parser::parse();||| */
}`,
		},
		{
			name: "c3 block comment",
			source: `module app;
<*
 parser::parse();|||
*>
fn void main()
{
	int value = 1;
}`,
		},
		{
			name: "semicolon punctuation",
			source: `module app;
fn void main()
{
	int value = 1;|||
}`,
		},
		{
			name: "cursor on semicolon punctuation",
			source: `module app;
fn void main()
{
	int value = 1|||;
}`,
		},
		{
			name: "bang punctuation",
			source: `module app;
fn void main()
{
	maybe()!|||;
}`,
		},
		{
			name: "cursor on bang punctuation",
			source: `module app;
fn void main()
{
	maybe()|||!;
}`,
		},
	}

	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			source, position := parseBodyWithCursor(tt.source)
			state := NewTestState()
			search := NewSearchWithoutLog()
			state.registerDoc("app.c3", source)

			completionList := search.BuildCompletionList(
				context.BuildFromDocumentPosition(
					position.ToLSPPosition(),
					"app.c3",
					&state.state,
				),
				&state.state)

			assert.Empty(t, completionList)
		})
	}
}

func TestBuildCompletionList_preservesSemanticTriggerContexts(t *testing.T) {
	completionList := filterOutKeywordSuggestions(CompleteAtCursor(`module app;

struct Token
{
	int pos;
	int len;
}

fn void parse()
{
	Token token;
	token.|||
}`))

	assertCompletionLabels(t, completionList, "pos", "len")
}

func TestBuildCompletionList_existingDotTriggerCompletesReceiverChains(t *testing.T) {
	sourceWithCursors := `module app;

struct Buffer
{
	int len;
}

struct Lexer
{
	Buffer buffer;
}

struct ContractLexer
{
	Lexer lexer;
	String description;
}

struct Token
{
	TokenKind kind;
}

fn void ContractLexer.init(&self, String contract) {}

fn void parse()
{
	ContractLexer cl;
	cl|||.init("value");
	cl.lexer@@@.buffer;
	cl.lexer.buffer###.len;
	Token next;
	next%%%.kind;
}`
	source, initPosition := parseBodyWithCursor(sourceWithCursors)
	lexerSource, lexerPosition := parseBodyWithCursor(strings.Replace(strings.Replace(sourceWithCursors, "|||", "", 1), "@@@", "|||", 1))
	bufferSource, bufferPosition := parseBodyWithCursor(strings.Replace(strings.ReplaceAll(strings.Replace(sourceWithCursors, "|||", "", 1), "@@@", ""), "###", "|||", 1))
	nextSource, nextPosition := parseBodyWithCursor(strings.Replace(strings.ReplaceAll(strings.ReplaceAll(strings.Replace(sourceWithCursors, "|||", "", 1), "@@@", ""), "###", ""), "%%%", "|||", 1))
	source = strings.ReplaceAll(strings.ReplaceAll(strings.ReplaceAll(source, "@@@", ""), "###", ""), "%%%", "")
	require.Equal(t, source, strings.ReplaceAll(strings.ReplaceAll(lexerSource, "###", ""), "%%%", ""))
	require.Equal(t, source, strings.ReplaceAll(bufferSource, "%%%", ""))
	require.Equal(t, source, nextSource)

	state := NewTestState()
	search := NewSearchWithoutLog()
	state.registerDoc("app.c3", source)

	completeAtDot := func(position symbols.Position) []protocol.CompletionItem {
		return filterOutKeywordSuggestions(search.BuildCompletionList(
			context.CursorContext{
				Position:          position,
				DocURI:            "app.c3",
				CompletionTrigger: ".",
			},
			&state.state,
		))
	}

	assertCompletionLabels(t, completeAtDot(initPosition), "ContractLexer.init", "lexer", "description")
	assertCompletionLabels(t, completeAtDot(lexerPosition), "buffer")
	assertCompletionLabels(t, completeAtDot(bufferPosition), "len")
	assertCompletionLabels(t, completeAtDot(nextPosition), "kind")
}

func TestBuildCompletionList_builtinStringLenMember(t *testing.T) {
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
	lexer.buffer.|||
}`)
	state.registerDoc("app.c3", source)

	completionList := filterOutKeywordSuggestions(search.BuildCompletionList(
		context.CursorContext{
			Position:          position,
			DocURI:            "app.c3",
			CompletionTrigger: ".",
		},
		&state.state,
	))

	assertCompletionLabels(t, completionList, "len")
}

func TestBuildCompletionList_builtinStringLenWithIndexedStringType(t *testing.T) {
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
	lexer.buffer.|||
}`)
	state.registerDoc("app.c3", source)

	completionList := filterOutKeywordSuggestions(search.BuildCompletionList(
		context.CursorContext{
			Position:          position,
			DocURI:            "app.c3",
			CompletionTrigger: ".",
		},
		&state.state,
	))
	labels := completionLabelsByKind(completionList)

	assert.Contains(t, labels, "len")
	assert.Contains(t, labels, "String.contains")
}

func TestBuildCompletionList_existingDotTriggerCompletesImportedReceiverChains(t *testing.T) {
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
	int pos;
	int len;
}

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
fn Token? ContractLexer.next(&self) {}
`)

	sourceWithCursors := `module parser::decl;
import lexer;

fn void parse_contract_decl()
{
	ContractLexer cl;
	cl|||.init("value");
	int total_inner_len = cl.lexer@@@.buffer.len;
	Token next;
	next%%%.kind;
}`
	source, initPosition := parseBodyWithCursor(sourceWithCursors)
	lexerSource, lexerPosition := parseBodyWithCursor(strings.Replace(strings.Replace(sourceWithCursors, "|||", "", 1), "@@@", "|||", 1))
	nextSource, nextPosition := parseBodyWithCursor(strings.Replace(strings.ReplaceAll(strings.Replace(sourceWithCursors, "|||", "", 1), "@@@", ""), "%%%", "|||", 1))
	source = strings.ReplaceAll(strings.ReplaceAll(source, "@@@", ""), "%%%", "")
	require.Equal(t, source, strings.ReplaceAll(lexerSource, "%%%", ""))
	require.Equal(t, source, nextSource)
	state.registerDoc("decl.c3", source)

	completeAtDot := func(position symbols.Position) []protocol.CompletionItem {
		return filterOutKeywordSuggestions(search.BuildCompletionList(
			context.CursorContext{
				Position:          position,
				DocURI:            "decl.c3",
				CompletionTrigger: ".",
			},
			&state.state,
		))
	}

	assertCompletionLabels(t, completeAtDot(initPosition), "ContractLexer.init", "lexer", "description")
	assertCompletionLabels(t, completeAtDot(lexerPosition), "buffer")
	assertCompletionLabels(t, completeAtDot(nextPosition), "kind")
}

func TestBuildCompletionList_importedImplicitEnumMembers(t *testing.T) {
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
	source, position := parseBodyWithCursor(`module parser::decl;
import lexer;

fn void parse(Token next)
{
	if (next.kind == RE|||) {}
}`)
	state.registerDoc("decl.c3", source)

	completionList := filterOutKeywordSuggestions(search.BuildCompletionList(
		context.CursorContext{
			Position: position,
			DocURI:   "decl.c3",
		},
		&state.state,
	))
	labels := completionLabelsByKind(completionList)

	assert.Contains(t, labels, "RETURN")
}

func TestBuildCompletionList_existingDotTriggerCompletesRealParserContractLexerShape(t *testing.T) {
	state := NewTestState()
	search := NewSearchWithoutLog()
	state.registerDoc("ast.c3", `module parser::ast;`)
	state.registerDoc("plog.c3", `module parser::plog; fn void debug(String message, ...) {}`)
	state.registerDoc("constants.c3", `module parser::constants;`)
	state.registerDoc("workspace.c3", `module parser::workspace;`)
	state.registerDoc("list.c3", `module std::collections::list;

def List{Type} = Type[];
fn void List.tinit(&self) {}
`)
	state.registerDoc("string.c3", `module std::core;

typedef String = inline char[];
fn bool String.contains(String self, String substr) {}
`)
	state.registerDoc("lexer.c3", `module lexer;
import parser::plog;

enum TokenKind : ushort
{
	IDENT,
	RETURN,
	EOF,
}

struct Token
{
	TokenKind kind;
	int pos;
	int len;
}

struct Lexer
{
	String buffer;
}

fn Token? Lexer.next(&self) {}

struct ContractLexer
{
	Lexer lexer;
	String description;
}

<*
 @require contract.len >= 4 : "Contract must contain at least 4 chars"
*>
fn void ContractLexer.init(&self, String contract)
{
	String inner = contract[2:^4];
	plog::debug("ContractLexer - string = %s", inner);
	self.description = inner;
}

fn Token? ContractLexer.next(&self) => self.lexer.next();
`)

	sourceWithCursors := `module parser::parser;
import parser::ast;
import lexer;
import parser::plog;
import parser::constants;
import std::collections::list;
import parser::workspace @norecurse;
import std::io;

fn void parse_contract_decl()
{
	Token contract_token;
	List{Token} contract_tokens;
	contract_tokens.tinit();
	ContractLexer cl;
	cl|||.init(slice);
	int first_at_index = total_inner_len - cl.lexer@@@.buffer###.len;
	while (try next = cl.next())
	{
		if (next%%%.kind == RETURN) {}
	}
}`
	source, initPosition := parseBodyWithCursor(sourceWithCursors)
	lexerSource, lexerPosition := parseBodyWithCursor(strings.Replace(strings.Replace(sourceWithCursors, "|||", "", 1), "@@@", "|||", 1))
	bufferSource, bufferPosition := parseBodyWithCursor(strings.Replace(strings.ReplaceAll(strings.Replace(sourceWithCursors, "|||", "", 1), "@@@", ""), "###", "|||", 1))
	nextSource, nextPosition := parseBodyWithCursor(strings.Replace(strings.ReplaceAll(strings.ReplaceAll(strings.Replace(sourceWithCursors, "|||", "", 1), "@@@", ""), "###", ""), "%%%", "|||", 1))
	source = strings.ReplaceAll(strings.ReplaceAll(strings.ReplaceAll(source, "@@@", ""), "###", ""), "%%%", "")
	require.Equal(t, source, strings.ReplaceAll(strings.ReplaceAll(lexerSource, "###", ""), "%%%", ""))
	require.Equal(t, source, strings.ReplaceAll(bufferSource, "%%%", ""))
	require.Equal(t, source, nextSource)
	state.registerDoc("decl.c3", source)

	completeAtDot := func(position symbols.Position) []protocol.CompletionItem {
		return filterOutKeywordSuggestions(search.BuildCompletionList(
			context.CursorContext{
				Position:          position,
				DocURI:            "decl.c3",
				CompletionTrigger: ".",
			},
			&state.state,
		))
	}

	assertCompletionLabels(t, completeAtDot(initPosition), "ContractLexer.init", "lexer", "description")
	assertCompletionLabels(t, completeAtDot(lexerPosition), "buffer")
	bufferCompletions := completeAtDot(bufferPosition)
	assertCompletionLabels(t, bufferCompletions, "len", "String.contains")
	assert.Len(t, completionLabelsByKind(bufferCompletions)["String.contains"], 1)
	assertCompletionLabels(t, completeAtDot(nextPosition), "kind")
}

func TestBuildCompletionList_existingModuleSeparatorTriggerCompletesModuleMembers(t *testing.T) {
	state := NewTestState()
	search := NewSearchWithoutLog()
	state.registerDoc("parser_tests.c3", `module parser_tests;

fn int count_kind(ModuleSection* section, NodeKind kind) {}
macro Attribute* @attr(AliasDecl* decl, int index) {}
`)

	sourceWithCursors := `module decl_tests @test;
import parser_tests;

fn void parse()
{
	parser_tests|||::count_kind(null, 0);
	parser_tests:@@@:count_kind(null, 0);
}`
	source, firstColonPosition := parseBodyWithCursor(sourceWithCursors)
	secondColonSource, secondColonPosition := parseBodyWithCursor(strings.Replace(strings.Replace(sourceWithCursors, "|||", "", 1), "@@@", "|||", 1))
	source = strings.ReplaceAll(source, "@@@", "")
	require.Equal(t, source, secondColonSource)
	state.registerDoc("app.c3", source)

	completeAtColon := func(position symbols.Position) []protocol.CompletionItem {
		return filterOutKeywordSuggestions(search.BuildCompletionList(
			context.CursorContext{
				Position:          position,
				DocURI:            "app.c3",
				CompletionTrigger: ":",
			},
			&state.state,
		))
	}

	assertCompletionLabels(t, completeAtColon(firstColonPosition), "count_kind", "@attr")
	assertCompletionLabels(t, completeAtColon(secondColonPosition), "count_kind", "@attr")
}

func TestBuildCompletionList_stdCoreTestModuleAliasMembers(t *testing.T) {
	state := NewTestState()
	search := NewSearchWithoutLog()
	state.registerDoc("test.c3", `module std::core::test;

macro void eq(left, right) {}
macro void ne(left, right) {}
macro void gt(left, right) {}
`)
	source, position := parseBodyWithCursor(`module decl_tests @test;

fn void parse()
{
	test::|||
}`)
	state.registerDoc("app.c3", source)

	completionList := filterOutKeywordSuggestions(search.BuildCompletionList(
		context.CursorContext{
			Position: position,
			DocURI:   "app.c3",
		},
		&state.state,
	))

	assertCompletionLabels(t, completionList, "eq", "ne", "gt")
}

func TestBuildCompletionList_suggests_C3_keywords(t *testing.T) {
	cases := []struct {
		input    string
		expected []string
	}{
		{input: "vo", expected: []string{"void"}},
		{input: "bo", expected: []string{"bool"}},
		{input: "ch", expected: []string{"char"}},
		{input: "do", expected: []string{"double", "do"}},
		{input: "fl", expected: []string{"float", "float16", "float128"}},
		{input: "ic", expected: []string{"ichar"}},
		{input: "in", expected: []string{"int", "int128", "inline"}},
		{input: "ipt", expected: []string{"iptr"}},
		{input: "lo", expected: []string{"long"}},
		{input: "sh", expected: []string{"short"}},
		{input: "sz", expected: []string{"sz"}},
		{input: "uin", expected: []string{"uint", "uint128"}},
		{input: "ul", expected: []string{"ulong"}},
		{input: "unt", expected: []string{"untypedlist"}},
		{input: "up", expected: []string{"uptr"}},
		{input: "ush", expected: []string{"ushort"}},
		{input: "us", expected: []string{"usz", "ushort"}},
		{input: "an", expected: []string{"any"}},
		{input: "al", expected: []string{"alias"}},
		{input: "type", expected: []string{"typeid", "typedef"}},
		{input: "ass", expected: []string{"assert"}},
		{input: "as", expected: []string{"asm", "assert"}},
		{input: "bit", expected: []string{"bitstruct"}},
		{input: "br", expected: []string{"break"}},
		{input: "ca", expected: []string{"case", "catch"}},
		{input: "con", expected: []string{"const", "continue"}},
		{input: "de", expected: []string{"default", "defer"}},
		{input: "ty", expected: []string{"typedef", "typeid"}},
		{input: "d", expected: []string{"default", "defer", "do", "double"}},
		{input: "el", expected: []string{"else"}},
		{input: "en", expected: []string{"enum"}},
		{input: "ex", expected: []string{"extern"}},
		{input: "fa", expected: []string{"false", "fault"}},
		{input: "fo", expected: []string{"for", "foreach", "foreach_r"}},
		{input: "tl", expected: []string{"tlocal"}},
		{input: "im", expected: []string{"import"}},
		{input: "ma", expected: []string{"macro"}},
		{input: "mo", expected: []string{"module"}},
		{input: "ne", expected: []string{"nextcase"}},
		{input: "nu", expected: []string{"null"}},
		{input: "re", expected: []string{"return"}},
		{input: "sta", expected: []string{"static"}},
		{input: "str", expected: []string{"struct"}},
		{input: "sw", expected: []string{"switch"}},
		{input: "tru", expected: []string{"true"}},
		{input: "tr", expected: []string{"true", "try"}},
		{input: "un", expected: []string{"union", "untypedlist"}},
		{input: "va", expected: []string{"var"}},
		{input: "wh", expected: []string{"while"}},
		{input: "$Ty", expected: []string{"$Typeof", "$Typefrom"}},
		{input: "$exp", expected: []string{"$expand"}},
		{input: "$ref", expected: []string{"$reflect"}},
		/*
			"$alignof", "$assert", "$case", "$default",
			"$defined", "$echo", "$embed", "$exec",
			"$else", "$endfor", "$endforeach", "$endif",
			"$endswitch", "$eval", "$evaltype", "$error",
			"$extnameof", "$for", "$foreach", "$if",
			"$include", "$nameof", "$offsetof", "$qnameof",
			"$sizeof", "$stringify", "$switch", "$typefrom",
			"$typeof", "$vacount", "$vatype", "$vaconst",
			"$varef", "$vaarg", "$vaexpr", "$vasplat",*/
	}

	state := NewTestState()
	search := NewSearchWithoutLog()

	for _, tt := range cases {
		t.Run(fmt.Sprintf("Should suggest C3 keywords: %s", strings.Join(tt.expected, ", ")), func(t *testing.T) {
			state.registerDoc(
				"test.c3",
				tt.input,
			)

			position := buildPosition(1, 1) // Cursor after `<input>|`

			completionList := search.BuildCompletionList(
				context.CursorContext{
					Position: position,
					DocURI:   "test.c3",
				},
				&state.state)

			expectedMap := make(map[string]bool)
			for _, exp := range tt.expected {
				expectedMap[exp] = true
			}

			for _, item := range completionList {
				assert.Equal(t, protocol.CompletionItemKindKeyword, *item.Kind)
				if _, exists := expectedMap[item.Label]; !exists {
					t.Errorf("unexpected completion: %s", item.Label)
				} else {
					delete(expectedMap, item.Label)
				}
			}

			if len(expectedMap) > 0 {
				t.Errorf("missing expected completions: %v", expectedMap)
			}
		})
	}
}

func TestBuildCompletionList_suggests_C3_attributes(t *testing.T) {
	completionList := CompleteAtCursor(`@c|||`)

	labels := completionLabelsByKind(completionList)

	assert.Contains(t, labels, "@cname")
	assert.Contains(t, labels["@cname"], protocol.CompletionItemKindKeyword)
}

func TestBuildCompletionList_replaces_full_prefixed_language_token(t *testing.T) {
	cases := []struct {
		name          string
		input         string
		label         string
		expectedRange protocol.Range
	}{
		{
			name:          "at-prefixed attributes include the typed at sign",
			input:         `@d|||`,
			label:         "@dynamic",
			expectedRange: protocol_utils.NewLSPRange(0, 0, 0, 2),
		},
		{
			name:          "dollar-prefixed keywords include the typed dollar sign",
			input:         `$Ty|||`,
			label:         "$Typeof",
			expectedRange: protocol_utils.NewLSPRange(0, 0, 0, 3),
		},
	}

	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			completionList := CompleteAtCursor(tt.input)
			for _, item := range completionList {
				if item.Label != tt.label {
					continue
				}

				textEdit, ok := item.TextEdit.(protocol.TextEdit)
				require.True(t, ok, "expected %q to provide an explicit text edit", tt.label)
				assert.Equal(t, tt.label, textEdit.NewText)
				assert.Equal(t, tt.expectedRange, textEdit.Range)
				return
			}

			require.Failf(t, "missing completion", "expected completion %q", tt.label)
		})
	}
}

func TestBuildCompletionList_suggests_at_named_macros_with_at_prefix(t *testing.T) {
	completionList := CompleteAtCursor(`
macro @test() {}

fn void main() {
	@t|||
}`)

	labels := completionLabelsByKind(filterOutKeywordSuggestions(completionList))

	assert.Contains(t, labels, "@test")
	assert.Contains(t, labels["@test"], protocol.CompletionItemKindFunction)
}

func TestBuildCompletionList_lists_current_method_self_once(t *testing.T) {
	state := NewTestState()
	search := NewSearchWithoutLog()

	currentSource, position := parseBodyWithCursor(`
module app;

struct HitRecord {}
struct HittableList {}
struct Ray {}
struct Vec3 {}
struct Sphere {}
struct Allocator {}

fn void HitRecord.set_face_normal(&self, Ray r, Vec3 outward_normal) @inline
{
	self.front_facing = true;
}

fn void HittableList.init(&self, Allocator alloc)
{
	self.items.init(alloc);
}

fn void HittableList.free(&self)
{
	self.items.free();
}

fn void HittableList.push(&self, Sphere item) @inline
{
	sel|||
}

fn bool HittableList.hit(
	&self,
	Ray r,
	Interval ray_t,
	HitRecord* record
) @inline
{
	bool hit_anything     = false;
	double closest_so_far = ray_t.max;

	foreach (&object : self.items)
	{
		HitRecord new_rec;
		if (!object.hit(r, { ray_t.min, closest_so_far }, &new_rec)) continue;

		hit_anything = true;
		closest_so_far = new_rec.t;
		*record = new_rec;
	}

	return hit_anything;
}`)
	state.registerDoc("hittable.c3", currentSource)
	state.registerDoc(
		"other_same_module.c3",
		`module app;

struct Other {}

fn void Other.noise(&self)
{
	// Keep this function range overlapping the cursor line in hittable.c3.
	int a00 = 0;
	int a01 = 1;
	int a02 = 2;
	int a03 = 3;
	int a04 = 4;
	int a05 = 5;
	int a06 = 6;
	int a07 = 7;
	int a08 = 8;
	int a09 = 9;
	int a10 = 10;
	int a11 = 11;
	int a12 = 12;
	int a13 = 13;
	int a14 = 14;
	int a15 = 15;
	int a16 = 16;
	int a17 = 17;
	int a18 = 18;
	int a19 = 19;
	int a20 = 20;
	int a21 = 21;
	int a22 = 22;
	int a23 = 23;
	int a24 = 24;
	int a25 = 25;
	int a26 = 26;
	int a27 = 27;
	int a28 = 28;
	int a29 = 29;
	int a30 = 30;
	int a31 = 31;
	int a32 = 32;
	int a33 = 33;
	int a34 = 34;
	int a35 = 35;
	int a36 = 36;
	int a37 = 37;
	int a38 = 38;
	int a39 = 39;
	int a40 = 40;
}`)

	completionList := filterOutKeywordSuggestions(search.BuildCompletionList(
		context.CursorContext{
			Position: position,
			DocURI:   "hittable.c3",
		},
		&state.state,
	))

	selfCount := 0
	for _, item := range completionList {
		if item.Label == "self" {
			selfCount++
			require.NotNil(t, item.Kind)
			assert.Equal(t, protocol.CompletionItemKindVariable, *item.Kind)
		}
	}

	assert.Equal(t, 1, selfCount, "expected only the current method receiver in completion list, got: %v", completionList)
}

func TestBuildCompletionList_foreach_item_from_generic_typedef_has_resolved_type(t *testing.T) {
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
		pix|||
	}
}`)
	state.registerDoc("app.c3", source)

	completionList := filterOutKeywordSuggestions(search.BuildCompletionList(
		context.CursorContext{
			Position: position,
			DocURI:   "app.c3",
		},
		&state.state,
	))

	for _, item := range completionList {
		if item.Label != "pixel" {
			continue
		}

		require.NotNil(t, item.Detail)
		assert.Equal(t, "uint*", *item.Detail)
		return
	}

	require.Failf(t, "missing foreach item completion", "expected pixel in %v", completionList)
}

func TestBuildCompletionList_foreach_item_dot_completion_uses_resolved_type(t *testing.T) {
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

struct Pixel
{
	uint value;
}

typedef ColorBuffer = List{Pixel};

fn void ColorBuffer.clear_color(&self, uint color) {
	foreach (&pixel : self.entries) {
		pixel.|||
	}
}`)
	state.registerDoc("app.c3", source)

	completionList := filterOutKeywordSuggestions(search.BuildCompletionList(
		context.CursorContext{
			Position: position,
			DocURI:   "app.c3",
		},
		&state.state,
	))

	assertCompletionLabels(t, completionList, "value")
	assertCompletionKind(t, completionList, "value", protocol.CompletionItemKindField)
}

func TestBuildCompletionList_foreach_item_from_generic_alias_uses_element_interface_type(t *testing.T) {
	state := NewTestState()
	search := NewSearchWithoutLog()
	state.registerDoc(
		"interfacelist.c3",
		`module std::collections::interfacelist <Type>;

struct InterfaceList
{
	Type* entries;
}

fn void InterfaceList.clear(&self) {}
fn sz InterfaceList.len(&self) {}`,
	)

	source, position := parseBodyWithCursor(`module app;
import std::collections::interfacelist;

alias DayList = interfacelist::InterfaceList{Day};

interface Day
{
	fn int day();
	fn String title();
	fn String part1();
	fn String part2();
}

struct YearHarness
{
	DayList days;
}

fn void YearHarness.to_format(&self)
{
	foreach (day : self.days) {
		day.|||
	}
}`)
	state.registerDoc("app.c3", source)

	completionList := filterOutKeywordSuggestions(search.BuildCompletionList(
		context.CursorContext{
			Position: position,
			DocURI:   "app.c3",
		},
		&state.state,
	))

	assertCompletionLabels(t, completionList, "day", "part1", "part2", "title")
	assertCompletionKind(t, completionList, "day", protocol.CompletionItemKindFunction)
	assertCompletionLabelMissing(t, completionList, "InterfaceList.clear")
	assertCompletionLabelMissing(t, completionList, "InterfaceList.len")
}

func TestBuildCompletionList(t *testing.T) {
	state := NewTestState()
	search := NewSearchWithoutLog()

	t.Run("Should suggest global variable only once when completing in a function", func(t *testing.T) {
		source, position := parseBodyWithCursor(`module gfx;

import std::io;
import std::collections::list;
import sdl3;
import sdl3::event;
import sdl3::init_flags;
import sdl3::window_flags;
import sdl3::keycode;

Window* window;
Renderer* renderer;
bool is_running;
int window_width  = 800;
int window_height = 600;

struct ColorBuffer {
	List{uint} buffer;
}

fn void ColorBuffer.reserve(&self, sz capacity) @inline => self.buffer.reserve(capacity);
fn void ColorBuffer.free(&self) @inline => self.buffer.free();

ColorBuffer color_buffer = { .buffer = list::ONHEAP{uint} };

faultdef SDL_RENDER_INIT_FAILED;

fn void? initialize_sdl() {
	window = sdl3::create_window(
		"Graphics Programming from Scratch",
		800,
		600,
		{ .borderless }
	)!;

	renderer = sdl3::create_renderer(window)!;
}

fn void setup()
{
	initialize_sdl()!;
	color_buffer.reserve((sz)window_width * window_height);
	colo|||
}`)
		state.registerDoc("test.c3", source)

		completionList := filterOutKeywordSuggestions(search.BuildCompletionList(
			context.CursorContext{
				Position: position,
				DocURI:   "test.c3",
			},
			&state.state,
		))

		matches := 0
		for _, item := range completionList {
			if item.Label == "color_buffer" {
				matches++
			}
		}

		assert.Equal(t, 1, matches, "completion list: %#v", completionList)
	})

	t.Run("Should suggest variable names defined in module", func(t *testing.T) {
		source := `
		int? variable = 3;
		float xanadu = 10.0;
		<* doc *>
		float* documented = &xanadu;
		<* const doc *>
		const int MY_CONST = 100;`
		expectedVarKind := protocol.CompletionItemKindVariable
		expectedConstKind := protocol.CompletionItemKindConstant
		cases := []struct {
			input    string
			expected protocol.CompletionItem
		}{
			{"v", protocol.CompletionItem{Label: "variable", Kind: &expectedVarKind, Detail: cast.ToPtr("int?")}},
			{"va", protocol.CompletionItem{Label: "variable", Kind: &expectedVarKind, Detail: cast.ToPtr("int?")}},
			{"x", protocol.CompletionItem{Label: "xanadu", Kind: &expectedVarKind, Detail: cast.ToPtr("float")}},
			{"docu", protocol.CompletionItem{Label: "documented", Kind: &expectedVarKind, Detail: cast.ToPtr("float*"), Documentation: asMarkdown("doc")}},
			{"MY_C", protocol.CompletionItem{Label: "MY_CONST", Kind: &expectedConstKind, Detail: cast.ToPtr("int"), Documentation: asMarkdown("const doc")}},
		}

		for n, tt := range cases {
			t.Run(fmt.Sprintf("Case #%d", n), func(t *testing.T) {
				state.registerDoc(
					"test.c3",
					source+"\n"+tt.input,
				)

				position := buildPosition(8, 1) // Cursor after `v|`

				completionList := search.BuildCompletionList(
					context.CursorContext{
						Position: position,
						DocURI:   "test.c3",
					},
					&state.state)

				filteredCompletionList := filterOutKeywordSuggestions(completionList)

				assert.Equal(t, 1, len(filteredCompletionList))
				assert.Equal(t, tt.expected, filteredCompletionList[0])
			})
		}
	})

	t.Run("Should suggest variable names defined in module and inside current function", func(t *testing.T) {
		source := `
		int variable = 3;
		fn void main() {
			int value = 4;`
		expectedKind := protocol.CompletionItemKindVariable
		cases := []struct {
			input    string
			expected []protocol.CompletionItem
		}{
			{"v", []protocol.CompletionItem{
				{Label: "value", Kind: &expectedKind, Detail: cast.ToPtr("int")},
				{Label: "variable", Kind: &expectedKind, Detail: cast.ToPtr("int")},
			}},
			{"val", []protocol.CompletionItem{
				{Label: "value", Kind: &expectedKind, Detail: cast.ToPtr("int")},
			}},
		}

		for n, tt := range cases {
			t.Run(fmt.Sprintf("Case #%d", n), func(t *testing.T) {
				state.registerDoc(
					"test.c3",
					source+"\n"+tt.input+"\n}",
				)
				position := buildPosition(5, uint(len(tt.input))) // Cursor after `<input>|`

				completionList := search.BuildCompletionList(
					context.CursorContext{
						Position: position,
						DocURI:   "test.c3",
					},
					&state.state)

				filteredCompletionList := filterOutKeywordSuggestions(completionList)

				assert.Equal(t, len(tt.expected), len(filteredCompletionList))
				assert.Equal(t, tt.expected, filteredCompletionList)
			})
		}
	})

	t.Run("Should suggest constant names defined inside current function", func(t *testing.T) {
		source := `module app;

fn void main()
{
	const int MAX_FAILURES = 10;
	MAX_|||
}`

		completionList := filterOutKeywordSuggestions(CompleteAtCursor(source))

		expectedKind := protocol.CompletionItemKindConstant
		assert.Equal(t, []protocol.CompletionItem{
			{Label: "MAX_FAILURES", Kind: &expectedKind, Detail: cast.ToPtr("int")},
		}, completionList)
	})

	t.Run("Should suggest function names", func(t *testing.T) {
		sourceStart := `
		fn void process(){}
		fn void main() {`
		sourceEnd := `
		}`

		expectedKind := protocol.CompletionItemKindFunction
		cases := []struct {
			input    string
			expected []protocol.CompletionItem
		}{
			{"p", []protocol.CompletionItem{
				{Label: "process", Kind: &expectedKind, Detail: cast.ToPtr("fn void()"), Documentation: nil},
			}},
			{"proc", []protocol.CompletionItem{
				{Label: "process", Kind: &expectedKind, Detail: cast.ToPtr("fn void()"), Documentation: nil},
			}},
		}

		for n, tt := range cases {
			t.Run(fmt.Sprintf("Case #%d", n), func(t *testing.T) {
				state.registerDoc(
					"test.c3",
					sourceStart+"\n"+tt.input+"\n"+sourceEnd,
				)
				position := buildPosition(4, uint(len(tt.input))) // Cursor after `<input>|`

				completionList := search.BuildCompletionList(
					context.CursorContext{
						Position: position,
						DocURI:   "test.c3",
					},
					&state.state)

				assert.Equal(t, len(tt.expected), len(completionList))
				assert.Equal(t, tt.expected, completionList)
			})
		}
	})

	t.Run("Should suggest function names with documentation", func(t *testing.T) {
		sourceStart := `
		<* abc *>
		fn void process(){}
		fn void main() {`
		sourceEnd := `
		}`

		expectedKind := protocol.CompletionItemKindFunction
		cases := []struct {
			input    string
			expected []protocol.CompletionItem
		}{
			{"p", []protocol.CompletionItem{
				{Label: "process", Kind: &expectedKind, Detail: cast.ToPtr("fn void()"), Documentation: asMarkdown("abc")},
			}},
			{"proc", []protocol.CompletionItem{
				{Label: "process", Kind: &expectedKind, Detail: cast.ToPtr("fn void()"), Documentation: asMarkdown("abc")},
			}},
		}

		for n, tt := range cases {
			t.Run(fmt.Sprintf("Case #%d", n), func(t *testing.T) {
				state.registerDoc(
					"test.c3",
					sourceStart+"\n"+tt.input+"\n"+sourceEnd,
				)
				position := buildPosition(5, uint(len(tt.input))) // Cursor after `<input>|`

				completionList := search.BuildCompletionList(
					context.CursorContext{
						Position: position,
						DocURI:   "test.c3",
					},
					&state.state)

				assert.Equal(t, len(tt.expected), len(completionList))
				assert.Equal(t, tt.expected, completionList)
			})
		}
	})

	t.Run("Should suggest function names with contracts in documentation", func(t *testing.T) {
		sourceStart := `
		<*
		abc

		@param [in] a
		@require a > 0, a < 1000 : "woah"
		@ensure return > 1
		*>
		fn int process(int a){ return 5; }
		fn void main() {`
		sourceEnd := `
		}`

		// Contracts are excluded
		expectedDoc := asMarkdown("abc")

		expectedKind := protocol.CompletionItemKindFunction
		cases := []struct {
			input    string
			expected []protocol.CompletionItem
		}{
			{"p", []protocol.CompletionItem{
				{Label: "process", Kind: &expectedKind, Detail: cast.ToPtr("fn int(int a)"), Documentation: expectedDoc},
			}},
			{"proc", []protocol.CompletionItem{
				{Label: "process", Kind: &expectedKind, Detail: cast.ToPtr("fn int(int a)"), Documentation: expectedDoc},
			}},
		}

		for n, tt := range cases {
			t.Run(fmt.Sprintf("Case #%d", n), func(t *testing.T) {
				state.registerDoc(
					"test.c3",
					sourceStart+"\n"+tt.input+"\n"+sourceEnd,
				)
				position := buildPosition(11, uint(len(tt.input))) // Cursor after `<input>|`

				completionList := search.BuildCompletionList(
					context.CursorContext{
						Position: position,
						DocURI:   "test.c3",
					},
					&state.state)

				assert.Equal(t, len(tt.expected), len(completionList))
				assert.Equal(t, tt.expected, completionList)
			})
		}
	})
}

func TestBuildCompletionList_struct_type(t *testing.T) {
	commonlog.Configure(2, nil)
	logger := commonlog.GetLogger("C3-LSP.parser")

	source := `
	struct Cough { int a; }
	<* doc *>
	struct Color { int r; int g; int b; }
`
	cases := []struct {
		input    string
		expected []protocol.CompletionItem
	}{
		{"Co", []protocol.CompletionItem{
			CreateCompletionItemWithDoc("Color", protocol.CompletionItemKindStruct, "Type", "doc"),
			CreateCompletionItem("Cough", protocol.CompletionItemKindStruct, "Type"),
		}},
		{"Col", []protocol.CompletionItem{
			CreateCompletionItemWithDoc("Color", protocol.CompletionItemKindStruct, "Type", "doc"),
		}},
	}

	for n, tt := range cases {
		t.Run(fmt.Sprintf("Case #%d", n), func(t *testing.T) {
			state := NewTestState(logger)
			state.registerDoc("test.c3", source+tt.input+`}`)

			position := buildPosition(5, uint(len(tt.input))) // Cursor after `<input>|`

			search := NewSearchWithoutLog()
			completionList := search.BuildCompletionList(
				context.CursorContext{
					Position: position,
					DocURI:   "test.c3",
				},
				&state.state)

			assert.Equal(t, len(tt.expected), len(completionList))
			assert.Equal(t, tt.expected, completionList)
		})
	}
}

func TestBuildCompletionList_struct_suggest_all_its_members(t *testing.T) {
	commonlog.Configure(2, nil)
	logger := commonlog.GetLogger("C3-LSP.parser")
	expectedKind := protocol.CompletionItemKindField

	source := `struct Color { int red; int green; int blue; }
	struct Square { int width; int height; Color color; }
	<* member doc *>
	fn void Square.toCircle() {}
	fn void main() {
		Square inst;
		inst.x;
	}`
	// cursor is positioned after the dot, before 'x' to trigger completion
	position := buildPosition(7, 7) // Cursor after `inst.|`

	state := NewTestState(logger)
	state.registerDoc("test.c3", source)

	search := NewSearchWithoutLog()
	completionList := search.BuildCompletionList(
		context.CursorContext{
			Position: position,
			DocURI:   "test.c3",
		},
		&state.state)

	assert.Equal(t, 4, len(completionList))
	assert.Equal(t, []protocol.CompletionItem{
		{Label: "color", Kind: &expectedKind, Detail: cast.ToPtr("Color")},
		{Label: "height", Kind: &expectedKind, Detail: cast.ToPtr("int")},
		{
			Label:      "Square.toCircle",
			Kind:       cast.ToPtr(protocol.CompletionItemKindMethod),
			FilterText: cast.ToPtr("toCircle"),
			TextEdit: protocol.TextEdit{
				NewText: "toCircle",
				Range:   protocol_utils.NewLSPRange(6, 7, 6, 7),
			},
			Detail:        cast.ToPtr("fn void()"),
			Documentation: asMarkdown("member doc"),
		},
		{Label: "width", Kind: &expectedKind, Detail: cast.ToPtr("int")},
	}, completionList)
}

func TestBuildCompletionList_struct_suggest_members_starting_with_prefix(t *testing.T) {
	commonlog.Configure(2, nil)
	logger := commonlog.GetLogger("C3-LSP.parser")
	expectedKind := protocol.CompletionItemKindField

	source := `struct Color { int red; int green; int blue; }
	struct Square { int width; int height; Color color; }
	fn void main() {
		Square inst;
		inst.w
	}`
	position := buildPosition(5, 8) // Cursor after `inst.|`

	state := NewTestState(logger)
	state.registerDoc("test.c3", source)

	search := NewSearchWithoutLog()
	completionList := search.BuildCompletionList(
		context.CursorContext{
			Position: position,
			DocURI:   "test.c3",
		},
		&state.state)

	filteredCompletionList := filterOutKeywordSuggestions(completionList)

	assert.Equal(t, 1, len(filteredCompletionList))
	assert.Equal(t, []protocol.CompletionItem{
		CreateAccessCompletionItem("width", expectedKind, "int", protocol_utils.NewLSPRange(4, 7, 4, 8)),
	},
		filteredCompletionList)
}

func TestBuildCompletionList_struct_suggest_members_of_substruct(t *testing.T) {
	commonlog.Configure(2, nil)
	logger := commonlog.GetLogger("C3-LSP.parser")
	expectedKind := protocol.CompletionItemKindField

	source := `
	struct Color { int red; int green; int blue; }
	struct Square { int width; int height; Color color; }
	fn uint Color.toHex(Color* color) {}
	fn void main() {
		Square inst;
		inst.color.x;
	}`
	// cursor is positioned after the second dot, before 'x' to trigger completion
	position := buildPosition(7, 13) // Cursor after `inst.color.|`

	state := NewTestState(logger)
	state.registerDoc("test.c3", source)

	search := NewSearchWithoutLog()
	completionList := search.BuildCompletionList(
		context.CursorContext{
			Position: position,
			DocURI:   "test.c3",
		},
		&state.state)

	assert.Equal(t, 4, len(completionList))
	assert.Equal(t, []protocol.CompletionItem{
		{Label: "blue", Kind: &expectedKind, Detail: cast.ToPtr("int")},
		{
			Label:      "Color.toHex",
			Kind:       cast.ToPtr(protocol.CompletionItemKindMethod),
			FilterText: cast.ToPtr("toHex"),
			TextEdit: protocol.TextEdit{
				NewText: "toHex",
				Range:   protocol_utils.NewLSPRange(6, 13, 6, 13),
			},
			Detail: cast.ToPtr("fn uint(Color* color)"),
		},
		{Label: "green", Kind: &expectedKind, Detail: cast.ToPtr("int")},
		{Label: "red", Kind: &expectedKind, Detail: cast.ToPtr("int")},
	},
		completionList)
}

func TestBuildCompletionList_struct_suggest_members_with_prefix_of_substruct(t *testing.T) {
	commonlog.Configure(2, nil)
	logger := commonlog.GetLogger("C3-LSP.parser")
	expectedKind := protocol.CompletionItemKindField

	source := `
	struct Color { int red; int green; int blue; }
	struct Square { int width; int height; Color color; }
	fn uint Color.toHex() {}
	fn void main() {
		Square inst;
		inst.color.r
	}`
	position := buildPosition(7, 14) // Cursor after `inst.|`

	state := NewTestState(logger)
	state.registerDoc("test.c3", source)

	search := NewSearchWithoutLog()
	completionList := search.BuildCompletionList(
		context.CursorContext{
			Position: position,
			DocURI:   "test.c3",
		},
		&state.state)

	filteredCompletionList := filterOutKeywordSuggestions(completionList)

	assert.Equal(t, 1, len(filteredCompletionList))
	assert.Equal(t, []protocol.CompletionItem{
		CreateAccessCompletionItem("red", expectedKind, "int", protocol_utils.NewLSPRange(6, 13, 6, 14)),
	},
		filteredCompletionList)
}

func TestBuildCompletionList_struct_suggest_method_with_prefix_of_substruct(t *testing.T) {
	commonlog.Configure(2, nil)
	logger := commonlog.GetLogger("C3-LSP.parser")

	source := `
	struct Color { int red; int green; int blue; }
	struct Square { int width; int height; Color color; }
	fn uint Color.toHex() {}
	fn void main() {
		Square inst;
		inst.color.t
	}`
	position := buildPosition(7, 14) // Cursor after `inst.|`

	state := NewTestState(logger)
	state.registerDoc("test.c3", source)

	search := NewSearchWithoutLog()
	completionList := search.BuildCompletionList(
		context.CursorContext{
			Position: position,
			DocURI:   "test.c3",
		},
		&state.state)
	filteredCompletionList := filterOutKeywordSuggestions(completionList)
	assert.Equal(t, 1, len(filteredCompletionList))
	assert.Equal(t, []protocol.CompletionItem{
		{
			Label:      "Color.toHex",
			Kind:       cast.ToPtr(protocol.CompletionItemKindMethod),
			FilterText: cast.ToPtr("toHex"),
			TextEdit: protocol.TextEdit{
				NewText: "toHex",
				Range:   protocol_utils.NewLSPRange(6, 13, 6, 14),
			},
			Detail: cast.ToPtr("fn uint()"),
		},
	},
		filteredCompletionList)
}

func TestBuildCompletionList_enums(t *testing.T) {
	logger := commonlog.MockLogger{}

	t.Run("Should suggest Enum type", func(t *testing.T) {
		source := `
		enum Cough { COH, COUGH, COUGHCOUGH}
		<* doc *>
		enum Color { RED, GREEN, BLUE }
`
		cases := []struct {
			input    string
			expected []protocol.CompletionItem
		}{
			{"Co", []protocol.CompletionItem{
				CreateCompletionItemWithDoc("Color", protocol.CompletionItemKindEnum, "Enum", "doc"),
				CreateCompletionItem("Cough", protocol.CompletionItemKindEnum, "Enum"),
			}},
			{"Col", []protocol.CompletionItem{
				CreateCompletionItemWithDoc("Color", protocol.CompletionItemKindEnum, "Enum", "doc"),
			}},
		}

		for n, tt := range cases {
			t.Run(fmt.Sprintf("Case #%d", n), func(t *testing.T) {
				state := NewTestState(logger)
				state.registerDoc("test.c3", source+tt.input+`}`)

				position := buildPosition(5, uint(len(tt.input))) // Cursor after `<input>|`

				search := NewSearchWithoutLog()
				completionList := search.BuildCompletionList(
					context.CursorContext{
						Position: position,
						DocURI:   "test.c3",
					},
					&state.state)

				assert.Equal(t, len(tt.expected), len(completionList))
				assert.Equal(t, tt.expected, completionList)
			})
		}
	})

	t.Run("Should suggest Enumerable type", func(t *testing.T) {
		source := `
		enum Cough { COH, COUGH, COUGHCOUGH}
		enum Color { RED, GREEN, BLUE, COBALT }
		fn void main() {
`
		cases := []struct {
			name     string
			input    string
			expected []protocol.CompletionItem
		}{
			{
				"Find enumerables starting with string",
				"CO",
				[]protocol.CompletionItem{
					CreateCompletionItem("COBALT", protocol.CompletionItemKindEnumMember, "Enum Value"),
					CreateCompletionItem("COH", protocol.CompletionItemKindEnumMember, "Enum Value"),
					CreateCompletionItem("COUGH", protocol.CompletionItemKindEnumMember, "Enum Value"),
					CreateCompletionItem("COUGHCOUGH", protocol.CompletionItemKindEnumMember, "Enum Value"),
				}},

			{
				"Find all enum enumerables when prefixed with enum name",
				"Color.",
				[]protocol.CompletionItem{
					CreateCompletionItem("BLUE", protocol.CompletionItemKindEnumMember, "Enum Value"),
					CreateCompletionItem("COBALT", protocol.CompletionItemKindEnumMember, "Enum Value"),
					CreateCompletionItem("GREEN", protocol.CompletionItemKindEnumMember, "Enum Value"),
					CreateCompletionItem("RED", protocol.CompletionItemKindEnumMember, "Enum Value"),
				}},
			{
				"Find matching enum enumerables",
				"Color.COB",
				[]protocol.CompletionItem{
					CreateAccessCompletionItem("COBALT", protocol.CompletionItemKindEnumMember, "Enum Value", protocol_utils.NewLSPRange(4, 6, 4, 9)),
				},
			},
		}

		for _, tt := range cases {
			t.Run(fmt.Sprintf("Autocomplete enumerables: #%s", tt.name), func(t *testing.T) {
				state := NewTestState(logger)
				state.registerDoc("test.c3", source+tt.input+`}`)
				position := buildPosition(5, uint(len(tt.input))) // Cursor after `<input>|`

				search := NewSearchWithoutLog()
				completionList := search.BuildCompletionList(
					context.CursorContext{
						Position: position,
						DocURI:   "test.c3",
					},
					&state.state)

				assert.Equal(t, len(tt.expected), len(completionList))
				assert.Equal(t, tt.expected, completionList)
			})
		}
	})

	t.Run("Should suggest enum associated values", func(t *testing.T) {
		source := `
		enum Color : (int assoc, float abc) {
			RED = { 1, 2.0 },
			BLUE = { 2, 4.0 }
		}
		fn void main() {
`
		cases := []struct {
			name     string
			input    string
			expected []protocol.CompletionItem
		}{
			{
				"Do not find associated values on enum type",
				"Color.a",
				[]protocol.CompletionItem{}},
			{
				"Find associated values on explicit constant",
				"Color.RED.a",
				[]protocol.CompletionItem{
					CreateAccessCompletionItem("abc", protocol.CompletionItemKindVariable, "float", protocol_utils.NewLSPRange(6, 10, 6, 11)),
					CreateAccessCompletionItem("assoc", protocol.CompletionItemKindVariable, "int", protocol_utils.NewLSPRange(6, 10, 6, 11)),
				}},

			{
				"Find matching associated values on explicit constant",
				"Color.RED.asso",
				[]protocol.CompletionItem{
					CreateAccessCompletionItem("assoc", protocol.CompletionItemKindVariable, "int", protocol_utils.NewLSPRange(6, 10, 6, 14)),
				}},

			{
				"Find associated values on enum instance variable",
				`Color clr = Color.RED;
clr.a`,
				[]protocol.CompletionItem{
					CreateAccessCompletionItem("abc", protocol.CompletionItemKindVariable, "float", protocol_utils.NewLSPRange(7, 4, 7, 5)),
					CreateAccessCompletionItem("assoc", protocol.CompletionItemKindVariable, "int", protocol_utils.NewLSPRange(7, 4, 7, 5)),
				}},

			{
				"Find matching associated values on enum instance variable",
				`Color clr = Color.RED;
clr.asso`,
				[]protocol.CompletionItem{
					CreateAccessCompletionItem("assoc", protocol.CompletionItemKindVariable, "int", protocol_utils.NewLSPRange(7, 4, 7, 8)),
				}},
		}

		for _, tt := range cases {
			t.Run(fmt.Sprintf("Autocomplete enum associated values: #%s", tt.name), func(t *testing.T) {
				state := NewTestState(logger)
				state.registerDoc("test.c3", source+tt.input+`}`)
				lines := strings.Split(tt.input, "\n")
				lastLine := lines[len(lines)-1]
				position := buildPosition(7+uint(len(lines)-1), uint(len(lastLine))) // Cursor after `<input>|`

				search := NewSearchWithoutLog()
				completionList := search.BuildCompletionList(
					context.CursorContext{
						Position: position,
						DocURI:   "test.c3",
					},
					&state.state)

				filtered := filterOutKeywordSuggestions(completionList)

				assert.Equal(t, len(tt.expected), len(filtered))
				assert.Equal(t, tt.expected, filtered)
			})
		}
	})

	t.Run("Should suggest Enum methods", func(t *testing.T) {
		source := `
		enum Color { RED, GREEN, BLUE, COBALT }
		fn Color Color.transparentize(self) {}
		fn void main() {
`
		cases := []struct {
			name     string
			input    string
			expected []protocol.CompletionItem
		}{
			{
				"Do not find enum methods by type name prefix",
				"Color.",
				[]protocol.CompletionItem{
					CreateCompletionItem("BLUE", protocol.CompletionItemKindEnumMember, "Enum Value"),
					CreateCompletionItem("COBALT", protocol.CompletionItemKindEnumMember, "Enum Value"),
					CreateCompletionItem("GREEN", protocol.CompletionItemKindEnumMember, "Enum Value"),
					CreateCompletionItem("RED", protocol.CompletionItemKindEnumMember, "Enum Value"),
				}},
			{
				"Do not find matching enum method by type name prefix",
				"Color.transpa",
				nil,
			},
			{
				"Find enum methods with explicit enum value prefix",
				"Color.GREEN.",
				[]protocol.CompletionItem{
					{
						Label:      "Color.transparentize",
						Kind:       cast.ToPtr(protocol.CompletionItemKindMethod),
						FilterText: cast.ToPtr("transparentize"),
						TextEdit: protocol.TextEdit{
							NewText: "transparentize",
							Range:   protocol_utils.NewLSPRange(4, 12, 4, 12),
						},
						Detail: cast.ToPtr("fn Color(Color self)"),
					},
				},
			},
			{
				"Find matching enum methods with explicit enum value prefix",
				"Color.GREEN.transp",
				[]protocol.CompletionItem{
					{
						Label:      "Color.transparentize",
						Kind:       cast.ToPtr(protocol.CompletionItemKindMethod),
						FilterText: cast.ToPtr("transparentize"),
						TextEdit: protocol.TextEdit{
							NewText: "transparentize",
							Range:   protocol_utils.NewLSPRange(4, 12, 4, 18),
						},
						Detail: cast.ToPtr("fn Color(Color self)"),
					},
				},
			},
			{
				"Find enum methods by instance variable prefix",
				`Color green = Color.GREEN;
green.`,
				[]protocol.CompletionItem{
					{
						Label:      "Color.transparentize",
						Kind:       cast.ToPtr(protocol.CompletionItemKindMethod),
						FilterText: cast.ToPtr("transparentize"),
						TextEdit: protocol.TextEdit{
							NewText: "transparentize",
							Range:   protocol_utils.NewLSPRange(5, 6, 5, 6),
						},
						Detail: cast.ToPtr("fn Color(Color self)"),
					},
				},
			},
			{
				"Find matching enum method by instance variable prefix",
				`Color green = Color.GREEN;
green.transp`,
				[]protocol.CompletionItem{
					{
						Label:      "Color.transparentize",
						Kind:       cast.ToPtr(protocol.CompletionItemKindMethod),
						FilterText: cast.ToPtr("transparentize"),
						TextEdit: protocol.TextEdit{
							NewText: "transparentize",
							Range:   protocol_utils.NewLSPRange(5, 6, 5, 12),
						},
						Detail: cast.ToPtr("fn Color(Color self)"),
					},
				},
			},
		}

		for _, tt := range cases {
			t.Run(fmt.Sprintf("Autocomplete enum methods: #%s", tt.name), func(t *testing.T) {
				state := NewTestState(logger)

				// If input ends with '.', append 'x;}' to make valid syntax, otherwise just ';}'
				suffix := `;}`
				if strings.HasSuffix(tt.input, ".") {
					suffix = `x;}`
				}
				state.registerDoc("test.c3", source+tt.input+suffix)
				lines := strings.Split(tt.input, "\n")
				lastLine := lines[len(lines)-1]
				position := buildPosition(5+uint(len(lines)-1), uint(len(lastLine))) // Cursor after `<input>|`

				search := NewSearchWithoutLog()
				completionList := search.BuildCompletionList(
					context.CursorContext{
						Position: position,
						DocURI:   "test.c3",
					},
					&state.state)

				assert.Equal(t, len(tt.expected), len(completionList))
				assert.Equal(t, tt.expected, completionList)
			})
		}
	})
}

func TestBuildCompletionList_faults(t *testing.T) {
	t.Run("Should suggest Fault type", func(t *testing.T) {
		source := `
		faultdef COH, COUGH, COUGHCOUGH;
		<* doc *>
		faultdef NOT_FOUND, NO_PERMISSIONS;
		int? a =  `
		cases := []struct {
			input    string
			expected []protocol.CompletionItem
		}{
			{"CO", []protocol.CompletionItem{
				CreateCompletionItem("COH", protocol.CompletionItemKindEnumMember, "Fault Constant"),
				CreateCompletionItem("COUGH", protocol.CompletionItemKindEnumMember, "Fault Constant"),
				CreateCompletionItem("COUGHCOUGH", protocol.CompletionItemKindEnumMember, "Fault Constant"),
			}},
			{"NO", []protocol.CompletionItem{
				CreateCompletionItem("NO_PERMISSIONS", protocol.CompletionItemKindEnumMember, "Fault Constant"),
				CreateCompletionItem("NOT_FOUND", protocol.CompletionItemKindEnumMember, "Fault Constant"),
				// CreateCompletionItemWithDoc("WindowFileError", protocol.CompletionItemKindEnum, "Fault", "doc"),
			}},
		}

		for n, tt := range cases {
			t.Run(fmt.Sprintf("Case #%d", n), func(t *testing.T) {
				state := NewTestState()
				state.registerDoc("test.c3", source+tt.input)
				lines := strings.Split(source+tt.input, "\n")
				lastLine := lines[len(lines)-1]
				position := buildPosition(5, uint(len(lastLine))) // Cursor after `<input>|`

				search := NewSearchWithoutLog()
				completionList := search.BuildCompletionList(
					context.CursorContext{
						Position: position,
						DocURI:   "test.c3",
					},
					&state.state)

				assert.Equal(t, len(tt.expected), len(completionList), source+tt.input)
				assert.Equal(t, tt.expected, completionList)
			})
		}
	})

	t.Run("does not suggest anonymous faultdef containers as blank labels", func(t *testing.T) {
		completionList := filterOutKeywordSuggestions(CompleteAtCursor(`
module io;

faultdef APP_GL_ATTRIBUTE_SET_FAILED, APP_WINDOW_CREATE_FAILED;

fn void main()
{
	io::|||
}`))
		labels := completionLabelsByKind(completionList)

		assert.NotContains(t, labels, "", "anonymous faultdef containers should not surface as blank completion labels")
		assert.Contains(t, labels, "APP_GL_ATTRIBUTE_SET_FAILED")
		assert.Contains(t, labels["APP_GL_ATTRIBUTE_SET_FAILED"], protocol.CompletionItemKindEnumMember)
		assert.Contains(t, labels, "APP_WINDOW_CREATE_FAILED")
		assert.Contains(t, labels["APP_WINDOW_CREATE_FAILED"], protocol.CompletionItemKindEnumMember)
	})
}

func TestBuildCompletionList_constdef_type_and_member_completion(t *testing.T) {
	buildCompletion := func(t *testing.T, input string) []protocol.CompletionItem {
		t.Helper()

		state := NewTestState()
		search := NewSearchWithoutLog()
		state.registerDoc(
			"sdl.c3i",
			`module sdl;

constdef EventType : int
{
	FIRSTEVENT = 0,
	QUIT = 256,
	KEYDOWN = 768,
}`,
		)
		cursorlessBody, position := parseBodyWithCursor(`module app;
import sdl;

fn void main()
{
	` + input + `
}`)
		state.registerDoc("app.c3", cursorlessBody)

		return filterOutKeywordSuggestions(search.BuildCompletionList(
			context.CursorContext{
				Position: position,
				DocURI:   "app.c3",
			},
			&state.state,
		))
	}

	t.Run("imported constdef type is visible in bare completion", func(t *testing.T) {
		completionList := buildCompletion(t, `EventT|||`)

		assertCompletionKind(t, completionList, "EventType", protocol.CompletionItemKindEnum)
		assertCompletionLabelMissing(t, completionList, "QUIT")
	})

	t.Run("imported constdef members are visible through dot completion", func(t *testing.T) {
		completionList := buildCompletion(t, `EventType.|||`)

		assertCompletionLabels(t, completionList, "FIRSTEVENT", "QUIT", "KEYDOWN")
		assertCompletionKind(t, completionList, "QUIT", protocol.CompletionItemKindEnumMember)
	})

	t.Run("imported constdef members filter through dot prefix", func(t *testing.T) {
		completionList := buildCompletion(t, `EventType.Q|||`)

		assertCompletionLabels(t, completionList, "QUIT")
		assertCompletionLabelMissing(t, completionList, "KEYDOWN")
	})

	t.Run("module path constdef type and member completion", func(t *testing.T) {
		completionList := buildCompletion(t, `sdl::EventT|||`)

		assertCompletionKind(t, completionList, "EventType", protocol.CompletionItemKindEnum)

		completionList = buildCompletion(t, `sdl::EventType.Q|||`)

		assertCompletionLabels(t, completionList, "QUIT")
		assertCompletionKind(t, completionList, "QUIT", protocol.CompletionItemKindEnumMember)
	})

	t.Run("implicit child module constdef members are visible through dot completion", func(t *testing.T) {
		state := NewTestState()
		search := NewSearchWithoutLog()
		state.registerDoc(
			"ansi.c3",
			`module std::core::string::ansi;

constdef Ansi : inline String
{
	RESET = "\e[0m",
	RED = "\e[31m",
}`,
		)
		cursorlessBody, position := parseBodyWithCursor(`module app;
import std::core::string;

fn void main()
{
	Ansi.|||
}`)
		state.registerDoc("app.c3", cursorlessBody)

		completionList := filterOutKeywordSuggestions(search.BuildCompletionList(
			context.CursorContext{
				Position: position,
				DocURI:   "app.c3",
			},
			&state.state,
		))

		assertCompletionLabels(t, completionList, "RESET", "RED")
		assertCompletionKind(t, completionList, "RESET", protocol.CompletionItemKindEnumMember)
	})
}

func TestBuildCompletionList_modules(t *testing.T) {
	//parser := createParser()
	//language := NewProjectState(commonlog.MockLogger{}, option.Some("dummy"), false)

	t.Run("Should suggest module names present in same document", func(t *testing.T) {
		cases := []struct {
			source   string
			position symbols.Position
			expected []protocol.CompletionItem
			skip     bool
		}{
			{
				`
				<* doc *>
				module app;
				int version = 1;
				a
				`,
				buildPosition(5, 5), // Cursor at `a|`
				[]protocol.CompletionItem{{
					Label:  "app",
					Kind:   cast.ToPtr(protocol.CompletionItemKindModule),
					Detail: cast.ToPtr("Module"),
					TextEdit: protocol.TextEdit{
						NewText: "app",
						Range:   protocol_utils.NewLSPRange(3, 4, 3, 5),
					},
					Documentation: asMarkdown("doc"),
				},
				},
				true,
			},
			{
				`
				module app;
				int version = 1;
				module app::foo;

				app::`,
				buildPosition(6, 9), // Cursor at `a|`
				[]protocol.CompletionItem{
					{
						Label:  "app::foo",
						Kind:   cast.ToPtr(protocol.CompletionItemKindModule),
						Detail: cast.ToPtr("Module"),
						TextEdit: protocol.TextEdit{
							NewText: "app::foo",
							Range: protocol.Range{
								Start: protocol.Position{Line: 5, Character: 4},
								End:   protocol.Position{Line: 5, Character: 9},
							},
						},
					},
					CreateCompletionItem("version", protocol.CompletionItemKindVariable, "int"),
				},
				false,
			},
		}

		for n, tt := range cases {
			t.Run(fmt.Sprintf("Case #%d", n), func(t *testing.T) {
				if tt.skip {
					t.Skip()
				}
				state := NewTestState()
				state.registerDoc("test.c3", tt.source)

				search := NewSearchWithoutLog()
				completionList := search.BuildCompletionList(
					context.CursorContext{
						Position: tt.position,
						DocURI:   "test.c3",
					},
					&state.state)

				assert.Equal(t, len(tt.expected), len(completionList))
				assert.Equal(t, tt.expected, completionList)
			})
		}
	})

	t.Run("Should suggest module names loaded in scope", func(t *testing.T) {
		state := NewTestState()
		state.registerDoc(
			"app_window.c3",
			`module app::window;

			module app::window::errors;
			`,
		)

		cases := []struct {
			source   string
			position symbols.Position
			expected []protocol.CompletionItem
			skip     bool
		}{
			{
				`
				module app;
				int version = 1;
				a
				`,
				buildPosition(4, 5), // Cursor at `a|`
				[]protocol.CompletionItem{
					{
						Label:  "app",
						Kind:   cast.ToPtr(protocol.CompletionItemKindModule),
						Detail: cast.ToPtr("Module"),
						TextEdit: protocol.TextEdit{
							NewText: "app",
							Range:   protocol_utils.NewLSPRange(3, 4, 3, 5),
						},
					},
					{
						Label:  "app::window",
						Kind:   cast.ToPtr(protocol.CompletionItemKindModule),
						Detail: cast.ToPtr("Module"),
						TextEdit: protocol.TextEdit{
							NewText: "app::window",
							Range:   protocol_utils.NewLSPRange(3, 4, 3, 5),
						},
					},
					{
						Label:  "app::window::errors",
						Kind:   cast.ToPtr(protocol.CompletionItemKindModule),
						Detail: cast.ToPtr("Module"),
						TextEdit: protocol.TextEdit{
							NewText: "app::window::errors",
							Range:   protocol_utils.NewLSPRange(3, 4, 3, 5),
						},
					},
				},
				false,
			},
			{
				`
				module app;
				int version = 1;
				module app::foo;

				app::`,
				buildPosition(6, 9), // Cursor at `a|`
				[]protocol.CompletionItem{
					{
						Label:  "app::foo",
						Kind:   cast.ToPtr(protocol.CompletionItemKindModule),
						Detail: cast.ToPtr("Module"),
						TextEdit: protocol.TextEdit{
							NewText: "app::foo",
							Range:   protocol_utils.NewLSPRange(5, 4, 5, 9),
						},
					},
					{
						Label:  "app::window",
						Kind:   cast.ToPtr(protocol.CompletionItemKindModule),
						Detail: cast.ToPtr("Module"),
						TextEdit: protocol.TextEdit{
							NewText: "app::window",
							Range:   protocol_utils.NewLSPRange(5, 4, 5, 9),
						},
					},
					{
						Label:  "app::window::errors",
						Kind:   cast.ToPtr(protocol.CompletionItemKindModule),
						Detail: cast.ToPtr("Module"),
						TextEdit: protocol.TextEdit{
							NewText: "app::window::errors",
							Range:   protocol_utils.NewLSPRange(5, 4, 5, 9),
						},
					},
					CreateCompletionItem("version", protocol.CompletionItemKindVariable, "int"),
				},
				false,
			},
		}

		for n, tt := range cases {
			t.Run(fmt.Sprintf("Case #%d", n), func(t *testing.T) {
				if tt.skip {
					t.Skip()
				}

				//state := NewTestState()
				state.registerDoc("app.c3", tt.source)
				search := NewSearchWithoutLog()
				completionList := search.BuildCompletionList(
					context.CursorContext{
						Position: tt.position,
						DocURI:   "app.c3",
					},
					&state.state)

				filteredCompletionList := filterOutKeywordSuggestions(completionList)

				assert.Equal(t, len(tt.expected), len(filteredCompletionList), "Different items to suggest")
				assert.Equal(t, tt.expected, filteredCompletionList)
			})
		}
	})
}

func TestBuildCompletionList_macros(t *testing.T) {
	state := NewTestState()
	search := NewSearchWithoutLog()

	t.Run("Should suggest macro names", func(t *testing.T) {
		// TODO: Support '@' at the start of macro names
		// (See issue https://github.com/pherrymason/c3-lsp/issues/104)
		sourceStart := `
		<* abc *>
		macro process(x){}
		macro empty(){}
		macro int transform(int x; @body){ return 5; }
		macro replace(float* x; @body(int* a, float b)){}
		fn void main() {`
		sourceEnd := `
		}`

		expectedKind := protocol.CompletionItemKindFunction
		cases := []struct {
			input    string
			expected []protocol.CompletionItem
		}{
			{"p", []protocol.CompletionItem{
				{Label: "process", Kind: &expectedKind, Detail: cast.ToPtr("macro(x)"), Documentation: asMarkdown("abc")},
			}},
			{"proc", []protocol.CompletionItem{
				{Label: "process", Kind: &expectedKind, Detail: cast.ToPtr("macro(x)"), Documentation: asMarkdown("abc")},
			}},
			{"emp", []protocol.CompletionItem{
				{Label: "empty", Kind: &expectedKind, Detail: cast.ToPtr("macro()"), Documentation: nil},
			}},
			{"transf", []protocol.CompletionItem{
				{Label: "transform", Kind: &expectedKind, Detail: cast.ToPtr("macro int(int x; @body)"), Documentation: nil},
			}},
			{"repla", []protocol.CompletionItem{
				{Label: "replace", Kind: &expectedKind, Detail: cast.ToPtr("macro(float* x; @body(int* a, float b))"), Documentation: nil},
			}},
		}

		for n, tt := range cases {
			t.Run(fmt.Sprintf("Case #%d", n), func(t *testing.T) {
				state.registerDoc(
					"test.c3",
					sourceStart+"\n"+tt.input+"\n"+sourceEnd,
				)
				position := buildPosition(8, uint(len(tt.input))) // Cursor after `<input>|`

				completionList := search.BuildCompletionList(
					context.CursorContext{
						Position: position,
						DocURI:   "test.c3",
					},
					&state.state)

				assert.Equal(t, len(tt.expected), len(completionList))
				assert.Equal(t, tt.expected, completionList)
			})
		}
	})
}

func TestBuildCompletionList_definitions(t *testing.T) {
	state := NewTestState()
	search := NewSearchWithoutLog()

	t.Run("Should suggest aliases", func(t *testing.T) {
		// TODO: Support '@' at the start of macro names
		// (See issue https://github.com/pherrymason/c3-lsp/issues/104)
		sourceStart := `
		<* abc *>
		alias Kilo = int;
		alias KiloPtr = Kilo*;
		alias MyFunction = fn void (Allocator*, JSONRPCRequest*, JSONRPCResponse*);
		alias MyMap = HashMap{String, Feature};
		alias Camera = raylib::Camera;

		alias func = a{String};
		alias aliased_global = global_var;
		alias CONST_ALIAS = MY_CONST;
		alias @macro_alias = @a;
		fn void main() {`
		//TODO without `;` inst. does not work because the function_definidion node becomes ERROR without it
		// originally this test did not had this ';'
		sourceEnd := `
		;}`

		expectedKind := protocol.CompletionItemKindTypeParameter
		cases := []struct {
			input    string
			expected []protocol.CompletionItem
		}{
			{"Kil", []protocol.CompletionItem{
				{Label: "Kilo", Kind: &expectedKind, Detail: cast.ToPtr("Type"), Documentation: asMarkdown("abc")},
				{Label: "KiloPtr", Kind: &expectedKind, Detail: cast.ToPtr("Type"), Documentation: nil},
			}},
			{"KiloP", []protocol.CompletionItem{
				{Label: "KiloPtr", Kind: &expectedKind, Detail: cast.ToPtr("Type"), Documentation: nil},
			}},
			{"MyFunct", []protocol.CompletionItem{
				{Label: "MyFunction", Kind: &expectedKind, Detail: cast.ToPtr("Alias for 'fn void (Allocator*, JSONRPCRequest*, JSONRPCResponse*)'"), Documentation: nil},
			}},
			{"MyMa", []protocol.CompletionItem{
				{Label: "MyMap", Kind: &expectedKind, Detail: cast.ToPtr("Type"), Documentation: nil},
			}},
			{"Came", []protocol.CompletionItem{
				{Label: "Camera", Kind: &expectedKind, Detail: cast.ToPtr("Type"), Documentation: nil},
			}},
			{"fun", []protocol.CompletionItem{
				{Label: "func", Kind: &expectedKind, Detail: cast.ToPtr("Alias for 'a{String}'"), Documentation: nil},
			}},
			{"aliased_g", []protocol.CompletionItem{
				{Label: "aliased_global", Kind: &expectedKind, Detail: cast.ToPtr("Alias for 'global_var'"), Documentation: nil},
			}},
			{"CONST_AL", []protocol.CompletionItem{
				{Label: "CONST_ALIAS", Kind: &expectedKind, Detail: cast.ToPtr("Alias for 'MY_CONST'"), Documentation: nil},
			}},
			// TODO: Support @ident
			// {"@macro_alias", []protocol.CompletionItem{
			// 	{Label: "@macro_alias", Kind: &expectedKind, Detail: cast.ToPtr("Alias for '@a'"), Documentation: nil},
			// }},
		}

		for n, tt := range cases {
			t.Run(fmt.Sprintf("Case #%d", n), func(t *testing.T) {
				state.registerDoc(
					"test.c3",
					sourceStart+"\n"+tt.input+"\n"+sourceEnd,
				)
				position := buildPosition(14, uint(len(tt.input))) // Cursor after `<input>|`

				completionList := search.BuildCompletionList(
					context.CursorContext{
						Position: position,
						DocURI:   "test.c3",
					},
					&state.state)

				assert.Equal(t, len(tt.expected), len(completionList))
				assert.Equal(t, tt.expected, completionList)
			})
		}
	})
}

func TestBuildCompletionList_distinct(t *testing.T) {
	t.Run("Should not crash at dot", func(t *testing.T) {
		CompleteAtCursor(`
			typedef Wibble1 = int;
			typedef Wibble2 = inline Wibble;

			Wibble1 a = 5;
			Wibble2 b = a;
			b.|||
		`)
	})

	preamble := `
	struct Struct { int field; }
	enum Enum : int (int data) {
		AAA = 5,
		BBB = 6,
	}
	faultdef  FIRST_FAULT, SECOND_FAULT;
	
	alias StructAlias = Struct;

	<* Fight it *>
	fn void Struct.fight(self) {}
	fn void Enum.doer(self) {}
	fn void Fault.something(self) {}
`
	defDistinctKind := protocol.CompletionItemKindTypeParameter
	fieldKind := protocol.CompletionItemKindField
	varKind := protocol.CompletionItemKindVariable
	methodKind := protocol.CompletionItemKindMethod

	cases := []struct {
		name       string
		input      string
		expression string
		expected   []protocol.CompletionItem
	}{
		{
			name: "Finds typedef names",
			input: `
			<* abc *>
			typedef Abc = Struct;
			typedef Abcd = Enum;
			`,
			expression: "Ab",
			expected: []protocol.CompletionItem{
				{Label: "Abc", Kind: &defDistinctKind, Detail: cast.ToPtr("Type"), Documentation: asMarkdown("abc")},
				{Label: "Abcd", Kind: &defDistinctKind, Detail: cast.ToPtr("Type"), Documentation: nil},
			}},
		{
			name: "Finds matching typedef names",
			input: `
			<* abc *>
			typedef Abc = Struct;
			typedef Abcd = Enum;
			`,
			expression: "Abcd",
			expected: []protocol.CompletionItem{
				{Label: "Abcd", Kind: &defDistinctKind, Detail: cast.ToPtr("Type"), Documentation: nil},
			}},
		{
			name: "Finds struct member but no methods on instance of non-inline typedef of struct",
			input: `
			typedef Abc = Struct;
			Abc x = { 5 };
			`,
			expression: "x.",
			expected: []protocol.CompletionItem{
				{Label: "field", Kind: &fieldKind, Detail: cast.ToPtr("int"), Documentation: nil},
			}},
		{
			name: "Finds struct member and methods on instance of inline typedef of struct",
			input: `
			typedef Abc = inline Struct;
			Abc x = { 5 };
			`,
			expression: "x.",
			expected: []protocol.CompletionItem{
				{Label: "field", Kind: &fieldKind, Detail: cast.ToPtr("int"), Documentation: nil},
				{
					Label:      "Struct.fight",
					Kind:       &methodKind,
					Detail:     cast.ToPtr("fn void(Struct self)"),
					FilterText: cast.ToPtr("fight"),
					TextEdit: protocol.TextEdit{
						NewText: "fight",
						Range:   protocol_utils.NewLSPRange(19, 2, 19, 2),
					},
					Documentation: asMarkdown("Fight it")},
			}},
		{
			name: "Finds matching struct members on instance of inline typedef of struct",
			input: `
			typedef Abc = inline Struct;
			Abc x = { 5 };
			`,
			expression: "x.fie",
			expected: []protocol.CompletionItem{
				CreateAccessCompletionItem("field", fieldKind, "int", protocol_utils.NewLSPRange(19, 2, 19, 5)),
			}},
		{
			name: "Finds matching methods on instance of inline typedef of struct",
			input: `
			typedef Abc = inline Struct;
			Abc x = { 5 };
			`,
			expression: "x.fig",
			expected: []protocol.CompletionItem{
				{
					Label:      "Struct.fight",
					Kind:       &methodKind,
					Detail:     cast.ToPtr("fn void(Struct self)"),
					FilterText: cast.ToPtr("fight"),
					TextEdit: protocol.TextEdit{
						NewText: "fight",
						Range:   protocol_utils.NewLSPRange(19, 2, 19, 5),
					},
					Documentation: asMarkdown("Fight it")},
			}},
		{
			name: "Finds struct members and methods on chain of inline typedef of struct",
			input: `
			typedef Abc = inline Struct;
			typedef Def = inline Abc;
			typedef Ghi = inline Def;
			typedef Fjk = inline Ghi;
			Fjk x = { 5 };
			`,
			expression: "x.",
			expected: []protocol.CompletionItem{
				{Label: "field", Kind: &fieldKind, Detail: cast.ToPtr("int"), Documentation: nil},
				{
					Label:      "Struct.fight",
					Kind:       &methodKind,
					Detail:     cast.ToPtr("fn void(Struct self)"),
					FilterText: cast.ToPtr("fight"),
					TextEdit: protocol.TextEdit{
						NewText: "fight",
						Range:   protocol_utils.NewLSPRange(22, 2, 22, 2),
					},
					Documentation: asMarkdown("Fight it")},
			}},
		{
			name: "Does not find methods on chain of typedef of struct where one is non-inline",
			input: `
			typedef Abc = inline Struct;
			typedef Def = inline Abc;
			typedef Ghi = Def;
			typedef Fjk = inline Ghi;
			Fjk x = { 5 };
			`,
			expression: "x.",
			expected: []protocol.CompletionItem{
				{Label: "field", Kind: &fieldKind, Detail: cast.ToPtr("int"), Documentation: nil},
			}},
		{
			name: "Finds enum associated values and methods on instance of inline typedef of enum",
			input: `
			typedef Aenum = inline Enum;
			Aenum x = Enum.AAA;
			`,
			expression: "x.",
			expected: []protocol.CompletionItem{
				{Label: "data", Kind: &varKind, Detail: cast.ToPtr("int"), Documentation: nil},
				{
					Label:      "Enum.doer",
					Kind:       &methodKind,
					Detail:     cast.ToPtr("fn void(Enum self)"),
					FilterText: cast.ToPtr("doer"),
					TextEdit: protocol.TextEdit{
						NewText: "doer",
						Range:   protocol_utils.NewLSPRange(19, 2, 19, 2),
					},
					Documentation: nil},
			}},
		{
			name: "Finds enum associated values but not methods on instance of non-inline typedef of enum",
			input: `
			typedef Aenum = Enum;
			Aenum x = Enum.AAA;
			`,
			expression: "x.",
			expected: []protocol.CompletionItem{
				{Label: "data", Kind: &varKind, Detail: cast.ToPtr("int"), Documentation: nil},
			}},
		{
			name: "Finds associated values and methods on chain of inline typedef of enum",
			input: `
			typedef Abc = inline Enum;
			typedef Def = inline Abc;
			typedef Ghi = inline Def;
			typedef Fjk = inline Ghi;
			Fjk x = { 5 };
			`,
			expression: "x.",
			expected: []protocol.CompletionItem{
				{Label: "data", Kind: &varKind, Detail: cast.ToPtr("int"), Documentation: nil},
				{
					Label:      "Enum.doer",
					Kind:       &methodKind,
					Detail:     cast.ToPtr("fn void(Enum self)"),
					FilterText: cast.ToPtr("doer"),
					TextEdit: protocol.TextEdit{
						NewText: "doer",
						Range:   protocol_utils.NewLSPRange(22, 2, 22, 2),
					},
					Documentation: nil},
			}},
		{
			name: "Does not find methods on chain of typedef of enum where one is non-inline",
			input: `
			typedef Abc = inline Enum;
			typedef Def = inline Abc;
			typedef Ghi = Def;
			typedef Fjk = inline Ghi;
			Fjk x = { 5 };
			`,
			expression: "x.",
			expected: []protocol.CompletionItem{
				{Label: "data", Kind: &varKind, Detail: cast.ToPtr("int"), Documentation: nil},
			}},
		{
			name: "Finds nothing on instance of non-inline typedef of fault",
			input: `
			typedef Afault = Fault;
			Afault x = Fault.FIRST_FAULT;
			`,
			expression: "x.",
			expected:   []protocol.CompletionItem{}},
		{
			name: "Finds struct member but no methods on instance of non-inline typedef of struct def alias",
			input: `
			typedef Abc = StructAlias;
			Abc x = { 5 };
			`,
			expression: "x.",
			expected: []protocol.CompletionItem{
				{Label: "field", Kind: &fieldKind, Detail: cast.ToPtr("int"), Documentation: nil},
			}},
		{
			name: "Finds struct member and methods on instance of inline typedef of struct def alias",
			input: `
			typedef Abc = inline StructAlias;
			Abc x = { 5 };
			`,
			expression: "x.",
			expected: []protocol.CompletionItem{
				{Label: "field", Kind: &fieldKind, Detail: cast.ToPtr("int"), Documentation: nil},
				{
					Label:      "Struct.fight",
					Kind:       &methodKind,
					Detail:     cast.ToPtr("fn void(Struct self)"),
					FilterText: cast.ToPtr("fight"),
					TextEdit: protocol.TextEdit{
						NewText: "fight",
						Range:   protocol_utils.NewLSPRange(19, 2, 19, 2),
					},
					Documentation: asMarkdown("Fight it")},
			}},
		{
			name: "Finds typedef methods as well as struct members on non-inline typedef of struct",
			input: `
			typedef Abc = Struct;
			fn void Abc.distmethod(self) {}
			Abc x = { 5 };
			`,
			expression: "x.",
			expected: []protocol.CompletionItem{
				{
					Label:      "Abc.distmethod",
					Kind:       &methodKind,
					Detail:     cast.ToPtr("fn void(Abc self)"),
					FilterText: cast.ToPtr("distmethod"),
					TextEdit: protocol.TextEdit{
						NewText: "distmethod",
						Range:   protocol_utils.NewLSPRange(20, 2, 20, 3),
					},
					Documentation: nil},
				{Label: "field", Kind: &fieldKind, Detail: cast.ToPtr("int"), Documentation: nil},
			}},
		{
			name: "Finds typedef methods as well as struct members and methods on inline typedef of struct",
			input: `
			typedef Abc = inline Struct;
			fn void Abc.distmethod(self) {}
			Abc x = { 5 };
			`,
			expression: "x.",
			expected: []protocol.CompletionItem{
				{
					Label:      "Abc.distmethod",
					Kind:       &methodKind,
					Detail:     cast.ToPtr("fn void(Abc self)"),
					FilterText: cast.ToPtr("distmethod"),
					TextEdit: protocol.TextEdit{
						NewText: "distmethod",
						Range:   protocol_utils.NewLSPRange(20, 2, 20, 3),
					},
					Documentation: nil},
				{Label: "field", Kind: &fieldKind, Detail: cast.ToPtr("int"), Documentation: nil},
				{
					Label:      "Struct.fight",
					Kind:       &methodKind,
					Detail:     cast.ToPtr("fn void(Struct self)"),
					FilterText: cast.ToPtr("fight"),
					TextEdit: protocol.TextEdit{
						NewText: "fight",
						Range:   protocol_utils.NewLSPRange(20, 2, 20, 2),
					},
					Documentation: asMarkdown("Fight it")},
			}},
		{
			name: "Finds all typedef methods across chain of inline typedef of struct, plus the struct's members and methods",
			input: `
			typedef Aabc = inline Struct;
			typedef Adef = inline Aabc;
			typedef Aghi = inline Adef;
			typedef Ajkl = inline Aghi;
			fn void Aabc.abcmethod(self) {}
			fn void Adef.defmethod(self) {}
			fn void Aghi.ghimethod(self) {}
			fn void Ajkl.jklmethod(self) {}
			Ajkl x = { 5 };
			`,
			expression: "x.",
			expected: []protocol.CompletionItem{
				{
					Label:      "Aabc.abcmethod",
					Kind:       &methodKind,
					Detail:     cast.ToPtr("fn void(Aabc self)"),
					FilterText: cast.ToPtr("abcmethod"),
					TextEdit: protocol.TextEdit{
						NewText: "abcmethod",
						Range:   protocol_utils.NewLSPRange(26, 2, 26, 3),
					},
					Documentation: nil},
				{
					Label:      "Adef.defmethod",
					Kind:       &methodKind,
					Detail:     cast.ToPtr("fn void(Adef self)"),
					FilterText: cast.ToPtr("defmethod"),
					TextEdit: protocol.TextEdit{
						NewText: "defmethod",
						Range:   protocol_utils.NewLSPRange(26, 2, 26, 3),
					},
					Documentation: nil},
				{
					Label:      "Aghi.ghimethod",
					Kind:       &methodKind,
					Detail:     cast.ToPtr("fn void(Aghi self)"),
					FilterText: cast.ToPtr("ghimethod"),
					TextEdit: protocol.TextEdit{
						NewText: "ghimethod",
						Range:   protocol_utils.NewLSPRange(26, 2, 26, 3),
					},
					Documentation: nil},
				{
					Label:      "Ajkl.jklmethod",
					Kind:       &methodKind,
					Detail:     cast.ToPtr("fn void(Ajkl self)"),
					FilterText: cast.ToPtr("jklmethod"),
					TextEdit: protocol.TextEdit{
						NewText: "jklmethod",
						Range:   protocol_utils.NewLSPRange(26, 2, 26, 3),
					},
					Documentation: nil},
				{Label: "field", Kind: &fieldKind, Detail: cast.ToPtr("int"), Documentation: nil},
				{
					Label:      "Struct.fight",
					Kind:       &methodKind,
					Detail:     cast.ToPtr("fn void(Struct self)"),
					FilterText: cast.ToPtr("fight"),
					TextEdit: protocol.TextEdit{
						NewText: "fight",
						Range:   protocol_utils.NewLSPRange(26, 2, 26, 2),
					},
					Documentation: asMarkdown("Fight it")},
			}},
		{
			name: "Finds typedef methods across chain of distincts of struct up to non-inline, plus the struct's members only",
			input: `
			typedef Aabc = inline Struct;
			typedef Adef = inline Aabc;
			typedef Aghi = Adef;
			typedef Ajkl = inline Aghi;
			fn void Aabc.abcmethod(self) {}
			fn void Adef.defmethod(self) {}
			fn void Aghi.ghimethod(self) {}
			fn void Ajkl.jklmethod(self) {}
			Ajkl x = { 5 };
			`,
			expression: "x.",
			expected: []protocol.CompletionItem{
				{
					Label:      "Aghi.ghimethod",
					Kind:       &methodKind,
					Detail:     cast.ToPtr("fn void(Aghi self)"),
					FilterText: cast.ToPtr("ghimethod"),
					TextEdit: protocol.TextEdit{
						NewText: "ghimethod",
						Range:   protocol_utils.NewLSPRange(26, 2, 26, 3),
					},
					Documentation: nil},
				{
					Label:      "Ajkl.jklmethod",
					Kind:       &methodKind,
					Detail:     cast.ToPtr("fn void(Ajkl self)"),
					FilterText: cast.ToPtr("jklmethod"),
					TextEdit: protocol.TextEdit{
						NewText: "jklmethod",
						Range:   protocol_utils.NewLSPRange(26, 2, 26, 3),
					},
					Documentation: nil},
				{Label: "field", Kind: &fieldKind, Detail: cast.ToPtr("int"), Documentation: nil},
			}},
		{
			name: "Finds all typedef methods across chain of inline distincts of enum, plus the enum's associated values and methods",
			input: `
			typedef Aabc = inline Enum;
			typedef Adef = inline Aabc;
			typedef Aghi = inline Adef;
			typedef Ajkl = inline Aghi;
			fn void Aabc.abcmethod(self) {}
			fn void Adef.defmethod(self) {}
			fn void Aghi.ghimethod(self) {}
			fn void Ajkl.jklmethod(self) {}
			Ajkl x = { 5 };
			`,
			expression: "x.",
			expected: []protocol.CompletionItem{
				{
					Label:      "Aabc.abcmethod",
					Kind:       &methodKind,
					Detail:     cast.ToPtr("fn void(Aabc self)"),
					FilterText: cast.ToPtr("abcmethod"),
					TextEdit: protocol.TextEdit{
						NewText: "abcmethod",
						Range:   protocol_utils.NewLSPRange(26, 2, 26, 3),
					},
					Documentation: nil},
				{
					Label:      "Adef.defmethod",
					Kind:       &methodKind,
					Detail:     cast.ToPtr("fn void(Adef self)"),
					FilterText: cast.ToPtr("defmethod"),
					TextEdit: protocol.TextEdit{
						NewText: "defmethod",
						Range:   protocol_utils.NewLSPRange(26, 2, 26, 3),
					},
					Documentation: nil},
				{
					Label:      "Aghi.ghimethod",
					Kind:       &methodKind,
					Detail:     cast.ToPtr("fn void(Aghi self)"),
					FilterText: cast.ToPtr("ghimethod"),
					TextEdit: protocol.TextEdit{
						NewText: "ghimethod",
						Range:   protocol_utils.NewLSPRange(26, 2, 26, 3),
					},
					Documentation: nil},
				{
					Label:      "Ajkl.jklmethod",
					Kind:       &methodKind,
					Detail:     cast.ToPtr("fn void(Ajkl self)"),
					FilterText: cast.ToPtr("jklmethod"),
					TextEdit: protocol.TextEdit{
						NewText: "jklmethod",
						Range:   protocol_utils.NewLSPRange(26, 2, 26, 3),
					},
					Documentation: nil},
				{Label: "data", Kind: &varKind, Detail: cast.ToPtr("int"), Documentation: nil},
				{
					Label:      "Enum.doer",
					Kind:       &methodKind,
					Detail:     cast.ToPtr("fn void(Enum self)"),
					FilterText: cast.ToPtr("doer"),
					TextEdit: protocol.TextEdit{
						NewText: "doer",
						Range:   protocol_utils.NewLSPRange(26, 2, 26, 2),
					},
					Documentation: nil},
			}},
		{
			name: "Finds typedef methods across chain of typedef of enum up to non-inline, plus the enum's associated values only",
			input: `
			typedef Aabc = inline Enum;
			typedef Adef = inline Aabc;
			typedef Aghi = Adef;
			typedef Ajkl = inline Aghi;
			fn void Aabc.abcmethod(self) {}
			fn void Adef.defmethod(self) {}
			fn void Aghi.ghimethod(self) {}
			fn void Ajkl.jklmethod(self) {}
			Ajkl x = { 5 };
			`,
			expression: "x.",
			expected: []protocol.CompletionItem{
				{
					Label:      "Aghi.ghimethod",
					Kind:       &methodKind,
					Detail:     cast.ToPtr("fn void(Aghi self)"),
					FilterText: cast.ToPtr("ghimethod"),
					TextEdit: protocol.TextEdit{
						NewText: "ghimethod",
						Range:   protocol_utils.NewLSPRange(26, 2, 26, 3),
					},
					Documentation: nil},
				{
					Label:      "Ajkl.jklmethod",
					Kind:       &methodKind,
					Detail:     cast.ToPtr("fn void(Ajkl self)"),
					FilterText: cast.ToPtr("jklmethod"),
					TextEdit: protocol.TextEdit{
						NewText: "jklmethod",
						Range:   protocol_utils.NewLSPRange(26, 2, 26, 3),
					},
					Documentation: nil},
				{Label: "data", Kind: &varKind, Detail: cast.ToPtr("int"), Documentation: nil},
			}},
		{
			name: "Finds struct members but not methods on top-level type of non-inline typedef of struct",
			input: `
			typedef Abc = Struct;
			`,
			expression: "Abc.",
			expected: []protocol.CompletionItem{
				{Label: "field", Kind: &fieldKind, Detail: cast.ToPtr("int"), Documentation: nil},
			}},
		{
			name: "Finds struct members but not methods on top-level type of inline typedef of struct",
			input: `
			typedef Abc = inline Struct;
			`,
			expression: "Abc.",
			expected: []protocol.CompletionItem{
				{Label: "field", Kind: &fieldKind, Detail: cast.ToPtr("int"), Documentation: nil},
			}},
		{
			name: "Does not find enum constants or methods on top-level type of non-inline typedef of enum",
			input: `
			typedef Abc = Enum;
			`,
			expression: "Abc.",
			expected:   []protocol.CompletionItem{}},
		{
			name: "Does not find enum constants or methods on top-level type of inline typedef of enum",
			input: `
			typedef Abc = inline Enum;
			`,
			expression: "Abc.",
			expected:   []protocol.CompletionItem{}},
		{
			name: "Finds struct member but no methods on top-level type of non-inline typedef of inline typedef of struct",
			input: `
			typedef Abc = inline Struct;
			typedef AbcAbc = Abc;
			fn void Abc.distmethod(self) {}
			`,
			expression: "AbcAbc.",
			expected: []protocol.CompletionItem{
				{Label: "field", Kind: &fieldKind, Detail: cast.ToPtr("int"), Documentation: nil},
			}},
		{
			name: "Finds struct member but no methods on top-level type of inline typedef of inline typedef of struct",
			input: `
			typedef Abc = inline Struct;
			typedef AbcAbc = inline Abc;
			fn void Abc.distmethod(self) {}
			fn void AbcAbc.distdistmethod(self) {}
			`,
			expression: "AbcAbc.",
			expected: []protocol.CompletionItem{
				{Label: "field", Kind: &fieldKind, Detail: cast.ToPtr("int"), Documentation: nil},
			}},
		{
			name: "Finds struct member but no methods on top-level type of non-inline typedef of inline typedef of struct def alias",
			input: `
			typedef Abc = inline StructAlias;
			typedef AbcAbc = Abc;
			fn void Abc.distmethod(self) {}
			`,
			expression: "AbcAbc.",
			expected: []protocol.CompletionItem{
				{Label: "field", Kind: &fieldKind, Detail: cast.ToPtr("int"), Documentation: nil},
			}},
		{
			name: "Finds struct member but no methods on top-level type of inline typedef of inline typedef of struct def alias",
			input: `
			typedef Abc = inline StructAlias;
			typedef AbcAbc = inline Abc;
			fn void Abc.distmethod(self) {}
			fn void AbcAbc.distdistmethod(self) {}
			`,
			expression: "AbcAbc.",
			expected: []protocol.CompletionItem{
				{Label: "field", Kind: &fieldKind, Detail: cast.ToPtr("int"), Documentation: nil},
			}},
	}

	for n, tt := range cases {
		t.Run(fmt.Sprintf("Case #%d - "+tt.name, n), func(t *testing.T) {
			expr := ""
			if tt.expression != "" {
				// Add cursor at the end of expression if applicable
				// If expression ends with '.', use '|||x;' for valid syntax after cursor removal
				// Otherwise use '|||;' since the expression already ends with an identifier
				suffix := "|||;\n}"
				if strings.HasSuffix(tt.expression, ".") {
					suffix = "|||x;\n}"
				}
				expr = `
fn void func() {
` + tt.expression + suffix
			}

			completions := filterOutKeywordSuggestions(CompleteAtCursor(preamble + tt.input + expr))

			assert.Lenf(t, completions, len(tt.expected), "Different amount of completions: %s", preamble+tt.input+expr)
			assert.Equal(t, tt.expected, completions, "Completions don't match")
		})
	}
}

func TestBuildCompletionList_struct_triggered_by_dot_without_dot_in_buffer(t *testing.T) {
	source := `struct Color { int red; int green; int blue; }
	fn void Color.toHex() {}
	fn void main() {
    Color c;
    c|||
	}`
	state := NewTestState()
	cursorlessSource, position := parseBodyWithCursor(source)
	state.registerDoc("test.c3", cursorlessSource)

	search := NewSearchWithoutLog()
	completionList := filterOutKeywordSuggestions(search.BuildCompletionList(
		context.CursorContext{
			Position:          position,
			DocURI:            "test.c3",
			CompletionTrigger: ".",
		},
		&state.state,
	))

	assert.Len(t, completionList, 4)
	assertCompletionLabels(t, completionList, "red", "green", "blue", "Color.toHex")
}

func TestBuildCompletionList_interfaces(t *testing.T) {
	t.Run("should complete interface name", func(t *testing.T) {

		//doc := state.GetDoc("app.c3")
		//completionList := state.language.BuildCompletionList(&doc, buildPosition(5, 18))

		state := NewTestState()
		state.registerDoc(
			"app.c3",
			`
		<* doc *>
		interface EmulatorConsole
		{
			fn void run();
		}
		struct Emu (Emul){}
		`)
		search := NewSearchWithoutLog()
		completionList := search.BuildCompletionList(
			context.CursorContext{
				Position: buildPosition(7, 18),
				DocURI:   "app.c3",
			},
			&state.state)

		assert.Equal(t, 1, len(completionList), "Different items to suggest")
		assert.Equal(
			t,
			[]protocol.CompletionItem{
				{
					Label:         "EmulatorConsole",
					Kind:          cast.ToPtr(protocol.CompletionItemKindInterface),
					Detail:        cast.ToPtr("Interface"),
					Documentation: asMarkdown("doc"),
				},
			},
			completionList,
		)
	})
}

func CreateCompletionItem(label string, kind protocol.CompletionItemKind, detail string) protocol.CompletionItem {
	return protocol.CompletionItem{Label: label, Kind: &kind, Detail: &detail, Documentation: nil}
}

func CreateAccessCompletionItem(label string, kind protocol.CompletionItemKind, detail string, editRange protocol.Range) protocol.CompletionItem {
	return protocol.CompletionItem{
		Label:         label,
		Kind:          &kind,
		Detail:        &detail,
		Documentation: nil,
		FilterText:    cast.ToPtr(label),
		TextEdit: protocol.TextEdit{
			NewText: label,
			Range:   editRange,
		},
	}
}

func CreateCompletionItemWithDoc(label string, kind protocol.CompletionItemKind, detail string, doc string) protocol.CompletionItem {
	return protocol.CompletionItem{Label: label, Kind: &kind, Detail: &detail, Documentation: asMarkdown(doc)}
}

func assertCompletionLabels(t *testing.T, completionList []protocol.CompletionItem, labels ...string) {
	t.Helper()

	found := map[string]bool{}
	for _, item := range completionList {
		found[item.Label] = true
	}
	for _, label := range labels {
		assert.True(t, found[label], "expected completion %q in %v", label, completionList)
	}
}

func assertCompletionLabelMissing(t *testing.T, completionList []protocol.CompletionItem, label string) {
	t.Helper()

	for _, item := range completionList {
		assert.NotEqual(t, label, item.Label, "did not expect completion %q in %v", label, completionList)
	}
}

func assertCompletionKind(t *testing.T, completionList []protocol.CompletionItem, label string, kind protocol.CompletionItemKind) {
	t.Helper()

	for _, item := range completionList {
		if item.Label == label {
			require.NotNil(t, item.Kind)
			assert.Equal(t, kind, *item.Kind)
			return
		}
	}
	t.Fatalf("completion %q was not found in %v", label, completionList)
}

func requireCompletionItem(t *testing.T, completionList []protocol.CompletionItem, label string) protocol.CompletionItem {
	t.Helper()

	for _, item := range completionList {
		if item.Label == label {
			return item
		}
	}

	t.Fatalf("completion %q was not found in %v", label, completionList)
	return protocol.CompletionItem{}
}

func TestBuildCompletionList_should_resolve_(t *testing.T) {
	state := NewTestState()
	state.registerDoc(
		"app.c3",
		`module app;
		import my::io;
		fn void main() {
			io::
		}`)

	state.registerDoc(
		"my.c3",
		`module my::io;
				int suggestion = 10;
				`,
	)
	state.registerDoc(
		"trap.c3",
		`module invalid::io;
		int invalidSuggestion = 10;
		`,
	)

	search := NewSearchWithoutLog()
	completionList := search.BuildCompletionList(
		context.CursorContext{
			Position: buildPosition(4, 7),
			DocURI:   "app.c3",
		},
		&state.state)

	assert.Equal(t, 1, len(completionList), "Wrong number of items to suggest")
	assert.Equal(
		t,
		[]protocol.CompletionItem{
			{
				Label:  "suggestion",
				Kind:   cast.ToPtr(protocol.CompletionItemKindVariable),
				Detail: cast.ToPtr("int"),
			},
		},
		completionList,
	)
}

func TestBuildCompletionList_cross_module_enum_plain_symbol(t *testing.T) {
	// Test: typing "Fo" in a module that imports another module defining an Foo enum.
	// The completion should suggest "Foo" from the imported module.
	state := NewTestState()
	state.registerDoc(
		"my.c3",
		`module my;

		enum Foo : int {
			ZERO,
			ONE,
			TWO,
		}`)

	state.registerDoc(
		"app.c3",
		`module app;
		import my;

		fn void test() {
			Fo
		}`)

	search := NewSearchWithoutLog()
	completionList := search.BuildCompletionList(
		context.CursorContext{
			Position: buildPosition(5, 5),
			DocURI:   "app.c3",
		},
		&state.state)

	completionList = filterOutKeywordSuggestions(completionList)

	found := false
	for _, item := range completionList {
		if item.Label == "Foo" {
			found = true
			break
		}
	}
	assert.True(t, found, "Expected 'Foo' enum from imported module in completion list, got: %v", completionList)
}

func TestBuildCompletionList_does_not_inline_enum_values_from_unimported_child_module(t *testing.T) {
	state := NewTestState()
	state.registerDoc(
		"flags.c3",
		`module app::flags;

		enum WindowMode : int {
			BORDERLESS,
			RESIZABLE,
		}`)

	state.registerDoc(
		"app.c3",
		`module app;

		fn void test() {
			BORD
		}`)

	search := NewSearchWithoutLog()
	completionList := filterOutKeywordSuggestions(search.BuildCompletionList(
		context.CursorContext{
			Position: buildPosition(4, 8),
			DocURI:   "app.c3",
		},
		&state.state,
	))

	for _, item := range completionList {
		assert.NotEqual(t, "BORDERLESS", item.Label, "enum values from child modules require the parent enum/module path")
	}
}

func TestBuildCompletionList_cross_module_enum_with_module_path(t *testing.T) {
	// Test: typing "my::Fo" should suggest "Foo" from my module.
	state := NewTestState()
	state.registerDoc(
		"my.c3",
		`module my;

		enum Foo : int {
			ZERO,
			ONE,
			TWO,
		}`)

	state.registerDoc(
		"app.c3",
		`module app;
		import my;

		fn void test() {
			my::Fo
		}`)

	search := NewSearchWithoutLog()
	completionList := search.BuildCompletionList(
		context.CursorContext{
			Position: buildPosition(5, 9),
			DocURI:   "app.c3",
		},
		&state.state)

	completionList = filterOutKeywordSuggestions(completionList)

	found := false
	for _, item := range completionList {
		if item.Label == "Foo" {
			found = true
			break
		}
	}
	assert.True(t, found, "Expected 'Foo' enum in completion list when using module path, got: %v", completionList)
}

func TestBuildCompletionList_cross_module_enum_dot_completion(t *testing.T) {
	// Test: typing "my::Foo." should suggest enum values ZERO, ONE_IMM, TWO_IMM.
	state := NewTestState()
	state.registerDoc(
		"my.c3",
		`module app;

		enum Foo : char {
			ZERO,
			ONE,
			TWO,
		}`)

	state.registerDoc(
		"app.c3",
		`module app;
		import my;

		fn void test() {
			my::Foo.
		}`)

	search := NewSearchWithoutLog()
	completionList := search.BuildCompletionList(
		context.CursorContext{
			Position: buildPosition(5, 11),
			DocURI:   "app.c3",
		},
		&state.state)
	completionList = filterOutKeywordSuggestions(completionList)

	expectedNames := map[string]bool{"ZERO": false, "ONE": false, "TWO": false}
	for _, item := range completionList {
		if _, ok := expectedNames[item.Label]; ok {
			expectedNames[item.Label] = true
		}
	}

	for name, found := range expectedNames {
		assert.True(t, found, "Expected enum value '%s' in completion list, got: %v", name, completionList)
	}
}

func TestBuildCompletionList_imported_generic_struct_field_methods(t *testing.T) {
	state := NewTestState()
	search := NewSearchWithoutLog()

	appSource, position := parseBodyWithCursor(
		`module app;
		import std::collections::list;

		struct Sphere {}
		struct HittableList
		{
			List{Sphere} items;
		}

		fn void HittableList.add(HittableList* self)
		{
			self.items.|||
		}`,
	)
	state.registerDoc("app.c3", appSource)
	state.registerDoc(
		"list.c3",
		`module std::collections::list <Type>;

		struct List
		{
			Type *entries;
		}

		fn void List.push(&self, Type element) {}
		fn sz List.len(&self) {}`,
	)

	completionList := filterOutKeywordSuggestions(search.BuildCompletionList(
		context.CursorContext{
			Position: position,
			DocURI:   "app.c3",
		},
		&state.state,
	))
	labels := completionLabelsByKind(completionList)

	assert.Contains(t, labels, "List.push", "expected imported generic List methods, got: %v", completionList)
	assert.Contains(t, labels, "List.len", "expected imported generic List methods, got: %v", completionList)
}

func TestBuildCompletionList_imported_generic_struct_field_methods_with_self_shorthand(t *testing.T) {
	state := NewTestState()
	search := NewSearchWithoutLog()

	appSource, position := parseBodyWithCursor(
		`module app;
		import std::collections::list;

		struct Sphere {}
		struct HittableList
		{
			List{Sphere} items;
		}

		fn void HittableList.add(&self)
		{
			self.items.|||
		}`,
	)
	state.registerDoc("app.c3", appSource)
	state.registerDoc(
		"list.c3",
		`module std::collections::list <Type>;

		struct List
		{
			Type *entries;
		}

		fn void List.push(&self, Type element) {}
		fn sz List.len(&self) {}`,
	)

	completionList := filterOutKeywordSuggestions(search.BuildCompletionList(
		context.CursorContext{
			Position: position,
			DocURI:   "app.c3",
		},
		&state.state,
	))
	labels := completionLabelsByKind(completionList)

	assert.Contains(t, labels, "List.push", "expected imported generic List methods, got: %v", completionList)
	assert.Contains(t, labels, "List.len", "expected imported generic List methods, got: %v", completionList)
}

func TestBuildCompletionList_alias_to_imported_generic_struct_field_methods(t *testing.T) {
	state := NewTestState()
	search := NewSearchWithoutLog()

	appSource, position := parseBodyWithCursor(
		`module app;
		import std::collections::interfacelist;
		import std::collections::list;

		alias DayList = interfacelist::InterfaceList{Day};

		interface Day {}
		interface Printable {}
		struct Formatter {}
		struct Answers {}

		struct YearHarness (Printable)
		{
			int year;
			DayList days;
		}

		fn sz? YearHarness.to_format(&self, Formatter* fmt) @dynamic
		{
			self.days.|||
			self.days.tinit();

			@pool()
			{
				List{Answers} answers;
			};

			return 0;
		}`,
	)
	state.registerDoc("app.c3", appSource)
	state.registerDoc(
		"interfacelist.c3",
		`module std::collections::interfacelist <Type>;

		struct InterfaceList
		{
			Type *entries;
		}

		fn InterfaceList* InterfaceList.tinit(&self, sz initial_capacity = 16) {}
		fn sz InterfaceList.len(&self) {}`,
	)
	state.registerDoc(
		"list.c3",
		`module std::collections::list <Type>;

		struct List
		{
			Type *entries;
		}`,
	)

	completionList := filterOutKeywordSuggestions(search.BuildCompletionList(
		context.CursorContext{
			Position: position,
			DocURI:   "app.c3",
		},
		&state.state,
	))
	labels := completionLabelsByKind(completionList)

	assert.Contains(t, labels, "InterfaceList.tinit", "expected imported generic alias methods, got: %v", completionList)
	assert.Contains(t, labels, "InterfaceList.len", "expected imported generic alias methods, got: %v", completionList)
}

func TestBuildCompletionList_self_alias_generic_field_dot_trigger_suggests_container_methods(t *testing.T) {
	state := NewTestState()
	search := NewSearchWithoutLog()

	appSource, position := parseBodyWithCursor(
		`module app;
		import std::collections::interfacelist;

		alias DayList = interfacelist::InterfaceList{Day};

		interface Day {}

		struct YearHarness
		{
			DayList days;
		}

		fn void YearHarness.init(&self, Allocator alloc, int year)
		{
			self.days.|||
		}`,
	)
	state.registerDoc("app.c3", appSource)
	state.registerDoc(
		"interfacelist.c3",
		`module std::collections::interfacelist <Type>;

		struct InterfaceList
		{
			Type *entries;
		}

		fn void InterfaceList.init(&self, Allocator alloc, sz initial_capacity = 16) {}
		fn void InterfaceList.free(&self) {}`,
	)

	completionList := filterOutKeywordSuggestions(search.BuildCompletionList(
		context.CursorContext{
			Position:          position,
			DocURI:            "app.c3",
			CompletionTrigger: ".",
		},
		&state.state,
	))
	labels := completionLabelsByKind(completionList)

	assert.Contains(t, labels, "InterfaceList.init", "expected imported generic alias methods, got: %v", completionList)
	assert.Contains(t, labels, "InterfaceList.free", "expected imported generic alias methods, got: %v", completionList)
	assert.NotContains(t, labels, "DayList", "expected member completion without unrelated scope fallback, got: %v", completionList)
}

func TestBuildCompletionList_emptyPrefixInsideMethodBodySuggestsScopeSymbols(t *testing.T) {
	completionList := filterOutKeywordSuggestions(CompleteAtCursor(`module app;
import std::collections::list;

struct Logger {
	List{String} messages;
}

fn void Logger.log(&self, String message, args...) {
	|||
}`))

	assertCompletionLabels(t, completionList, "self", "message", "args")
	assertCompletionKind(t, completionList, "self", protocol.CompletionItemKindVariable)
	assertCompletionKind(t, completionList, "message", protocol.CompletionItemKindVariable)
	assertCompletionKind(t, completionList, "args", protocol.CompletionItemKindVariable)
}

func TestBuildCompletionList_emptyPrefixInsideMacroMethodBodySuggestsArguments(t *testing.T) {
	complete := func(bodyLine string) []protocol.CompletionItem {
		return filterOutKeywordSuggestions(CompleteAtCursor(`module app;

struct Entity
{
	int id;
}

struct Registry
{
	int count;
}

macro void Registry.add_component(&self, $Type, Entity entity)
{
	` + bodyLine + `
}`))
	}

	cases := []struct {
		name     string
		bodyLine string
		labels   []string
	}{
		{name: "empty", bodyLine: "|||", labels: []string{"self", "$Type", "entity"}},
		{name: "self prefix", bodyLine: "s|||", labels: []string{"self"}},
		{name: "compile-time type prefix", bodyLine: "$T|||", labels: []string{"$Type"}},
		{name: "compile-time argument inside call", bodyLine: "component_type_id($T|||)", labels: []string{"$Type"}},
		{name: "entity prefix", bodyLine: "ent|||", labels: []string{"entity"}},
	}

	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			completionList := complete(tt.bodyLine)
			assertCompletionLabels(t, completionList, tt.labels...)
			for _, label := range tt.labels {
				assertCompletionKind(t, completionList, label, protocol.CompletionItemKindVariable)
			}
		})
	}
}

func TestBuildCompletionList_compileTimeMacroArgumentPrefixUsesExplicitReplacement(t *testing.T) {
	source, position := parseBodyWithCursor(`module app;

struct Entity
{
	int id;
}

struct Registry
{
	int count;
}

macro void Registry.add_component(&self, $Type, Entity entity)
{
	$T|||
}`)
	state := NewTestState()
	search := NewSearchWithoutLog()
	state.registerDoc("app.c3", source)

	completionList := filterOutKeywordSuggestions(search.BuildCompletionList(
		context.CursorContext{
			Position: position,
			DocURI:   "app.c3",
		},
		&state.state,
	))
	item := requireCompletionItem(t, completionList, "$Type")

	require.NotNil(t, item.FilterText)
	assert.Equal(t, "$Type", *item.FilterText)
	textEdit, ok := item.TextEdit.(protocol.TextEdit)
	require.True(t, ok, "compile-time variable completion should replace the full typed $ prefix")
	assert.Equal(t, "$Type", textEdit.NewText)

	doc := document.NewDocument("app.c3", source)
	prefixStart := position.IndexIn(source) - len("$T")
	expectedRange := symbols.Range{
		Start: doc.SourceCode.OffsetToPosition(prefixStart),
		End:   position,
	}
	assert.Equal(t, expectedRange.ToLSP(), textEdit.Range)
}

func TestBuildCompletionList_typedCompileTimeMacroArgumentInsideCall(t *testing.T) {
	source, position := parseBodyWithCursor(`module app;

enum ComponentType : int
{
	TRANSFORM,
}

fn int component_type_id(ComponentType component_type) { return 0; }

struct Entity
{
	int id;
}

macro void Entity.remove_component(&self, ComponentType $component_type)
{
	component_type_id($compo|||)
}`)
	state := NewTestState()
	search := NewSearchWithoutLog()
	state.registerDoc("app.c3", source)

	completionList := filterOutKeywordSuggestions(search.BuildCompletionList(
		context.CursorContext{
			Position: position,
			DocURI:   "app.c3",
		},
		&state.state,
	))

	assertCompletionLabels(t, completionList, "$component_type")
	assertCompletionKind(t, completionList, "$component_type", protocol.CompletionItemKindVariable)
}

func TestBuildCompletionList_typedCompileTimeMacroArgumentInsideCallAfterMacroLocal(t *testing.T) {
	source, position := parseBodyWithCursor(`module app;

enum ComponentType : int (typeid linked_type)
{
	TRANSFORM { TransformComponent::typeid },
}

struct Entity
{
	int id;
}

macro void Entity.add_component(&self, ComponentType $component_type)
{
	var $Type = $Typefrom($component_type.linked_type);
	component_type_id($compo|||)
}`)
	state := NewTestState()
	search := NewSearchWithoutLog()
	state.registerDoc("app.c3", source)

	completionList := filterOutKeywordSuggestions(search.BuildCompletionList(
		context.CursorContext{
			Position: position,
			DocURI:   "app.c3",
		},
		&state.state,
	))

	assertCompletionLabels(t, completionList, "$component_type")
	assertCompletionKind(t, completionList, "$component_type", protocol.CompletionItemKindVariable)
}

func TestBuildCompletionList_typedCompileTimeMacroArgumentInsideCallBeforeMacroControlFlow(t *testing.T) {
	source, position := parseBodyWithCursor(`module app;

enum ComponentType : int (bool initialized, typeid linked_type)
{
	TRANSFORM { false, TransformComponent::typeid },
}

struct Pool { int count; }
struct Entity { int id; }

macro void Entity.add_component(&self, ComponentType $component_type, args...)
{
	var $Type = $Typefrom($component_type.linked_type);
	component_type_id($compo|||)

	$if $component_type.initialized:
		$Type t;
		t.init(...args);
	$else
		$Type t = { ...args };
	$endif

	Pool{Type}* pool = self.parent.get_pool($component_type);
	pool.set(self.id, t);
}`)
	state := NewTestState()
	search := NewSearchWithoutLog()
	state.registerDoc("app.c3", source)

	completionList := filterOutKeywordSuggestions(search.BuildCompletionList(
		context.CursorContext{
			Position: position,
			DocURI:   "app.c3",
		},
		&state.state,
	))

	assertCompletionLabels(t, completionList, "$component_type")
	assertCompletionKind(t, completionList, "$component_type", protocol.CompletionItemKindVariable)
}

func TestBuildCompletionList_emptyPrefixInsideUnclosedMethodBodySuggestsParameters(t *testing.T) {
	t.Run("at end of file", func(t *testing.T) {
		completionList := filterOutKeywordSuggestions(CompleteAtCursor(`module app;
import std::collections::list;

struct Logger {
	List{String} messages;
}

fn void Logger.log(&self, String message, args...) {
	|||`))

		assertCompletionLabels(t, completionList, "self", "message", "args")
		assertCompletionKind(t, completionList, "self", protocol.CompletionItemKindVariable)
		assertCompletionKind(t, completionList, "message", protocol.CompletionItemKindVariable)
		assertCompletionKind(t, completionList, "args", protocol.CompletionItemKindVariable)
	})

	t.Run("before following declaration", func(t *testing.T) {
		completionList := filterOutKeywordSuggestions(CompleteAtCursor(`module app;
import std::collections::list;

struct Logger {
	List{String} messages;
}

fn void init_logger() {
}

fn void Logger.debug(&self, String message, args...) {
	|||

fn void Logger.log(&self, String message, args...) {
}`))

		assertCompletionLabels(t, completionList, "self", "message", "args")
		assertCompletionKind(t, completionList, "self", protocol.CompletionItemKindVariable)
		assertCompletionKind(t, completionList, "message", protocol.CompletionItemKindVariable)
		assertCompletionKind(t, completionList, "args", protocol.CompletionItemKindVariable)
	})
}

func TestBuildCompletionList_incompleteMethodDeclarationSuggestsTypes(t *testing.T) {
	preamble := `module app;

typedef String = inline char[];

struct Logger {
	String message;
}

fn void init_logger() {
}

`
	postamble := `

fn void Logger.log(&self, String message, args...) {
}`

	t.Run("method receiver type prefix", func(t *testing.T) {
		completionList := filterOutKeywordSuggestions(CompleteAtCursor(preamble + `fn void Log|||` + postamble))

		assertCompletionLabels(t, completionList, "Logger")
		assertCompletionKind(t, completionList, "Logger", protocol.CompletionItemKindStruct)
	})

	t.Run("empty parameter list", func(t *testing.T) {
		completionList := filterOutKeywordSuggestions(CompleteAtCursor(preamble + `fn void Logger.log(|||` + postamble))

		assertCompletionLabels(t, completionList, "Logger", "String")
		assertCompletionKind(t, completionList, "Logger", protocol.CompletionItemKindStruct)
	})

	t.Run("empty parameter after comma", func(t *testing.T) {
		completionList := filterOutKeywordSuggestions(CompleteAtCursor(preamble + `fn void Logger.log(&self, |||` + postamble))

		assertCompletionLabels(t, completionList, "Logger", "String")
		assertCompletionKind(t, completionList, "Logger", protocol.CompletionItemKindStruct)
	})
}

func TestBuildCompletionList_self_generic_field_dot_trigger_suggests_container_methods(t *testing.T) {
	state := NewTestState()
	search := NewSearchWithoutLog()

	appSource, position := parseBodyWithCursor(
		`module app;
		import std::collections::list;

		struct YearHarness
		{
			List{String} input_storage;
		}

		fn void YearHarness.init(&self, Allocator alloc, int year)
		{
			self.input_storage.|||
		}`,
	)
	state.registerDoc("app.c3", appSource)
	state.registerDoc(
		"list.c3",
		`module std::collections::list <Type>;

		struct List
		{
			Type *entries;
		}

		fn void List.init(&self, Allocator alloc, sz initial_capacity = 16) {}
		fn void List.free(&self) {}`,
	)

	completionList := filterOutKeywordSuggestions(search.BuildCompletionList(
		context.CursorContext{
			Position:          position,
			DocURI:            "app.c3",
			CompletionTrigger: ".",
		},
		&state.state,
	))
	labels := completionLabelsByKind(completionList)

	assert.Contains(t, labels, "List.init", "expected imported generic methods, got: %v", completionList)
	assert.Contains(t, labels, "List.free", "expected imported generic methods, got: %v", completionList)
	assert.NotContains(t, labels, "input_storage", "expected member completion without unrelated scope fallback, got: %v", completionList)
}

func TestBuildCompletionList_indexed_generic_field_dot_suggests_element_methods(t *testing.T) {
	state := NewTestState()
	search := NewSearchWithoutLog()
	_, position := registerIndexedSignatureFixture(&state, `module ge2d::ecs;
import std::collections::list;
import std::collections::bitset;
import std::core::mem;

const int MAX_COMPONENTS = 64;
alias Signature = bitset::BitSet{MAX_COMPONENTS};

struct Entity
{
	int id;
}

struct Registry
{
	List{Signature} entity_component_signatures;
}

macro void Registry.add_component(&self, Entity entity)
{
	self.entity_component_signatures[entity.id].|||
}`)

	completionList := filterOutKeywordSuggestions(search.BuildCompletionList(
		context.CursorContext{
			Position:          position,
			DocURI:            "registry.c3",
			CompletionTrigger: ".",
		},
		&state.state,
	))
	labels := completionLabelsByKind(completionList)

	assert.Contains(t, labels, "BitSet.set", "expected indexed Signature to expose BitSet.set, got: %v", completionList)
	assert.Contains(t, labels, "BitSet.get", "expected indexed Signature to expose BitSet.get, got: %v", completionList)
	assert.NotContains(t, labels, "set", "expected member completion without std::core::mem fallback, got: %v", completionList)
	assert.NotContains(t, labels, "Registry", "expected member completion without unrelated scope fallback, got: %v", completionList)
}

func TestBuildCompletionList_createPoolDescriptorMacroLocalAndMemberRecovery(t *testing.T) {
	complete := func(bodyLine string, trigger string) ([]protocol.CompletionItem, string, symbols.Position) {
		source, position := parseBodyWithCursor(`module ge2d::ecs;

struct Allocator {}
struct ComponentType {
	typeid backing_type;
	int ordinal;
}
struct PoolDescriptor {
	int id;
	any inner_pool;
	Allocator allocator;
}

macro PoolDescriptor create_pool_descriptor(ComponentType component, Allocator allocator) {
	var $Type = $Typefrom(component.backing_type);
	Pool{$Type}* pool = alloc::new(allocator, Pool{$Type});
	any any_pool = builtin::any_make(pool, component.backing_type);
	` + bodyLine + `
}

struct Pool<Type> {
	List{Type} data;
}

fn void Pool.init(&self, Allocator allocator, sz size = 100) {}
fn void Pool.free(&self) {}
`)
		state := NewTestState()
		search := NewSearchWithoutLog()
		state.registerDoc("pool.c3", source)

		return filterOutKeywordSuggestions(search.BuildCompletionList(
			context.CursorContext{
				Position:          position,
				DocURI:            "pool.c3",
				CompletionTrigger: trigger,
			},
			&state.state,
		)), source, position
	}

	t.Run("local pool prefix survives incomplete macro body", func(t *testing.T) {
		completionList, _, _ := complete("p|||", "")

		assertCompletionLabels(t, completionList, "pool")
		assertCompletionKind(t, completionList, "pool", protocol.CompletionItemKindVariable)
	})

	t.Run("bare pool dot shows fields and methods", func(t *testing.T) {
		completionList, _, _ := complete("pool.|||", ".")

		assertCompletionLabels(t, completionList, "data", "Pool.init", "Pool.free")
		assertCompletionLabelMissing(t, completionList, "Pool")
	})

	t.Run("typed pool dot prefix keeps receiver completions", func(t *testing.T) {
		completionList, _, _ := complete("pool.i|||", "")

		assertCompletionLabels(t, completionList, "Pool.init")
		assertCompletionLabelMissing(t, completionList, "Pool")
		assertCompletionLabelMissing(t, completionList, "pool")
	})

	t.Run("typed pool field prefix keeps field completions", func(t *testing.T) {
		completionList, _, _ := complete("pool.d|||", "")

		assertCompletionLabels(t, completionList, "data")
		assertCompletionLabelMissing(t, completionList, "Pool")
		assertCompletionLabelMissing(t, completionList, "pool")
	})

	t.Run("any_pool prefixes include explicit replacement metadata", func(t *testing.T) {
		for _, prefix := range []string{"a", "an", "any", "any_", "any_p"} {
			t.Run(prefix, func(t *testing.T) {
				completionList, source, position := complete(prefix+"|||", "")
				item := requireCompletionItem(t, completionList, "any_pool")

				require.NotNil(t, item.FilterText)
				assert.Equal(t, "any_pool", *item.FilterText)
				textEdit, ok := item.TextEdit.(protocol.TextEdit)
				require.True(t, ok, "expected a text edit for %q in %v", prefix, item)
				assert.Equal(t, "any_pool", textEdit.NewText)

				doc := document.NewDocument("pool.c3", source)
				prefixStart := position.IndexIn(source) - len(prefix)
				expectedRange := symbols.Range{
					Start: doc.SourceCode.OffsetToPosition(prefixStart),
					End:   position,
				}
				assert.Equal(t, expectedRange.ToLSP(), textEdit.Range)
			})
		}
	})

	t.Run("any built-in member completion exposes ptr and type", func(t *testing.T) {
		completionList, _, _ := complete("any_pool.|||", ".")

		assertCompletionLabels(t, completionList, "ptr", "type")
	})

	t.Run("any built-in member prefix filters members", func(t *testing.T) {
		completionList, _, _ := complete("any_pool.t|||", "")

		assertCompletionLabels(t, completionList, "type")
		assertCompletionLabelMissing(t, completionList, "ptr")
	})
}

func TestBuildCompletionList_createPoolDescriptorTypedMemberPrefixesBeforeFollowingStatements(t *testing.T) {
	complete := func(body string) []protocol.CompletionItem {
		source, position := parseBodyWithCursor(`module ge2d::ecs;

struct Allocator {}
struct ComponentType {
	typeid backing_type;
	int ordinal;
}
struct PoolDescriptor {
	int id;
	any inner_pool;
	Allocator allocator;
}

macro PoolDescriptor create_pool_descriptor(ComponentType component, Allocator allocator) {
	var $Type = $Typefrom(component.backing_type);
	Pool{$Type}* pool = alloc::new(allocator, Pool{$Type});
	` + body + `
}

struct Pool<Type> {
	List{Type} data;
}

fn void Pool.init(&self, Allocator allocator, sz size = 100) {}
fn void Pool.free(&self) {}
`)
		state := NewTestState()
		search := NewSearchWithoutLog()
		state.registerDoc("pool.c3", source)

		return filterOutKeywordSuggestions(search.BuildCompletionList(
			context.CursorContext{
				Position: position,
				DocURI:   "pool.c3",
			},
			&state.state,
		))
	}

	t.Run("pool method prefix before existing method call", func(t *testing.T) {
		completionList := complete(`pool.i|||
	pool.init(allocator);

	any any_pool = builtin::any_make(pool, component.backing_type);
	return { .id = component.ordinal, .inner_pool = any_pool, .allocator = allocator };`)

		assertCompletionLabels(t, completionList, "Pool.init")
		assertCompletionLabelMissing(t, completionList, "pool")
	})

	t.Run("any member prefix before return statement", func(t *testing.T) {
		completionList := complete(`pool.init(allocator);

	any any_pool = builtin::any_make(pool, component.backing_type);
	any_pool.t|||
	return { .id = component.ordinal, .inner_pool = any_pool, .allocator = allocator };`)

		assertCompletionLabels(t, completionList, "type")
		assertCompletionLabelMissing(t, completionList, "ptr")
		assertCompletionLabelMissing(t, completionList, "any_pool")
	})
}

func TestBuildCompletionList_macroReturnChainSuggestsPoolMembersAndMethods(t *testing.T) {
	complete := func(useLine string, trigger string) []protocol.CompletionItem {
		state := NewTestState()
		search := NewSearchWithoutLog()
		_, position := registerMacroReturnChainFixture(&state, macroReturnChainFixtureSource(useLine))

		return filterOutKeywordSuggestions(search.BuildCompletionList(
			context.CursorContext{
				Position:          position,
				DocURI:            "registry.c3",
				CompletionTrigger: trigger,
			},
			&state.state,
		))
	}

	t.Run("bare dot after untyped macro chain exposes pool surface", func(t *testing.T) {
		completionList := complete("return self.get_pool($component_type).|||;", ".")

		assertCompletionLabels(t, completionList, "data", "Pool.get_ref", "Pool.get", "Pool.set")
		assertCompletionLabelMissing(t, completionList, "Registry")
	})

	t.Run("typed prefix after untyped macro chain filters pool methods", func(t *testing.T) {
		completionList := complete("return self.get_pool($component_type).get|||;", "")

		assertCompletionLabels(t, completionList, "Pool.get_ref", "Pool.get")
		assertCompletionLabelMissing(t, completionList, "Pool.set")
		assertCompletionLabelMissing(t, completionList, "Registry")
	})
}

func TestBuildCompletionList_memberPrefixAtEndOfIncompleteStatements(t *testing.T) {
	complete := func(useLine string) []protocol.CompletionItem {
		state := NewTestState()
		search := NewSearchWithoutLog()
		source, position := parseBodyWithCursor(`module ge2d::ecs;
import std::collections::map;

struct SystemDescriptor
{
	int id;
}

struct Registry
{
	HashMap{typeid, SystemDescriptor} systems;
}

macro bool Registry.remove_system(&self, $SystemType)
{
` + useLine + `
	if (catch self.systems.get_ref())
	{
		return false;
	}
	return true;
}`)
		state.registerDoc("registry.c3", source)
		state.registerDoc("hashmap.c3", `module std::collections::map <Key, Value>;

struct HashMap
{
	int count;
}

fn Value? HashMap.get(&map, Key key) @operator([]) { return null; }
fn Value*? HashMap.get_ref(&map, Key key) @operator(&[]) { return null; }
fn bool HashMap.set(&map, Key key, Value value) @operator([]=) { return false; }
`)

		return filterOutKeywordSuggestions(search.BuildCompletionList(
			context.CursorContext{
				Position: position,
				DocURI:   "registry.c3",
			},
			&state.state,
		))
	}

	tests := []struct {
		name    string
		useLine string
	}{
		{
			name:    "local declaration assignment",
			useLine: "\tSystemDescriptor* descriptor = self.systems.g|||",
		},
		{
			name:    "plain assignment",
			useLine: "\tdescriptor = self.systems.g|||",
		},
		{
			name:    "return expression",
			useLine: "\treturn self.systems.g|||",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			completionList := complete(test.useLine)

			assertCompletionLabels(t, completionList, "HashMap.get", "HashMap.get_ref")
			assertCompletionLabelMissing(t, completionList, "HashMap.set")
			assertCompletionLabelMissing(t, completionList, "Registry")
		})
	}
}

func TestBuildCompletionList_macroReturnChainBareDotAcrossFiles(t *testing.T) {
	state := NewTestState()
	search := NewSearchWithoutLog()
	source, position := parseBodyWithCursor(`module ge2d::ecs;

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

macro Registry.get_pool(&self, ComponentType $component_type) {
	var $Type = $Typefrom($component_type.linked_type);
	const int COMPONENT_ID = $component_type.ordinal;
	PoolDescriptor* descriptor = &self.component_pools[COMPONENT_ID];

	return descriptor.get_pool($Type);
}

macro Registry.get_component(&self, ComponentType $component_type, Entity entity) {
	return self.get_pool($component_type).|||;
}
`)
	state.registerDoc("registry.c3", source)
	state.registerDoc("pool.c3", `module ge2d::ecs;

macro PoolDescriptor.get_pool(&self, $Type) {
	return (Pool{$Type}*)self.inner_pool;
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
`)

	completionList := filterOutKeywordSuggestions(search.BuildCompletionList(
		context.CursorContext{
			Position:          position,
			DocURI:            "registry.c3",
			CompletionTrigger: ".",
		},
		&state.state,
	))

	assertCompletionLabels(t, completionList, "data", "Pool.get", "Pool.get_ref")
}

func TestBuildCompletionList_optional_try_alias_completion_uses_unwrapped_type(t *testing.T) {
	completionList := filterOutKeywordSuggestions(CompleteAtCursor(`module app;

fn void test()
{
	int? optional_value = maybe();
	if (try unwrapped_value = optional_value)
	{
		unwrapped_va|||;
	}
}`))

	require.Len(t, completionList, 1)
	assert.Equal(t, "unwrapped_value", completionList[0].Label)
	assert.Equal(t, "int", *completionList[0].Detail)
}

func TestBuildCompletionList_optional_catch_alias_completion_uses_fault_type(t *testing.T) {
	completionList := filterOutKeywordSuggestions(CompleteAtCursor(`module app;

fn void test()
{
	int? optional_value = maybe();
	if (catch excuse = optional_value)
	{
		exc|||;
	}
}`))

	require.Len(t, completionList, 1)
	assert.Equal(t, "excuse", completionList[0].Label)
	assert.Equal(t, "fault", *completionList[0].Detail)
}

func TestBuildCompletionList_optional_catch_escape_unwrapped_receiver_suggests_members(t *testing.T) {
	state := NewTestState()
	search := NewSearchWithoutLog()

	appSource, position := parseBodyWithCursor(`module aoc;

import aoc::year_2026;

fn int main()
{
	YearHarness? year = year_2026::initialize_year();
	if (catch err = year)
	{
		return 1;
	}
	year.|||
}`)
	state.registerDoc("main.c3", appSource)
	state.registerDoc("harness.c3", `module aoc;

interface Printable {}

struct YearHarness (Printable)
{
	int year;
}

fn void YearHarness.deinit(&self) {}
`)
	state.registerDoc("days.c3", `module aoc::year_2026;

fn YearHarness? initialize_year()
{
	YearHarness harness;
	return harness;
}
`)

	completionList := filterOutKeywordSuggestions(search.BuildCompletionList(
		context.CursorContext{
			Position:          position,
			DocURI:            "main.c3",
			CompletionTrigger: ".",
		},
		&state.state,
	))

	assertCompletionLabels(t, completionList, "year")
	assertCompletionKind(t, completionList, "year", protocol.CompletionItemKindField)
	assertCompletionLabels(t, completionList, "YearHarness.deinit")
}

func TestBuildCompletionList_optionalPointerInlineCatchNestedMemberPrefix(t *testing.T) {
	state := NewTestState()
	search := NewSearchWithoutLog()
	_, position := registerRegistryOptionalDescriptorFixture(&state, "\tdescriptor.free(self.allocator, descriptor.|||)")

	completionList := filterOutKeywordSuggestions(search.BuildCompletionList(
		context.CursorContext{
			Position:          position,
			DocURI:            "registry.c3",
			CompletionTrigger: ".",
		},
		&state.state,
	))

	assertCompletionLabels(t, completionList, "internal", "SystemDescriptor.free")
	assertCompletionKind(t, completionList, "internal", protocol.CompletionItemKindField)
	assertCompletionKind(t, completionList, "SystemDescriptor.free", protocol.CompletionItemKindMethod)
}

func TestBuildCompletionList_eachParameterPrefixPrefersCurrentCallbackParameter(t *testing.T) {
	state := NewTestState()
	search := NewSearchWithoutLog()
	source, position := parseBodyWithCursor(`module ge2d::ecs;

struct SystemDescriptor
{
	void* internal;
}

struct PoolDescriptor
{
	void* inner_pool;
}

fn bool SystemDescriptor.initialized(&self) { return true; }
fn void SystemDescriptor.update(&self, void* internal) {}
fn bool PoolDescriptor.initialized(&self) { return true; }

struct Registry
{
	PoolDescriptor[MAX_COMPONENTS] component_pools;
	HashMap{typeid, SystemDescriptor} systems;
}

fn void Registry.update(&self)
{
	foreach (&descriptor : self.component_pools)
	{
		if (descriptor.initialized()) {}
	}

	self.systems.@each(; typeid id, SystemDescriptor descriptor)
	{
		descriptor.i|||
	};
}`)
	state.registerDoc("registry.c3", source)
	state.registerDoc("hashmap.c3", `module std::collections::map <Key, Value>;

struct HashMap
{
	int count;
}
`)

	completionList := filterOutKeywordSuggestions(search.BuildCompletionList(
		context.CursorContext{
			Position: position,
			DocURI:   "registry.c3",
		},
		&state.state,
	))

	assertCompletionLabels(t, completionList, "internal", "SystemDescriptor.initialized")
	assertCompletionLabelMissing(t, completionList, "inner_pool")
	assertCompletionLabelMissing(t, completionList, "PoolDescriptor.initialized")
}

func TestBuildCompletionList_eachCallbackParameterNameInsideCurrentMethod(t *testing.T) {
	state := NewTestState()
	search := NewSearchWithoutLog()
	_, position := registerRegistryEachDescriptorFixture(&state, "\t\tdesc|||")

	completionList := filterOutKeywordSuggestions(search.BuildCompletionList(
		context.CursorContext{
			Position: position,
			DocURI:   "registry.c3",
		},
		&state.state,
	))

	assertCompletionLabels(t, completionList, "descriptor")
}

func TestBuildCompletionList_eachCallbackParameterBareDotInsideCurrentMethod(t *testing.T) {
	state := NewTestState()
	search := NewSearchWithoutLog()
	_, position := registerRegistryEachDescriptorFixture(&state, "\t\tdescriptor.|||")

	completionList := filterOutKeywordSuggestions(search.BuildCompletionList(
		context.CursorContext{
			Position:          position,
			DocURI:            "registry.c3",
			CompletionTrigger: ".",
		},
		&state.state,
	))

	assertCompletionLabels(t, completionList, "internal", "SystemDescriptor.initialized", "SystemDescriptor.update")
	assertCompletionKind(t, completionList, "internal", protocol.CompletionItemKindField)
	assertCompletionKind(t, completionList, "SystemDescriptor.update", protocol.CompletionItemKindMethod)
	assertCompletionLabelMissing(t, completionList, "inner_pool")
	assertCompletionLabelMissing(t, completionList, "PoolDescriptor.initialized")
}

func TestBuildCompletionList_locals_and_generic_methods_inside_pool_block(t *testing.T) {
	state := NewTestState()
	search := NewSearchWithoutLog()

	state.registerDoc(
		"list.c3",
		`module std::collections::list <Type>;

		struct List
		{
			Type *entries;
		}

		fn List* List.tinit(&self, sz initial_capacity = 16) {}
		fn sz List.len(&self) {}`,
	)

	t.Run("local variable name", func(t *testing.T) {
		appSource, position := parseBodyWithCursor(
			`module app;
			import std::collections::list;

			struct Answers {}

			fn void render()
			{
				@pool()
				{
					List{Answers} answers;
					a|||
				};
			}`,
		)
		state.registerDoc("app.c3", appSource)

		completionList := filterOutKeywordSuggestions(search.BuildCompletionList(
			context.CursorContext{
				Position: position,
				DocURI:   "app.c3",
			},
			&state.state,
		))
		labels := completionLabelsByKind(completionList)

		assert.Contains(t, labels["answers"], protocol.CompletionItemKindVariable, "expected @pool local variable, got: %v", completionList)
	})

	t.Run("local variable methods", func(t *testing.T) {
		appSource, position := parseBodyWithCursor(
			`module app;
			import std::collections::list;

			struct Answers {}

			fn void render()
			{
				@pool()
				{
					List{Answers} answers;
					answers.|||
				};
			}`,
		)
		state.registerDoc("app.c3", appSource)

		completionList := filterOutKeywordSuggestions(search.BuildCompletionList(
			context.CursorContext{
				Position: position,
				DocURI:   "app.c3",
			},
			&state.state,
		))
		labels := completionLabelsByKind(completionList)

		assert.Contains(t, labels, "List.tinit", "expected @pool List methods, got: %v", completionList)
		assert.Contains(t, labels, "List.len", "expected @pool List methods, got: %v", completionList)
	})
}

func TestBuildCompletionList_local_variable_inside_incomplete_function_call_argument(t *testing.T) {
	cases := []struct {
		name string
		call string
	}{
		{
			name: "closed call",
			call: "defer catch sdl::destroyWindow(windo|||)",
		},
		{
			name: "missing closing parenthesis",
			call: "defer catch sdl::destroyWindow(windo|||",
		},
	}

	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			state := NewTestState()
			search := NewSearchWithoutLog()

			state.registerDoc("sdl.c3i", `module sdl;

typedef Window = void;
typedef Renderer = void;

const uint INIT_EVERYTHING = 0;
const int WINDOWPOS_CENTERED_MASK = 0;

fn int init(uint flags) {}
fn void quit() {}
fn Window* createWindow(ZString title, int x, int y, int w, int h, uint flags) {}
fn Renderer* createRenderer(Window* window, int index, uint flags) {}
fn ZString getError() {}
fn void destroyWindow(Window* window) {}
fn void warpMouseInWindow(Window* window, int x, int y) {}`)

			appSource, position := parseBodyWithCursor(`module ge2d;
import sdl;
import std::io;

faultdef SDL_INIT_FAILED;
faultdef SDL_WINDOW_CREATION_FAILED;
faultdef SDL_RENDERER_CREATION_FAILED;

fn void? init()
{
	if (sdl::init(sdl::INIT_EVERYTHING) != 0) {
		io::eprintn("Failed to initialize SDL");
		return SDL_INIT_FAILED~;
	}
	defer catch sdl::quit();

	Window* window = sdl::createWindow(
		"2d Game Engine",
		sdl::WINDOWPOS_CENTERED_MASK,
		sdl::WINDOWPOS_CENTERED_MASK,
		800,
		600,
		0
	);
	if (!window) {
		io::eprintf("Failed to create window: %s", sdl::getError());
		return SDL_WINDOW_CREATION_FAILED~;
	}

	` + tt.call + `

	Renderer* renderer = sdl::createRenderer(window, -1, 0);
	if (!renderer) {
		io::eprintf("Failed to create renderer: %s", sdl::getError());
		return SDL_RENDERER_CREATION_FAILED~;
	}
}`)
			state.registerDoc("game.c3", appSource)

			completionList := filterOutKeywordSuggestions(search.BuildCompletionList(
				context.CursorContext{
					Position: position,
					DocURI:   "game.c3",
				},
				&state.state,
			))
			labels := completionLabelsByKind(completionList)

			assert.Contains(t, labels["window"], protocol.CompletionItemKindVariable, "expected local window variable in %s completion, got: %v", tt.name, completionList)
		})
	}
}

func TestBuildCompletionList_local_variable_prefix_inside_incomplete_statement(t *testing.T) {
	state := NewTestState()
	search := NewSearchWithoutLog()

	appSource, position := parseBodyWithCursor(`module parser;

struct AliasDecl
{
	int name;
}

<*
 alias_decl ::= 'alias' alias_name generic_decl? attributes? '=' alias_source ';'
 Alias names are classified by lexer token kind and require the target path's
 final token kind to match.
*>
fn void parse_alias_decl()
{
	AliasDecl* alias_decl;

	do CHECK_NAME:
	{
		Token t = @expect_some_else(ctx, { TYPE_IDENT, IDENT, CONST_IDENT, AT_IDENT } ; err)
		{
			ctx.error("Expected alias name identifier");
			alias_decl.name = 0;
			break CHECK_NAME;
		}!;

		alias_|||
		alias_decl.name = 1;
	};
}`)
	state.registerDoc("decl.c3", appSource)

	completionList := filterOutKeywordSuggestions(search.BuildCompletionList(
		context.CursorContext{
			Position: position,
			DocURI:   "decl.c3",
		},
		&state.state,
	))
	labels := completionLabelsByKind(completionList)

	assert.Contains(t, labels["alias_decl"], protocol.CompletionItemKindVariable, "expected local alias_decl for incomplete bare prefix, got: %v", completionList)
}

func TestBuildCompletionList_stdlib_generic_struct_field_methods_from_cache(t *testing.T) {
	version := strings.NewReplacer("/", "_", " ", "_").Replace(t.Name())
	cacheFile, err := stdlib.GetStdlibCacheFile(version)
	require.NoError(t, err)
	require.NoError(t, os.RemoveAll(cacheFile))
	t.Cleanup(func() { _ = os.Remove(cacheFile) })

	libRoot := t.TempDir()
	listDir := filepath.Join(libRoot, "std", "collections", "list")
	require.NoError(t, os.MkdirAll(listDir, 0755))
	require.NoError(t, os.WriteFile(
		filepath.Join(listDir, "list.c3"),
		[]byte(`module std::collections::list <Type>;

		struct List
		{
			Type *entries;
		}

		fn void List.push(&self, Type element) {}
		fn sz List.len(&self) {}`),
		0644,
	))

	assertListMethodCompletions := func(t *testing.T) {
		t.Helper()

		state := NewTestState()
		state.state.SetLanguageVersion(version, libRoot)
		search := NewSearchWithoutLog()

		appSource, position := parseBodyWithCursor(
			`module app;
			import std::collections::list;

			struct Sphere {}
			struct HittableList
			{
				List{Sphere} items;
			}

			fn void HittableList.add(&self)
			{
				self.items.|||
			}`,
		)
		state.registerDoc("app.c3", appSource)

		completionList := filterOutKeywordSuggestions(search.BuildCompletionList(
			context.CursorContext{
				Position: position,
				DocURI:   "app.c3",
			},
			&state.state,
		))
		labels := completionLabelsByKind(completionList)

		assert.Contains(t, labels, "List.push", "expected stdlib List methods, got: %v", completionList)
		assert.Contains(t, labels, "List.len", "expected stdlib List methods, got: %v", completionList)
	}

	t.Run("source build", assertListMethodCompletions)
	t.Run("cache load", assertListMethodCompletions)
}

func TestBuildCompletionList_stdlib_builtinReceiverMethodsFromDeclarationSurface(t *testing.T) {
	version := strings.NewReplacer("/", "_", " ", "_").Replace(t.Name())
	cacheFile, err := stdlib.GetStdlibCacheFile(version)
	require.NoError(t, err)
	require.NoError(t, os.RemoveAll(cacheFile))
	t.Cleanup(func() { _ = os.Remove(cacheFile) })
	libRoot := writeBuiltinReceiverStdlibFixture(t)

	assertBuiltinMethodCompletions := func(t *testing.T) {
		t.Helper()

		state := NewTestState()
		state.state.SetLanguageVersion(version, libRoot)
		search := NewSearchWithoutLog()

		source, position := parseBodyWithCursor(`module app;
import std::core::string;

fn void test(String message, DString d)
{
	message.|||
}`)
		state.registerDoc("app.c3", source)

		completionList := filterOutKeywordSuggestions(search.BuildCompletionList(
			context.CursorContext{
				Position:          position,
				DocURI:            "app.c3",
				CompletionTrigger: ".",
			},
			&state.state,
		))
		labels := completionLabelsByKind(completionList)

		assert.Contains(t, labels, "String.starts_with", "expected full String methods, got: %v", completionList)
		assert.Contains(t, labels, "String.split", "expected full String methods, got: %v", completionList)
		assert.Contains(t, labels, "String.to_int", "expected full String methods, got: %v", completionList)
		assert.Contains(t, labels, "String.escape", "expected existing sibling-file String methods, got: %v", completionList)

		source, position = parseBodyWithCursor(`module app;
import std::core::string;

fn void test(String message, DString d)
{
	d.|||
}`)
		state.registerDoc("app.c3", source)

		completionList = filterOutKeywordSuggestions(search.BuildCompletionList(
			context.CursorContext{
				Position:          position,
				DocURI:            "app.c3",
				CompletionTrigger: ".",
			},
			&state.state,
		))
		labels = completionLabelsByKind(completionList)

		assert.Contains(t, labels, "DString.concat", "expected full DString methods, got: %v", completionList)
		assert.Contains(t, labels, "DString.append", "expected full DString methods, got: %v", completionList)
		assert.Contains(t, labels, "DString.reserve", "expected full DString methods, got: %v", completionList)

		source, position = parseBodyWithCursor(`module app;
import std::core::string;

fn void test(String message, DString d)
{
	d.a|||
}`)
		state.registerDoc("app.c3", source)

		completionList = filterOutKeywordSuggestions(search.BuildCompletionList(
			context.CursorContext{
				Position: position,
				DocURI:   "app.c3",
			},
			&state.state,
		))
		labels = completionLabelsByKind(completionList)

		assert.Contains(t, labels, "DString.append", "expected typed-prefix DString methods, got: %v", completionList)
		assert.NotContains(t, labels, "DString.reserve", "expected typed-prefix DString completion to filter by method name, got: %v", completionList)
	}

	t.Run("source build", assertBuiltinMethodCompletions)
	t.Run("cache load", assertBuiltinMethodCompletions)
}

// writeBuiltinReceiverStdlibFixture writes the minimal stdlib tree needed to
// prove receiver-bound built-in string methods are available from both source
// indexing and stdlib cache loading.
func writeBuiltinReceiverStdlibFixture(t *testing.T) string {
	t.Helper()

	libRoot := t.TempDir()
	stringDir := filepath.Join(libRoot, "std", "core", "string")
	require.NoError(t, os.MkdirAll(stringDir, 0755))
	require.NoError(t, os.WriteFile(
		filepath.Join(stringDir, "string.c3"),
		[]byte(`module std::core::string;

struct String {}
struct DString {}

fn bool String.starts_with(&self, String prefix) { return true; }
fn String[] String.split(&self, String delimiter) { return {}; }
fn int String.to_int(&self) { return 0; }
fn String String.escape(&self) { return self; }

fn DString DString.concat(&self, DString other) { return self; }
fn void DString.append(&self, String suffix) {}
fn void DString.reserve(&self, sz capacity) {}
`),
		0644,
	))

	return libRoot
}

func TestBuildCompletionList_cross_module_functions_with_module_path(t *testing.T) {
	// Typing "math::" in a module that imports math (which has only functions).
	state := NewTestState()
	state.registerDoc(
		"math.c3",
		`module math;

		alias Type = char;

		fn Type min(Type a, Type b) {
			return a < b ? a : b;
		}

		fn Type max(Type a, Type b) {
			return a > b ? a : b;
		}`)

	state.registerDoc(
		"app.c3",
		`module app;
		import math;

		fn void test() {
			math::
		}`)

	search := NewSearchWithoutLog()
	completionList := search.BuildCompletionList(
		context.CursorContext{
			Position: buildPosition(5, 9),
			DocURI:   "app.c3",
		},
		&state.state)

	completionList = filterOutKeywordSuggestions(completionList)

	foundMin := false
	foundMax := false
	foundType := false
	for _, item := range completionList {
		if item.Label == "min" {
			foundMin = true
		}
		if item.Label == "max" {
			foundMax = true
		}
		if item.Label == "Type" {
			foundType = true
		}
	}
	assert.True(t, foundMin, "Expected 'min' in completion list, got: %v", completionList)
	assert.True(t, foundMax, "Expected 'max' in completion list, got: %v", completionList)
	assert.True(t, foundType, "Expected 'Type' in completion list, got: %v", completionList)
}

func TestBuildCompletionList_luaBindingFunctionAfterNestedUnion(t *testing.T) {
	state := NewTestState()
	state.registerDoc(
		"lua.c3i",
		`module lua;

alias Alloc = fn void*(void* ud, void* ptr, usz osize, usz nsize);
typedef State = void;
alias CFunction = fn int(State* state);
const OK = 0;

struct MaxAlign
{
	double u;
}

struct Buffer
{
	char* b;
	union init
	{
		MaxAlign align;
		char[1024] buffer;
	}
}

extern fn State* newstate(Alloc f, void* ud, uint seed) @cname("lua_newstate");`)

	source, position := parseBodyWithCursor(`module app;
import lua;

fn void test() {
	lua::new|||
}`)
	state.registerDoc("app.c3", source)

	search := NewSearchWithoutLog()
	completionList := filterOutKeywordSuggestions(search.BuildCompletionList(
		context.CursorContext{
			Position: position,
			DocURI:   "app.c3",
		},
		&state.state))

	assertCompletionKind(t, completionList, "newstate", protocol.CompletionItemKindFunction)
}

func TestBuildCompletionList_luaBindingFunctionAfterDebugStruct(t *testing.T) {
	state := NewTestState()
	state.registerDoc(
		"lua.c3i",
		`module lua;

typedef State = void;
typedef CallInfo = void;
alias Number = double;
alias Integer = CLongLong;
alias Unsigned = CULongLong;
alias KContext = iptr;
alias CFunction = fn int(State* state);
alias Alloc = fn void*(void* ud, void* ptr, usz osize, usz nsize);
const IDSIZE = 60;
const OK = 0;

struct Reg
{
	ZString name;
	CFunction func;
}

struct MaxAlign
{
	Number n;
	double u;
	void* s;
	Integer i;
	CLong l;
}

struct Buffer
{
	char* b;
	usz size;
	usz n;
	State* state;
	union init
	{
		MaxAlign align;
		char[1024] buffer;
	}
}

struct Stream
{
	void* f;
	CFunction closef;
}

struct Debug
{
	int event;
	ZString name;
	ZString namewhat;
	ZString what;
	ZString source;
	usz srclen;
	int currentline;
	int linedefined;
	int lastlinedefined;
	char nups;
	char nparams;
	char isvararg;
	char extraargs;
	char istailcall;
	int ftransfer;
	int ntransfer;
	char[IDSIZE] short_src;
	CallInfo* i_ci;
}

extern ZString ident @cname("lua_ident");
extern fn State* newstate(Alloc f, void* ud, uint seed) @cname("lua_newstate");
extern fn void close(State* state) @cname("lua_close");`)

	source, position := parseBodyWithCursor(`module app;
import lua;

fn void test() {
	lua::new|||
}`)
	state.registerDoc("app.c3", source)

	search := NewSearchWithoutLog()
	completionList := filterOutKeywordSuggestions(search.BuildCompletionList(
		context.CursorContext{
			Position: position,
			DocURI:   "app.c3",
		},
		&state.state))

	assertCompletionKind(t, completionList, "newstate", protocol.CompletionItemKindFunction)

	source, position = parseBodyWithCursor(`module app;
import lua;

fn void test() {
	lua::clo|||
}`)
	state.registerDoc("app.c3", source)

	completionList = filterOutKeywordSuggestions(search.BuildCompletionList(
		context.CursorContext{
			Position: position,
			DocURI:   "app.c3",
		},
		&state.state))

	assertCompletionKind(t, completionList, "close", protocol.CompletionItemKindFunction)
}

// buildSDLModulePathCompletionFixture registers an SDL-shaped module graph
// where a module has both direct declarations and child modules. This mirrors
// the dogfooding case that regressed: explicit `sdl3::` completion must show
// exact-module members such as `quit` and `Event` without losing child module
// suggestions such as `sdl3::event_type`.
func buildSDLModulePathCompletionFixture(t *testing.T, appBody string) ([]protocol.CompletionItem, map[string][]protocol.CompletionItemKind) {
	t.Helper()

	state := NewTestState()
	search := NewSearchWithoutLog()

	state.registerDoc(
		"sdl3.c3",
		`module sdl3;

		struct Event {}
		fn void quit() {}
		fn void poll_event(Event* event) {}`,
	)
	state.registerDoc(
		"event_type.c3",
		`module sdl3::event_type;

		enum EventType : int {
			QUIT,
		}`,
	)
	state.registerDoc(
		"window_flags.c3",
		`module sdl3::window_flags;

		bitstruct WindowFlags : ulong {
			bool borderless : 4;
		}`,
	)

	cursorlessBody, position := parseBodyWithCursor(appBody)
	state.registerDoc("app.c3", cursorlessBody)

	completionList := filterOutKeywordSuggestions(search.BuildCompletionList(
		context.CursorContext{
			Position: position,
			DocURI:   "app.c3",
		},
		&state.state,
	))

	return completionList, completionLabelsByKind(completionList)
}

func TestBuildCompletionList_module_path_includes_exact_members_and_child_modules(t *testing.T) {
	completionList, labels := buildSDLModulePathCompletionFixture(t, `module app;
	import sdl3;

	fn void main() {
		sdl3::|||
	}`)

	assert.Contains(t, labels, "quit", "expected exact module function, got: %v", completionList)
	assert.Contains(t, labels["quit"], protocol.CompletionItemKindFunction)
	assert.Contains(t, labels, "Event", "expected exact module struct, got: %v", completionList)
	assert.Contains(t, labels["Event"], protocol.CompletionItemKindStruct)
	assert.Contains(t, labels, "sdl3::event_type", "expected child module, got: %v", completionList)
	assert.Contains(t, labels["sdl3::event_type"], protocol.CompletionItemKindModule)
	assert.Contains(t, labels, "sdl3::window_flags", "expected child module, got: %v", completionList)
	assert.Contains(t, labels["sdl3::window_flags"], protocol.CompletionItemKindModule)
}

func TestBuildCompletionList_deduplicates_imported_parent_module_completion(t *testing.T) {
	state := NewTestState()
	search := NewSearchWithoutLog()

	state.registerDoc(
		"sdl3.c3i",
		`module sdl3;

		def Window = void;`,
	)
	state.registerDoc(
		"core.c3",
		`module sdl3;

		fn void quit() {}`,
	)
	state.registerDoc(
		"color.c3",
		`module sdl3;

		struct Color {}`,
	)
	state.registerDoc(
		"event.c3",
		`module sdl3::event;

		struct Event {}`,
	)
	state.registerDoc(
		"window_flags.c3",
		`module sdl3::window_flags;

		bitstruct WindowFlags : ulong {
			bool borderless : 4;
		}`,
	)

	cursorlessBody, position := parseBodyWithCursor(`module app;
	import sdl3;
	import sdl3::event;
	import sdl3::window_flags;

	fn void main() {
		sdl3|||
	}`)
	state.registerDoc("app.c3", cursorlessBody)

	completionList := filterOutKeywordSuggestions(search.BuildCompletionList(
		context.CursorContext{
			Position: position,
			DocURI:   "app.c3",
		},
		&state.state,
	))
	labels := completionLabelsByKind(completionList)

	assert.Equal(t, []protocol.CompletionItemKind{protocol.CompletionItemKindModule}, labels["sdl3"], "expected one parent module completion, got: %v", completionList)
	assert.Contains(t, labels, "sdl3::event", "expected child module completion, got: %v", completionList)
	assert.Contains(t, labels, "sdl3::window_flags", "expected child module completion, got: %v", completionList)
}

func TestBuildCompletionList_selfImportedCurrentModuleSurfaceDeduplicatesSymbols(t *testing.T) {
	state := NewTestState()
	search := NewSearchWithoutLog()

	state.registerDoc("raw_stub.c3", `module sdl3::display::raw;

alias DisplayID = uint;
typedef DisplayModeData = void;

struct DisplayMode
{
	DisplayID id;
}`)

	cursorlessBody, position := parseBodyWithCursor(`module sdl3::display::raw;

import pixel_format;
import sdl3::display::raw @public;

alias DisplayID = uint;
typedef DisplayModeData = void;

struct DisplayMode
{
	DisplayID id;
	PixelFormat format;
	int w;
	int h;
	float pixel_density;
	float refresh_rate;
	int refresh_rate_numerator;
	int refresh_rate_denominator;

	DisplayModeData* internal @private;
}

fn Dis|||`)
	state.registerDoc("raw.c3", cursorlessBody)

	completionList := filterOutKeywordSuggestions(search.BuildCompletionList(
		context.CursorContext{
			Position: position,
			DocURI:   "raw.c3",
		},
		&state.state,
	))
	labels := completionLabelsByKind(completionList)

	assert.Equal(t, []protocol.CompletionItemKind{protocol.CompletionItemKindTypeParameter}, labels["DisplayID"], "expected one DisplayID completion, got: %v", completionList)
	assert.Equal(t, []protocol.CompletionItemKind{protocol.CompletionItemKindStruct}, labels["DisplayMode"], "expected one DisplayMode completion, got: %v", completionList)
	assert.Equal(t, []protocol.CompletionItemKind{protocol.CompletionItemKindTypeParameter}, labels["DisplayModeData"], "expected one DisplayModeData completion, got: %v", completionList)
}

func TestBuildCompletionList_module_path_prefix_filters_exact_members(t *testing.T) {
	completionList, labels := buildSDLModulePathCompletionFixture(t, `module app;
	import sdl3;

	fn void main() {
		sdl3::q|||
	}`)

	assert.Contains(t, labels, "quit", "expected exact module function, got: %v", completionList)
	assert.Contains(t, labels["quit"], protocol.CompletionItemKindFunction)
	assert.NotContains(t, labels, "sdl3::event_type")
}

func TestBuildCompletionList_module_path_excludes_receiver_methods(t *testing.T) {
	state := NewTestState()
	search := NewSearchWithoutLog()

	state.registerDoc(
		"io.c3",
		`module std::io;

		struct BitReader {}

		fn void printn() {}
		fn void BitReader.clear(BitReader* self) {}
		fn void BitReader.read_bits(BitReader* self) {}`,
	)

	cursorlessBody, position := parseBodyWithCursor(`module app;
	import std::io;

	fn void main() {
		io::|||
	}`)
	state.registerDoc("app.c3", cursorlessBody)

	completionList := filterOutKeywordSuggestions(search.BuildCompletionList(
		context.CursorContext{
			Position: position,
			DocURI:   "app.c3",
		},
		&state.state,
	))
	labels := completionLabelsByKind(completionList)

	assert.Contains(t, labels, "BitReader", "expected exact module type, got: %v", completionList)
	assert.Contains(t, labels, "printn", "expected exact module function, got: %v", completionList)
	assert.NotContains(t, labels, "BitReader.clear")
	assert.NotContains(t, labels, "BitReader.read_bits")
}

func TestBuildCompletionList_scope_excludes_receiver_methods(t *testing.T) {
	state := NewTestState()
	search := NewSearchWithoutLog()

	cursorlessBody, position := parseBodyWithCursor(`module app;

	struct BitReader {}

	fn void BitReader.clear(BitReader* self) {}
	fn void BitReader.read_bits(BitReader* self) {}

	fn void main() {
		Bit|||
	}`)
	state.registerDoc("app.c3", cursorlessBody)

	completionList := filterOutKeywordSuggestions(search.BuildCompletionList(
		context.CursorContext{
			Position: position,
			DocURI:   "app.c3",
		},
		&state.state,
	))
	labels := completionLabelsByKind(completionList)

	assert.Contains(t, labels, "BitReader", "expected type completion, got: %v", completionList)
	assert.NotContains(t, labels, "BitReader.clear")
	assert.NotContains(t, labels, "BitReader.read_bits")
}

func TestBuildCompletionList_type_access_excludes_receiver_methods(t *testing.T) {
	state := NewTestState()
	search := NewSearchWithoutLog()

	cursorlessBody, position := parseBodyWithCursor(`module app;

	struct BitReader
	{
		int cursor;
	}

	fn void BitReader.clear(BitReader* self) {}

	fn void main() {
		BitReader.|||
	}`)
	state.registerDoc("app.c3", cursorlessBody)

	completionList := filterOutKeywordSuggestions(search.BuildCompletionList(
		context.CursorContext{
			Position:          position,
			DocURI:            "app.c3",
			CompletionTrigger: ".",
		},
		&state.state,
	))
	labels := completionLabelsByKind(completionList)

	assert.Contains(t, labels, "cursor", "existing type-member completions should remain, got: %v", completionList)
	assert.NotContains(t, labels, "BitReader.clear")
}

func TestBuildCompletionList_module_path_uppercase_prefix_keeps_exact_struct(t *testing.T) {
	completionList, labels := buildSDLModulePathCompletionFixture(t, `module app;
	import sdl3;

	fn void main() {
		sdl3::E|||
	}`)

	assert.Contains(t, labels, "Event", "expected exact module struct, got: %v", completionList)
	assert.Contains(t, labels["Event"], protocol.CompletionItemKindStruct)
	assert.NotContains(t, labels, "sdl3::event_type")
}

func TestBuildCompletionList_nested_module_path_uses_last_separator(t *testing.T) {
	state := NewTestState()
	search := NewSearchWithoutLog()

	state.registerDoc(
		"std.c3",
		`module std;

		fn void wrong_parent_function() {}`,
	)
	state.registerDoc(
		"io.c3",
		`module std::io;

		fn void eprintfn(String format, args...) {}
		struct OutStream {}`,
	)

	cursorlessBody, position := parseBodyWithCursor(`module app;
	import std::io;

	fn void main() {
		std::io::epr|||
	}`)
	state.registerDoc("app.c3", cursorlessBody)

	completionList := filterOutKeywordSuggestions(search.BuildCompletionList(
		context.CursorContext{
			Position: position,
			DocURI:   "app.c3",
		},
		&state.state,
	))
	labels := completionLabelsByKind(completionList)

	assert.Contains(t, labels, "eprintfn", "expected nested module member, got: %v", completionList)
	assert.Contains(t, labels["eprintfn"], protocol.CompletionItemKindFunction)
	assert.NotContains(t, labels, "wrong_parent_function")
}

func TestBuildCompletionList_import_suffix_requires_module_boundary(t *testing.T) {
	state := NewTestState()
	search := NewSearchWithoutLog()

	state.registerDoc(
		"sdl3.c3",
		`module foo::sdl3;

		fn void quit() {}`,
	)
	state.registerDoc(
		"mysdl3.c3",
		`module mysdl3;

		fn void wrong_suffix_match() {}`,
	)

	cursorlessBody, position := parseBodyWithCursor(`module app;
	import foo::sdl3;
	import mysdl3;

	fn void main() {
		sdl3::w|||
	}`)
	state.registerDoc("app.c3", cursorlessBody)

	completionList := filterOutKeywordSuggestions(search.BuildCompletionList(
		context.CursorContext{
			Position: position,
			DocURI:   "app.c3",
		},
		&state.state,
	))
	labels := completionLabelsByKind(completionList)

	assert.NotContains(t, labels, "wrong_suffix_match")
}

func TestBuildCompletionList_namespace_only_parent_keeps_child_modules_only(t *testing.T) {
	state := NewTestState()
	search := NewSearchWithoutLog()

	state.registerDoc(
		"list.c3",
		`module std::collections::list;

		struct List {}`,
	)
	state.registerDoc(
		"map.c3",
		`module std::collections::map;

		struct Map {}`,
	)

	cursorlessBody, position := parseBodyWithCursor(`module app;
	import std::collections::list;

	fn void main() {
		std::collections::|||
	}`)
	state.registerDoc("app.c3", cursorlessBody)

	completionList := filterOutKeywordSuggestions(search.BuildCompletionList(
		context.CursorContext{
			Position: position,
			DocURI:   "app.c3",
		},
		&state.state,
	))
	labels := completionLabelsByKind(completionList)

	assert.Contains(t, labels, "std::collections::list", "expected child module, got: %v", completionList)
	assert.Contains(t, labels["std::collections::list"], protocol.CompletionItemKindModule)
	assert.Contains(t, labels, "std::collections::map", "expected child module, got: %v", completionList)
	assert.Contains(t, labels["std::collections::map"], protocol.CompletionItemKindModule)
	assert.NotContains(t, labels, "List")
	assert.NotContains(t, labels, "Map")
}

func TestBuildCompletionList_module_path_excludes_current_scope_symbols(t *testing.T) {
	state := NewTestState()
	search := NewSearchWithoutLog()

	state.registerDoc(
		"sdl3.c3",
		`module hello_world::sdl3;

		fn void args() {}
		fn void render_present() {}
		fn void init() {}`,
	)

	cursorlessBody, position := parseBodyWithCursor(
		`module hello_world;
		import hello_world::sdl3;

		int args;
		int window;

		fn void show_window() {}

		fn void main(String[] args) {
			int local_args;
			sdl3::ar|||
		}`,
	)
	state.registerDoc("app.c3", cursorlessBody)

	completionList := search.BuildCompletionList(
		context.CursorContext{
			Position: position,
			DocURI:   "app.c3",
		},
		&state.state,
	)
	completionList = filterOutKeywordSuggestions(completionList)
	labels := completionLabelsByKind(completionList)

	assert.Equal(t, []protocol.CompletionItemKind{protocol.CompletionItemKindFunction}, labels["args"])
	assert.NotContains(t, labels, "local_args")
	assert.NotContains(t, labels, "window")
	assert.NotContains(t, labels, "show_window")
}

func TestBuildCompletionList_suggests_current_submodule_by_relative_name(t *testing.T) {
	state := NewTestState()
	search := NewSearchWithoutLog()

	state.registerDoc(
		"sdl3.c3",
		`module hello_world::sdl3;

		fn void init() {}`,
	)

	cursorlessBody, position := parseBodyWithCursor(
		`module hello_world;

		fn void main() {
			sdl|||
		}`,
	)
	state.registerDoc("app.c3", cursorlessBody)

	completionList := filterOutKeywordSuggestions(search.BuildCompletionList(
		context.CursorContext{
			Position: position,
			DocURI:   "app.c3",
		},
		&state.state,
	))

	var submoduleCompletion option.Option[protocol.CompletionItem]
	for _, item := range completionList {
		if item.Label == "sdl3" {
			submoduleCompletion = option.Some(item)
			break
		}
	}

	require.True(t, submoduleCompletion.IsSome(), "expected sdl3 module completion, got: %v", completionList)
	assert.Equal(t, protocol.CompletionItemKindModule, *submoduleCompletion.Get().Kind)
	textEdit := submoduleCompletion.Get().TextEdit.(protocol.TextEdit)
	assert.Equal(t, "sdl3", textEdit.NewText)
}

func TestBuildCompletionList_importContextSuggestsOnlyModulesIncludingUnimportedPackages(t *testing.T) {
	state := NewTestState()
	search := NewSearchWithoutLog()

	state.registerDoc(
		"imgui.c3",
		`module ig;

		fn void begin() {}`,
	)
	state.registerDoc(
		"implot.c3",
		`module ipl;

		fn void plot_line() {}`,
	)
	state.registerDoc(
		"filedialog.c3",
		`module igfd;

		fn void open_dialog() {}`,
	)

	cursorlessBody, position := parseBodyWithCursor(`module app;

fn bool is_gif(String path) { return false; }

import ig|||
`)
	state.registerDoc("app.c3", cursorlessBody)

	completionList := filterOutKeywordSuggestions(search.BuildCompletionList(
		context.CursorContext{
			Position: position,
			DocURI:   "app.c3",
		},
		&state.state,
	))
	labels := completionLabelsByKind(completionList)

	assert.Contains(t, labels, "ig", "expected imgui module completion, got: %v", completionList)
	assert.Contains(t, labels["ig"], protocol.CompletionItemKindModule)
	assert.Contains(t, labels, "igfd", "expected imgui file dialog module completion, got: %v", completionList)
	assert.Contains(t, labels["igfd"], protocol.CompletionItemKindModule)
	assert.NotContains(t, labels, "is_gif", "import completions should not include functions")
	for _, item := range completionList {
		require.NotNil(t, item.Kind)
		assert.Equal(t, protocol.CompletionItemKindModule, *item.Kind, "import completion %q was not a module", item.Label)
	}
}

func TestBuildCompletionList_importContextReplacesExistingTargetToken(t *testing.T) {
	state := NewTestState()
	search := NewSearchWithoutLog()

	state.registerDoc("sdl.c3", "module sdl;\n")

	cursorlessBody, position := parseBodyWithCursor(`module app;

import s|||dl;
`)
	state.registerDoc("app.c3", cursorlessBody)

	completionList := filterOutKeywordSuggestions(search.BuildCompletionList(
		context.CursorContext{
			Position: position,
			DocURI:   "app.c3",
		},
		&state.state,
	))

	var sdlCompletion option.Option[protocol.CompletionItem]
	for _, item := range completionList {
		if item.Label == "sdl" {
			sdlCompletion = option.Some(item)
			break
		}
	}

	require.True(t, sdlCompletion.IsSome(), "expected sdl import completion, got: %v", completionList)
	textEdit := sdlCompletion.Get().TextEdit.(protocol.TextEdit)
	assert.Equal(t, "sdl", textEdit.NewText)
	assert.Equal(t, protocol_utils.NewLSPRange(2, 7, 2, 10), textEdit.Range)
}

func TestBuildCompletionList_importContextNestedPathSuggestsNextSegment(t *testing.T) {
	state := NewTestState()
	search := NewSearchWithoutLog()

	state.registerDoc("io.c3", "module std::io;\n")
	state.registerDoc("math.c3", "module std::math;\n")

	cursorlessBody, position := parseBodyWithCursor(`module app;

import std::|||io;
`)
	state.registerDoc("app.c3", cursorlessBody)

	completionList := filterOutKeywordSuggestions(search.BuildCompletionList(
		context.CursorContext{
			Position: position,
			DocURI:   "app.c3",
		},
		&state.state,
	))

	labels := completionLabelsByKind(completionList)
	assert.Contains(t, labels, "io", "expected std:: child segment completion, got: %v", completionList)
	assert.Contains(t, labels, "math", "expected std:: child segment completion, got: %v", completionList)
	assert.NotContains(t, labels, "std::io", "nested import completion should present the next path segment")

	var ioCompletion option.Option[protocol.CompletionItem]
	for _, item := range completionList {
		if item.Label == "io" {
			ioCompletion = option.Some(item)
			break
		}
	}

	require.True(t, ioCompletion.IsSome(), "expected io import completion, got: %v", completionList)
	textEdit := ioCompletion.Get().TextEdit.(protocol.TextEdit)
	assert.Equal(t, "io", textEdit.NewText)
	assert.Equal(t, protocol_utils.NewLSPRange(2, 12, 2, 14), textEdit.Range)
}

func TestBuildCompletionList_resolves_current_submodule_members_without_import(t *testing.T) {
	state := NewTestState()
	search := NewSearchWithoutLog()

	state.registerDoc(
		"sdl3.c3",
		`module hello_world::sdl3;

		fn void init() {}
		fn void render_present() {}`,
	)

	cursorlessBody, position := parseBodyWithCursor(
		`module hello_world;

		fn void main() {
			sdl3::in|||
		}`,
	)
	state.registerDoc("app.c3", cursorlessBody)

	completionList := filterOutKeywordSuggestions(search.BuildCompletionList(
		context.CursorContext{
			Position: position,
			DocURI:   "app.c3",
		},
		&state.state,
	))
	labels := completionLabelsByKind(completionList)

	assert.Contains(t, labels, "init", "expected current submodule members, got: %v", completionList)
	assert.Contains(t, labels["init"], protocol.CompletionItemKindFunction)
}

func TestBuildCompletionList_stdlib_import_with_module_path_from_source_and_cache(t *testing.T) {
	version := strings.NewReplacer("/", "_", " ", "_").Replace(t.Name())
	cacheFile, err := stdlib.GetStdlibCacheFile(version)
	require.NoError(t, err)
	require.NoError(t, os.RemoveAll(cacheFile))
	t.Cleanup(func() { _ = os.Remove(cacheFile) })

	libRoot := t.TempDir()
	stdIODir := filepath.Join(libRoot, "std", "io")
	require.NoError(t, os.MkdirAll(stdIODir, 0755))
	require.NoError(t, os.WriteFile(
		filepath.Join(stdIODir, "io.c3"),
		[]byte(`module std::io;
		fn void printfn(String format, args...) {}`),
		0644,
	))
	require.NoError(t, os.WriteFile(
		filepath.Join(stdIODir, "stream.c3"),
		[]byte(`module std::io;
		struct OutStream {}`),
		0644,
	))

	assertStdIOCompletions := func(t *testing.T) {
		t.Helper()

		state := NewTestState()
		state.state.SetLanguageVersion(version, libRoot)
		cursorlessBody, position := parseBodyWithCursor(
			`module app;
			import std::io;

			fn void main() {
				io::pri|||
			}`,
		)
		state.registerDoc("app.c3", cursorlessBody)

		search := NewSearchWithoutLog()
		completionList := search.BuildCompletionList(
			context.CursorContext{
				Position: position,
				DocURI:   "app.c3",
			},
			&state.state,
		)
		labels := completionLabelsByKind(filterOutKeywordSuggestions(completionList))

		assert.Contains(t, labels, "printfn", "expected std::io completions, got: %v", completionList)
		assert.Contains(t, labels["printfn"], protocol.CompletionItemKindFunction)
	}

	t.Run("source build", assertStdIOCompletions)
	t.Run("cache load", assertStdIOCompletions)
}

func TestBuildCompletionList_imported_value_symbols_require_module_path(t *testing.T) {
	buildSDLCompletion := func(t *testing.T, appBody string) map[string][]protocol.CompletionItemKind {
		t.Helper()

		state := NewTestState()
		search := NewSearchWithoutLog()
		state.registerDoc(
			"sdl.c3",
			`module sdl;

			struct Window {}
			enum WindowFlags : int {
				BORDERLESS,
			}

			const int WINDOWPOS_CENTERED_MASK = 0;
			int global_window_count;

			fn void quit() {}
			fn Window* createRenderer(Window* window, int index, uint flags) {}`,
		)

		cursorlessBody, position := parseBodyWithCursor(`module app;
			import sdl;

			fn void main() {
				` + appBody + `
			}`)
		state.registerDoc("app.c3", cursorlessBody)

		completionList := filterOutKeywordSuggestions(search.BuildCompletionList(
			context.CursorContext{
				Position: position,
				DocURI:   "app.c3",
			},
			&state.state,
		))

		return completionLabelsByKind(completionList)
	}

	t.Run("bare scope keeps imported types but hides imported values", func(t *testing.T) {
		labels := buildSDLCompletion(t, `Win|||`)

		assert.Contains(t, labels["Window"], protocol.CompletionItemKindStruct)
		assert.Contains(t, labels["WindowFlags"], protocol.CompletionItemKindEnum)
		assert.NotContains(t, labels, "WINDOWPOS_CENTERED_MASK")
	})

	t.Run("bare scope hides imported functions", func(t *testing.T) {
		labels := buildSDLCompletion(t, `cre|||`)

		assert.NotContains(t, labels, "createRenderer")
	})

	t.Run("bare scope hides imported globals", func(t *testing.T) {
		labels := buildSDLCompletion(t, `global|||`)

		assert.NotContains(t, labels, "global_window_count")
	})

	t.Run("module path includes imported functions and globals", func(t *testing.T) {
		labels := buildSDLCompletion(t, `sdl::cre|||`)

		assert.Contains(t, labels["createRenderer"], protocol.CompletionItemKindFunction)

		labels = buildSDLCompletion(t, `sdl::WIND|||`)

		assert.Contains(t, labels["WINDOWPOS_CENTERED_MASK"], protocol.CompletionItemKindConstant)
	})

	t.Run("same module keeps values visible in bare scope", func(t *testing.T) {
		state := NewTestState()
		search := NewSearchWithoutLog()
		cursorlessBody, position := parseBodyWithCursor(`module sdl;

			const int WINDOWPOS_CENTERED_MASK = 0;
			fn void createRenderer() {}

			fn void main() {
				cre|||
			}`)
		state.registerDoc("sdl.c3", cursorlessBody)

		completionList := filterOutKeywordSuggestions(search.BuildCompletionList(
			context.CursorContext{
				Position: position,
				DocURI:   "sdl.c3",
			},
			&state.state,
		))
		labels := completionLabelsByKind(completionList)

		assert.Contains(t, labels["createRenderer"], protocol.CompletionItemKindFunction)
	})
}

// A submodule such as `ge2d::ecs` is implicitly imported by its parent module
// `ge2d` (and vice versa) in C3, so its public functions and values must appear
// in bare-scope completion from the parent, just like its types already do. This
// differs from an unrelated `import sdl` module, whose values require a `sdl::`
// module path.
func TestBuildCompletionList_submodule_symbols_visible_in_bare_scope(t *testing.T) {
	buildParentCompletion := func(t *testing.T, prefix string) map[string][]protocol.CompletionItemKind {
		t.Helper()

		state := NewTestState()
		search := NewSearchWithoutLog()
		state.registerDoc(
			"registry.c3",
			`module ge2d::ecs;

			struct Registry {}
			const int MAX_SYSTEMS = 16;
			int system_count;

			fn void addSystem(Registry* self) {}
			fn SystemType*? getSystem(Registry* self)<SystemType> { return null; }`,
		)

		cursorlessBody, position := parseBodyWithCursor(`module ge2d;

			fn void render() {
				` + prefix + `
			}`)
		state.registerDoc("game.c3", cursorlessBody)

		return completionLabelsByKind(filterOutKeywordSuggestions(search.BuildCompletionList(
			context.CursorContext{
				Position: position,
				DocURI:   "game.c3",
			},
			&state.state,
		)))
	}

	t.Run("submodule generic function is visible in bare scope", func(t *testing.T) {
		labels := buildParentCompletion(t, `getS|||`)

		assert.Contains(t, labels["getSystem"], protocol.CompletionItemKindFunction)
	})

	t.Run("submodule plain function is visible in bare scope", func(t *testing.T) {
		labels := buildParentCompletion(t, `addS|||`)

		assert.Contains(t, labels["addSystem"], protocol.CompletionItemKindFunction)
	})

	t.Run("submodule type is visible in bare scope", func(t *testing.T) {
		labels := buildParentCompletion(t, `Reg|||`)

		assert.Contains(t, labels["Registry"], protocol.CompletionItemKindStruct)
	})
}

// Member completion on the result of a generic free-function call must resolve
// the call's substituted return type through the `{...}` type argument and the
// `!` rethrow, mirroring `getSystem{RenderSystem}(self.registry)!.update()` from
// game.c3.
func TestBuildCompletionList_generic_call_rethrow_member_completion(t *testing.T) {
	state := NewTestState()
	search := NewSearchWithoutLog()
	state.registerDoc(
		"registry.c3",
		`module ge2d::ecs;

		struct Registry { int x; }
		struct RenderSystem { int y; }
		fn void RenderSystem.update(&self, int renderer) {}
		fn SystemType*? getSystem(Registry* self)<SystemType> { return null; }`,
	)

	cursorlessBody, position := parseBodyWithCursor(`module ge2d;

		fn void render(Registry* registry) {
			getSystem{RenderSystem}(registry)!.up|||
		}`)
	state.registerDoc("game.c3", cursorlessBody)

	completionList := filterOutKeywordSuggestions(search.BuildCompletionList(
		context.CursorContext{Position: position, DocURI: "game.c3"},
		&state.state,
	))

	labels := completionLabelsByKind(completionList)
	assert.Contains(t, labels["RenderSystem.update"], protocol.CompletionItemKindMethod,
		"expected update() method on the substituted RenderSystem return type")
}

// End-to-end reproduction of game.c3 line 210: a `Game.render(&self)` method
// calling `getSystem{RenderSystem}(self.registry)!.update(...)`, where the
// receiver argument is itself a struct member access. Covers both the generic
// substitution and the member-access argument being skipped by the scanner.
func TestBuildCompletionList_game_render_generic_system_member_completion(t *testing.T) {
	state := NewTestState()
	search := NewSearchWithoutLog()
	state.registerDoc(
		"ecs.c3",
		`module ge2d::ecs;

		struct Registry { int x; }
		struct RenderSystem { int y; }
		fn void RenderSystem.update(&self, void* renderer) {}
		fn SystemType*? getSystem(Registry* self)<SystemType> { return null; }`,
	)

	cursorlessBody, position := parseBodyWithCursor(`module ge2d;

		struct Game {
			Registry* registry;
			void* renderer;
		}

		fn void Game.render(&self) {
			getSystem{RenderSystem}(self.registry)!.up|||
		}`)
	state.registerDoc("game.c3", cursorlessBody)

	completionList := filterOutKeywordSuggestions(search.BuildCompletionList(
		context.CursorContext{Position: position, DocURI: "game.c3"},
		&state.state,
	))

	labels := completionLabelsByKind(completionList)
	assert.Contains(t, labels["RenderSystem.update"], protocol.CompletionItemKindMethod,
		"expected update() method resolved through getSystem{RenderSystem}(self.registry)!")
}

// A method whose receiver is named something other than `self` (here `&g`) must
// still resolve the receiver in scope and offer the type's fields and methods on
// `g.`, matching `game.c3`'s `fn void? Game.init(&g, ...)`.
func TestBuildCompletionList_custom_receiver_name_completions(t *testing.T) {
	build := func(t *testing.T, body string) map[string][]protocol.CompletionItemKind {
		t.Helper()
		state := NewTestState()
		search := NewSearchWithoutLog()
		cursorlessBody, position := parseBodyWithCursor(body)
		state.registerDoc("game.c3", cursorlessBody)
		return completionLabelsByKind(filterOutKeywordSuggestions(search.BuildCompletionList(
			context.CursorContext{Position: position, DocURI: "game.c3"},
			&state.state,
		)))
	}

	t.Run("custom receiver name appears in scope completion", func(t *testing.T) {
		labels := build(t, `module ge2d;
			struct Game { int health; }
			fn void Game.init(&g) {
				g|||
			}`)
		assert.Contains(t, labels, "g", "receiver 'g' should be an in-scope symbol")
	})

	t.Run("custom receiver member access offers fields and methods", func(t *testing.T) {
		labels := build(t, `module ge2d;
			struct Game { int health; bool running; }
			fn void Game.boot() {}
			fn void Game.init(&g) {
				g.|||
			}`)
		assert.Contains(t, labels["health"], protocol.CompletionItemKindField)
		assert.Contains(t, labels["running"], protocol.CompletionItemKindField)
		assert.Contains(t, labels["Game.boot"], protocol.CompletionItemKindMethod)
	})
}

func TestBuildCompletionList_cross_module_private_filtered(t *testing.T) {
	// @private symbols from imported modules should NOT appear in completions.
	state := NewTestState()
	state.registerDoc(
		"utils.c3",
		`module utils;

		fn long public_fn(ulong a) {
			return (long)a;
		}

		fn ulong helper(int n) @private {
			return (ulong)1 << n;
		}`)

	cursorlessBody, position := parseBodyWithCursor(`module app;
		import utils;

		fn void test() {
			utils::|||
		}`)
	state.registerDoc("app.c3", cursorlessBody)

	search := NewSearchWithoutLog()
	completionList := search.BuildCompletionList(
		context.CursorContext{
			Position: position,
			DocURI:   "app.c3",
		},
		&state.state)

	completionList = filterOutKeywordSuggestions(completionList)

	foundPublic := false
	foundPrivate := false
	for _, item := range completionList {
		if item.Label == "public_fn" {
			foundPublic = true
		}
		if item.Label == "helper" {
			foundPrivate = true
		}
	}
	assert.True(t, foundPublic, "Expected 'public_fn' in completion list")
	assert.False(t, foundPrivate, "Expected @private 'helper' to NOT appear in completion list from another module")
}

func TestBuildCompletionList_importPublicExposesPrivateButNotLocalSymbols(t *testing.T) {
	buildCompletion := func(t *testing.T, importLine string) []protocol.CompletionItem {
		t.Helper()

		state := NewTestState()
		search := NewSearchWithoutLog()
		state.registerDoc("b.c3", `module b;
fn void public_function() {}
fn void private_function() @private {}
fn void local_function() @local {}`)
		source, position := parseBodyWithCursor(`module c;
` + importLine + `

fn void main()
{
	b::|||
}`)
		state.registerDoc("c.c3", source)

		return filterOutKeywordSuggestions(search.BuildCompletionList(
			context.CursorContext{
				Position: position,
				DocURI:   "c.c3",
			},
			&state.state,
		))
	}

	t.Run("normal import hides private and local symbols", func(t *testing.T) {
		completionList := buildCompletion(t, "import b;")

		assertCompletionLabels(t, completionList, "public_function")
		assertCompletionLabelMissing(t, completionList, "private_function")
		assertCompletionLabelMissing(t, completionList, "local_function")
	})

	t.Run("public import exposes private but still hides local symbols", func(t *testing.T) {
		completionList := buildCompletion(t, "import b @public;")

		assertCompletionLabels(t, completionList, "public_function", "private_function")
		assertCompletionLabelMissing(t, completionList, "local_function")
	})
}

func TestBuildCompletionList_sameNamePrivateGlobalDoesNotLeakMembersOutsideModule(t *testing.T) {
	state := NewTestState()
	search := NewSearchWithoutLog()
	state.registerDoc("logger.c3", `module logger;
struct Logger {
	int allocator_field;
	int messages;
}
Logger logger @private;
fn void log(String message) @public {}`)
	source, position := parseBodyWithCursor(`module app;
import logger;

fn void main()
{
	logger.|||
}`)
	state.registerDoc("app.c3", source)

	completionList := filterOutKeywordSuggestions(search.BuildCompletionList(
		context.CursorContext{
			Position:          position,
			DocURI:            "app.c3",
			CompletionTrigger: ".",
		},
		&state.state,
	))

	assert.Empty(t, completionList, "private same-name global must not expose struct members through member completion")
}

func TestBuildCompletionList_modulePrivateAppliesToChildDeclarationsUnlessPublic(t *testing.T) {
	state := NewTestState()
	state.registerDoc(
		"logger.c3",
		`module ge2d::logger @private;

		enum Severity { LOG, WARN, ERR }
		struct Logger {}
		Logger logger;
		fn void init_logger() {}
		fn void log(String message, args...) @public {}
		fn void warn(String message, args...) @public {}
		fn void err(String message, args...) @public {}`)

	appSource, position := parseBodyWithCursor(`module ge2d;
	import ge2d::logger;

	fn void setup()
	{
		logger::|||
	}`)
	state.registerDoc("game.c3", appSource)

	search := NewSearchWithoutLog()
	completionList := filterOutKeywordSuggestions(search.BuildCompletionList(
		context.CursorContext{
			Position: position,
			DocURI:   "game.c3",
		},
		&state.state,
	))

	assertCompletionLabels(t, completionList, "log", "warn", "err")
	assertCompletionLabelMissing(t, completionList, "Logger")
	assertCompletionLabelMissing(t, completionList, "Severity")
	assertCompletionLabelMissing(t, completionList, "logger")
	assertCompletionLabelMissing(t, completionList, "init_logger")
}

func TestBuildCompletionList_explicitPrivateSiblingImportSuggestsModuleInMacroBody(t *testing.T) {
	state := NewTestState()
	state.registerDoc(
		"logger.c3",
		`module ge2d::logger @private;

		fn void log(String message, args...) @public {}
		fn void init_logger() {}`)

	registrySource, position := parseBodyWithCursor(`module ge2d::ecs;
	import ge2d::logger;

	struct Registry {}

	macro void Registry.add_component(&self)
	{
		log|||
	}`)
	state.registerDoc("registry.c3", registrySource)

	search := NewSearchWithoutLog()
	completionList := filterOutKeywordSuggestions(search.BuildCompletionList(
		context.CursorContext{
			Position: position,
			DocURI:   "registry.c3",
		},
		&state.state,
	))

	assertCompletionLabels(t, completionList, "logger")
	assertCompletionKind(t, completionList, "logger", protocol.CompletionItemKindModule)
}

func TestBuildCompletionList_explicitPrivateSiblingImportSuggestsPublicModuleMembers(t *testing.T) {
	state := NewTestState()
	state.registerDoc(
		"logger.c3",
		`module ge2d::logger @private;

		struct Logger {}
		Logger logger;
		fn void log(String message, args...) @public {}
		fn void warn(String message, args...) @public {}
		fn void init_logger() {}`)

	registrySource, position := parseBodyWithCursor(`module ge2d::ecs;
	import ge2d::logger;

	fn void setup()
	{
		logger::|||
	}`)
	state.registerDoc("registry.c3", registrySource)

	search := NewSearchWithoutLog()
	completionList := filterOutKeywordSuggestions(search.BuildCompletionList(
		context.CursorContext{
			Position: position,
			DocURI:   "registry.c3",
		},
		&state.state,
	))

	assertCompletionLabels(t, completionList, "log", "warn")
	assertCompletionLabelMissing(t, completionList, "Logger")
	assertCompletionLabelMissing(t, completionList, "logger")
	assertCompletionLabelMissing(t, completionList, "init_logger")
}

func TestBuildCompletionList_same_module_private_visible(t *testing.T) {
	// @private symbols should still appear when completing within the same module.
	state := NewTestState()
	state.registerDoc(
		"utils.c3",
		`module utils;

		fn long public_fn(ulong a) {
			return (long)a;
		}

		fn ulong helper(int n) @private {
			return (ulong)1 << n;
		}

		fn void test() {
			utils::
		}`)

	search := NewSearchWithoutLog()
	completionList := search.BuildCompletionList(
		context.CursorContext{
			Position: buildPosition(12, 9),
			DocURI:   "utils.c3",
		},
		&state.state)

	completionList = filterOutKeywordSuggestions(completionList)

	foundPublic := false
	foundPrivate := false
	for _, item := range completionList {
		if item.Label == "public_fn" {
			foundPublic = true
		}
		if item.Label == "helper" {
			foundPrivate = true
		}
	}
	assert.True(t, foundPublic, "Expected 'public_fn' in completion list within same module")
	assert.True(t, foundPrivate, "Expected @private 'helper' to appear in completion list within same module")
}

func TestBuildCompletionList_localSymbols_visibleOnlyInDeclaringModuleFragment(t *testing.T) {
	buildCompletion := func(t *testing.T, appSource string, docId string) []protocol.CompletionItem {
		t.Helper()

		cursorlessBody, position := parseBodyWithCursor(appSource)
		state := NewTestState()
		search := NewSearchWithoutLog()
		state.registerDoc(docId, cursorlessBody)

		return filterOutKeywordSuggestions(search.BuildCompletionList(
			context.CursorContext{
				Position: position,
				DocURI:   docId,
			},
			&state.state,
		))
	}

	t.Run("different module declaration in same file hides locals", func(t *testing.T) {
		completionList := buildCompletion(t, `module ge2d;
struct Thing {}
int local_global @local;
int public_global;
fn void local_function() @local {}
fn void public_function() {}
fn void Thing.local_method(&self) @local {}
fn void Thing.public_method(&self) {}

module app;
import ge2d;

fn void main()
{
	ge2d::local_|||
}`, "game.c3")

		assertCompletionLabelMissing(t, completionList, "local_global")
		assertCompletionLabelMissing(t, completionList, "local_function")

		completionList = buildCompletion(t, `module ge2d;
struct Thing {}
int local_global @local;
fn void local_function() @local {}
fn void Thing.local_method(&self) @local {}
fn void Thing.public_method(&self) {}

module app;
import ge2d;

fn void main()
{
	Thing thing;
	thing.|||
}`, "game.c3")

		assertCompletionLabels(t, completionList, "Thing.public_method")
		assertCompletionLabelMissing(t, completionList, "Thing.local_method")
	})

	t.Run("same module declaration shows locals", func(t *testing.T) {
		completionList := buildCompletion(t, `module ge2d;
struct Thing {}
int local_global @local;
fn void local_function() @local {}
fn void Thing.local_method(&self) @local {}

fn void main()
{
	local_|||
}`, "game.c3")

		assertCompletionLabels(t, completionList, "local_global", "local_function")

		completionList = buildCompletion(t, `module ge2d;
struct Thing {}
fn void Thing.local_method(&self) @local {}

fn void main()
{
	Thing thing;
	thing.|||
}`, "game.c3")

		assertCompletionLabels(t, completionList, "Thing.local_method")
	})

	t.Run("repeated same-name module declaration hides locals from other fragment", func(t *testing.T) {
		completionList := buildCompletion(t, `module ge2d;
int local_global @local;
fn void local_function() @local {}

module ge2d;
fn void main()
{
	ge2d::local_|||
}`, "game.c3")

		assertCompletionLabelMissing(t, completionList, "local_global")
		assertCompletionLabelMissing(t, completionList, "local_function")
	})
}

func TestBuildCompletionList_sameModuleNameAcrossFiles_privateVisibleLocalHidden(t *testing.T) {
	state := NewTestState()
	search := NewSearchWithoutLog()
	state.registerDoc("lib.c3", `module ge2d;
int private_global @private;
int local_global @local;
fn void private_function() @private {}
fn void local_function() @local {}`)

	appSource, position := parseBodyWithCursor(`module ge2d;

fn void main()
{
	ge2d::|||
}`)
	state.registerDoc("main.c3", appSource)

	completionList := filterOutKeywordSuggestions(search.BuildCompletionList(
		context.CursorContext{
			Position: position,
			DocURI:   "main.c3",
		},
		&state.state,
	))

	assertCompletionLabels(t, completionList, "private_global", "private_function")
	assertCompletionLabelMissing(t, completionList, "local_global")
	assertCompletionLabelMissing(t, completionList, "local_function")
}

func TestBuildCompletionList_receiverMethodIndexHidesSameModuleNameForeignLocalMethods(t *testing.T) {
	state := NewTestState()
	search := NewSearchWithoutLog()
	state.registerDoc("type.c3", `module ge2d;
struct Thing { int value; }`)
	state.registerDoc("methods.c3", `module ge2d;
fn void Thing.private_method(&self) @private {}
fn void Thing.local_method(&self) @local {}`)

	appSource, position := parseBodyWithCursor(`module ge2d;

fn void main()
{
	Thing thing;
	thing.|||
}`)
	state.registerDoc("main.c3", appSource)

	completionList := filterOutKeywordSuggestions(search.BuildCompletionList(
		context.CursorContext{
			Position: position,
			DocURI:   "main.c3",
		},
		&state.state,
	))

	assertCompletionLabels(t, completionList, "Thing.private_method")
	assertCompletionLabelMissing(t, completionList, "Thing.local_method")
}

func TestBuildCompletionList_explicitModulePathHidesForeignPrivateChildModules(t *testing.T) {
	state := NewTestState()
	search := NewSearchWithoutLog()

	state.registerDoc(
		"sdl3.c3",
		`module sdl3;

		fn void init() {};`,
	)
	state.registerDoc(
		"display.c3",
		`module sdl3::display;

		struct Display {};`,
	)
	state.registerDoc(
		"display_raw.c3",
		`module sdl3::display::raw @private;

		struct DisplayMode {};`,
	)

	cursorlessBody, position := parseBodyWithCursor(`module gfx;
	import sdl3;

	fn void main() {
		sdl3::|||
	}`)
	state.registerDoc("main.c3", cursorlessBody)

	completionList := filterOutKeywordSuggestions(search.BuildCompletionList(
		context.CursorContext{
			Position: position,
			DocURI:   "main.c3",
		},
		&state.state,
	))
	labels := completionLabelsByKind(completionList)

	assert.Contains(t, labels, "sdl3::display", "expected public display module, got: %v", completionList)
	assert.NotContains(t, labels, "sdl3::display::raw", "foreign private child modules should not be suggested")
}

func TestBuildCompletionList_explicitModulePathShowsPrivateChildModulesFromParent(t *testing.T) {
	state := NewTestState()
	search := NewSearchWithoutLog()

	state.registerDoc(
		"display_raw.c3",
		`module sdl3::display::raw @private;

		struct DisplayMode {};`,
	)

	cursorlessBody, position := parseBodyWithCursor(`module sdl3::display;

	fn void main() {
		sdl3::display::|||
	}`)
	state.registerDoc("display.c3", cursorlessBody)

	completionList := filterOutKeywordSuggestions(search.BuildCompletionList(
		context.CursorContext{
			Position: position,
			DocURI:   "display.c3",
		},
		&state.state,
	))
	labels := completionLabelsByKind(completionList)

	assert.Contains(t, labels, "sdl3::display::raw", "parent modules should see private child modules, got: %v", completionList)
}

func TestBuildCompletionList_module_path_should_not_show_enum_values(t *testing.T) {
	state := NewTestState()
	state.registerDoc("exe.c3",
		`module test;
		enum Foo {
			ONE,
			TWO,
			THREE,
		}`)

	state.registerDoc("main.c3",
		`module main;
		import test;
		fn void main() {
			test::
		}`)

	search := NewSearchWithoutLog()
	completionList := search.BuildCompletionList(
		context.CursorContext{
			Position: buildPosition(4, 9),
			DocURI:   "main.c3",
		},
		&state.state)

	completionList = filterOutKeywordSuggestions(completionList)

	foundLabels := map[string]bool{}
	for _, item := range completionList {
		foundLabels[item.Label] = true
	}

	assert.True(t, foundLabels["Foo"],
		"Expected 'Foo' enum type in completion list, got: %v", completionList)

	for _, enumVal := range []string{"ONE", "TWO", "THREE"} {
		assert.False(t, foundLabels[enumVal],
			"Did not expect enum value '%s' in module path completion, got: %v", enumVal, completionList)
	}
}

func TestBuildCompletionList_type_reflection_properties(t *testing.T) {
	buildCompletion := func(t *testing.T, expression string) []protocol.CompletionItem {
		t.Helper()

		state := NewTestState()
		search := NewSearchWithoutLog()
		state.registerDoc(
			"colors.c3",
			`module colors;

constdef ExternalColor : int
{
	RED = 1,
	BLUE = 2,
}`,
		)
		cursorlessBody, position := parseBodyWithCursor(`module app;
import colors;

enum Mode : int (String label)
{
	FAST { "fast" },
	SLOW { "slow" },
}

constdef LocalColor : int
{
	GREEN = 1,
	YELLOW = 2,
}

struct Shape
{
	int width;
	inline Mode mode;
}

bitstruct Flags : uint
{
	bool enabled : 0;
}

alias TestFunc = fn int(int x, double f);

fn void main()
{
	` + expression + `
}`)
		state.registerDoc("app.c3", cursorlessBody)

		return filterOutKeywordSuggestions(search.BuildCompletionList(
			context.CursorContext{
				Position: position,
				DocURI:   "app.c3",
			},
			&state.state,
		))
	}

	t.Run("enum exposes documented reflection values", func(t *testing.T) {
		completionList := buildCompletion(t, `Mode::|||`)

		assertCompletionLabels(t, completionList, "alignment", "from_ordinal", "has_equals", "is_ordered", "len", "lookup_field", "members", "methods", "inner", "kind", "name", "qname", "cname", "size", "get_tag", "has_tag", "typeid", "values")
		assertCompletionKind(t, completionList, "values", protocol.CompletionItemKindField)
		assertCompletionKind(t, completionList, "from_ordinal", protocol.CompletionItemKindMethod)
		assertCompletionLabelMissing(t, completionList, "params")
		assertCompletionLabelMissing(t, completionList, "returns")
	})

	t.Run("enum reflection filters by typed prefix", func(t *testing.T) {
		completionList := buildCompletion(t, `Mode::v|||`)

		assertCompletionLabels(t, completionList, "values")
		assertCompletionLabelMissing(t, completionList, "members")
	})

	t.Run("constdef reflection works through imported module path", func(t *testing.T) {
		completionList := buildCompletion(t, `colors::ExternalColor::v|||`)

		assertCompletionLabels(t, completionList, "values")
		assertCompletionKind(t, completionList, "values", protocol.CompletionItemKindField)
		assertCompletionLabelMissing(t, completionList, "members")
	})

	t.Run("struct and bitstruct expose aggregate reflection values", func(t *testing.T) {
		structCompletion := buildCompletion(t, `Shape::|||`)
		assertCompletionLabels(t, structCompletion, "members", "methods", "is_substruct", "parent", "kind", "name", "qname", "cname", "size", "typeid")
		assertCompletionLabelMissing(t, structCompletion, "values")

		bitstructCompletion := buildCompletion(t, `Flags::|||`)
		assertCompletionLabels(t, bitstructCompletion, "members", "methods", "inner", "parent", "kind", "name", "qname", "cname", "size", "typeid")
		assertCompletionLabelMissing(t, bitstructCompletion, "values")
	})

	t.Run("primitive scalar reflection is type specific", func(t *testing.T) {
		intCompletion := buildCompletion(t, `int::|||`)
		assertCompletionLabels(t, intCompletion, "alignment", "has_equals", "is_ordered", "max", "min", "methods", "kind", "name", "qname", "size", "typeid")
		assertCompletionLabelMissing(t, intCompletion, "values")
		assertCompletionLabelMissing(t, intCompletion, "nan")

		doubleCompletion := buildCompletion(t, `double::|||`)
		assertCompletionLabels(t, doubleCompletion, "alignment", "has_equals", "is_ordered", "max", "min", "nan", "inf", "methods", "kind", "name", "qname", "size", "typeid")
		assertCompletionLabelMissing(t, doubleCompletion, "values")
	})

	t.Run("function alias reflection exposes params and returns", func(t *testing.T) {
		completionList := buildCompletion(t, `TestFunc::|||`)

		assertCompletionLabels(t, completionList, "alignment", "has_equals", "is_ordered", "methods", "kind", "name", "qname", "cname", "params", "returns", "size", "typeid")
		assertCompletionLabelMissing(t, completionList, "values")
		assertCompletionLabelMissing(t, completionList, "members")
	})

	t.Run("macro type value local exposes broad reflection values", func(t *testing.T) {
		cursorlessBody, position := parseBodyWithCursor(`module app;

macro void add_component(ComponentType $component_type)
{
	var $Type = $Typefrom($component_type.linked_type);
	$Type::|||
}`)

		state := NewTestState()
		search := NewSearchWithoutLog()
		state.registerDoc("app.c3", cursorlessBody)

		completionList := filterOutKeywordSuggestions(search.BuildCompletionList(
			context.CursorContext{
				Position: position,
				DocURI:   "app.c3",
			},
			&state.state,
		))

		assertCompletionLabels(t, completionList, "alignment", "has_equals", "is_ordered", "methods", "kind", "name", "qname", "size", "typeid")
		assertCompletionLabelMissing(t, completionList, "values")
		assertCompletionLabelMissing(t, completionList, "members")
	})
}

func TestBuildCompletionList_type_reflection_return_values(t *testing.T) {
	buildCompletion := func(t *testing.T, expression string) []protocol.CompletionItem {
		t.Helper()

		cursorlessBody, position := parseBodyWithCursor(`module app;

enum Mode : int (String label)
{
	FAST { "fast" },
	SLOW { "slow" },
}

struct Shape
{
	int width;
	Mode mode;
}

alias TestFunc = fn int(int x, double f);

fn void main()
{
	` + expression + `
}`)

		state := NewTestState()
		search := NewSearchWithoutLog()
		state.registerDoc("app.c3", cursorlessBody)

		return filterOutKeywordSuggestions(search.BuildCompletionList(
			context.CursorContext{
				Position: position,
				DocURI:   "app.c3",
			},
			&state.state,
		))
	}

	t.Run("enum values element exposes enum value reflection fields and associated values", func(t *testing.T) {
		completionList := buildCompletion(t, `Mode::values[0].|||`)

		assertCompletionLabels(t, completionList, "description", "ordinal", "label")
		assertCompletionKind(t, completionList, "description", protocol.CompletionItemKindField)
	})

	t.Run("member reflection element exposes reflected member fields", func(t *testing.T) {
		completionList := buildCompletion(t, `Shape::members[0].|||`)

		assertCompletionLabels(t, completionList, "name", "qname", "cname", "type", "offset", "size", "alignment")
		assertCompletionKind(t, completionList, "type", protocol.CompletionItemKindField)
	})

	t.Run("function parameter reflection element exposes ReflectedParam fields", func(t *testing.T) {
		completionList := buildCompletion(t, `TestFunc::params[0].|||`)

		assertCompletionLabels(t, completionList, "name", "type")
		assertCompletionKind(t, completionList, "type", protocol.CompletionItemKindField)
	})
}

func TestBuildCompletionList_struct_bare_dot_suggest_all_its_members(t *testing.T) {
	state := NewTestState()
	state.registerDoc("test.c3",
		`struct Color { int r; int g; int b; }
	fn void Color.toHex() {}
	fn void main() {
		Color c;
		c.;
	}`)

	search := NewSearchWithoutLog()
	completionList := search.BuildCompletionList(
		context.CursorContext{
			Position: buildPosition(5, 4),
			DocURI:   "test.c3",
		},
		&state.state)

	assert.Equal(t, 4, len(completionList))
	expectedNames := map[string]bool{"r": false, "g": false, "b": false, "Color.toHex": false}
	for _, item := range completionList {
		if _, ok := expectedNames[item.Label]; ok {
			expectedNames[item.Label] = true
		}
	}

	for name, found := range expectedNames {
		assert.True(t, found, "Expected value '%s' in completion list, got: %v", name, completionList)
	}
}

func TestBuildCompletionList_initializer_bitstruct_lhs_suggests_members(t *testing.T) {
	completionList := filterOutKeywordSuggestions(CompleteAtCursor(`module app;

bitstruct WindowFlags : ulong
{
	bool fullscreen : 0;
	bool borderless : 4;
	bool resizable : 5;
}

fn void main()
{
	WindowFlags flags = { .||| };
}`))

	assertCompletionLabels(t, completionList, "borderless", "fullscreen", "resizable")
	assertCompletionKind(t, completionList, "borderless", protocol.CompletionItemKindField)
}

func TestBuildCompletionList_initializer_struct_lhs_suggests_members(t *testing.T) {
	completionList := filterOutKeywordSuggestions(CompleteAtCursor(`module app;

struct HitRecord
{
	bool front_facing;
	Vec3 normal;
}

struct Vec3
{
	double x;
	double y;
	double z;
}

fn void main()
{
	HitRecord rec = { .||| };
}`))

	assertCompletionLabels(t, completionList, "front_facing", "normal")
	assertCompletionKind(t, completionList, "front_facing", protocol.CompletionItemKindField)
}

// A compound literal typed only by an explicit cast, `(Type){ .field }`, is the
// canonical way to assert an aggregate literal's type when it is passed to an
// untyped macro parameter (e.g. `entity.addComponent((Transform){...})`). The
// cast must drive member completion since no declaration or typed parameter is
// available.
func TestBuildCompletionList_initializer_cast_literal_suggests_members(t *testing.T) {
	source := `module app;

struct Entity { int id; }
struct TransformComponent
{
	int position;
	int scale;
	int rotation;
}
macro void Entity.addComponent(&self, value) {}

fn void main(Entity tank)
{
	%s
}`

	t.Run("cast literal into untyped macro argument", func(t *testing.T) {
		list := filterOutKeywordSuggestions(CompleteAtCursor(
			fmt.Sprintf(source, `tank.addComponent((TransformComponent) { .||| });`)))
		assertCompletionLabels(t, list, "position", "scale", "rotation")
		assertCompletionKind(t, list, "position", protocol.CompletionItemKindField)
		// Must not fall back to scope symbols.
		assertCompletionLabelMissing(t, list, "Entity")
		assertCompletionLabelMissing(t, list, "TransformComponent")
	})

	t.Run("bare cast literal assignment", func(t *testing.T) {
		list := filterOutKeywordSuggestions(CompleteAtCursor(
			fmt.Sprintf(source, `TransformComponent c = (TransformComponent) { .||| };`)))
		assertCompletionLabels(t, list, "position", "scale", "rotation")
	})

	t.Run("cast literal member prefix filters", func(t *testing.T) {
		list := filterOutKeywordSuggestions(CompleteAtCursor(
			fmt.Sprintf(source, `tank.addComponent((TransformComponent) { .pos||| });`)))
		assertCompletionLabels(t, list, "position")
		assertCompletionLabelMissing(t, list, "scale")
	})
}

func TestBuildCompletionList_initializer_struct_return_suggests_members(t *testing.T) {
	completionList := filterOutKeywordSuggestions(CompleteAtCursor(`module app;

struct Day1 (Day)
{
	String input;
}

fn Day1 create()
{
	return { .||| };
}`))

	assertCompletionLabels(t, completionList, "input")
	assertCompletionKind(t, completionList, "input", protocol.CompletionItemKindField)
	assertCompletionLabelMissing(t, completionList, "Day1")
	assertCompletionLabelMissing(t, completionList, "String")
}

func TestBuildCompletionList_initializer_struct_macroReturn_suggestsMembers(t *testing.T) {
	completionList := filterOutKeywordSuggestions(CompleteAtCursor(`module app;

struct Allocator {}

struct PoolDescriptor
{
	int id;
	any inner_pool;
	Allocator allocator;
}

macro PoolDescriptor create_pool_descriptor()
{
	return { .||| };
}`))

	assertCompletionLabels(t, completionList, "allocator", "id", "inner_pool")
	assertCompletionKind(t, completionList, "allocator", protocol.CompletionItemKindField)
	assertCompletionLabelMissing(t, completionList, "PoolDescriptor")
	assertCompletionLabelMissing(t, completionList, "Allocator")
}

func TestBuildCompletionList_initializer_struct_prefix_replaces_only_identifier(t *testing.T) {
	completionList := filterOutKeywordSuggestions(CompleteAtCursor(`module app;

struct HitRecord
{
	bool front_facing;
	Vec3 normal;
}

fn void main()
{
	HitRecord rec = { .front||| };
}`))

	require.Len(t, completionList, 1)
	assert.Equal(t, "front_facing", completionList[0].Label)
	textEdit, ok := completionList[0].TextEdit.(protocol.TextEdit)
	require.True(t, ok, "initializer field completions should replace the typed field prefix")
	assert.Equal(t, "front_facing", textEdit.NewText)
	assert.Equal(t, protocol_utils.NewLSPRange(10, 20, 10, 25), textEdit.Range)
}

func TestBuildCompletionList_initializer_struct_zero_match_does_not_fall_back_to_scope(t *testing.T) {
	completionList := filterOutKeywordSuggestions(CompleteAtCursor(`module app;

struct HitRecord
{
	bool front_facing;
	Vec3 normal;
}

fn void main()
{
	HitRecord rec = { .ma||| };
}`))

	assert.Empty(t, completionList)
}

func TestBuildCompletionList_initializer_probe_does_not_capture_regular_access_path(t *testing.T) {
	completionList := filterOutKeywordSuggestions(CompleteAtCursor(`module app;

struct HitRecord
{
	bool front_facing;
	Vec3 normal;
}

fn void main()
{
	HitRecord rec;
	rec.|||
}`))

	assertCompletionLabels(t, completionList, "front_facing", "normal")
	assertCompletionKind(t, completionList, "front_facing", protocol.CompletionItemKindField)
}

func TestBuildCompletionList_initializer_const_struct_lhs_suggests_members(t *testing.T) {
	completionList := filterOutKeywordSuggestions(CompleteAtCursor(`module app;

struct HitRecord
{
	bool front_facing;
	int depth;
}

fn void main()
{
	const HitRecord rec = { .||| };
}`))

	assertCompletionLabels(t, completionList, "depth", "front_facing")
	assertCompletionKind(t, completionList, "front_facing", protocol.CompletionItemKindField)
}

func TestBuildCompletionList_initializer_bitstruct_call_argument_suggests_members(t *testing.T) {
	completionList := filterOutKeywordSuggestions(CompleteAtCursor(`module app;

bitstruct WindowFlags : ulong
{
	bool fullscreen : 0;
	bool borderless : 4;
	bool resizable : 5;
}

fn void create_window(String title, int width, int height, WindowFlags flags)
{
}

fn void main()
{
	create_window("Graphics Programming from Scratch", 800, 600, { .||| });
}`))

	assertCompletionLabels(t, completionList, "borderless", "fullscreen", "resizable")
	assertCompletionKind(t, completionList, "borderless", protocol.CompletionItemKindField)
}

func TestBuildCompletionList_initializer_bitstruct_imported_call_argument_suggests_members(t *testing.T) {
	appSource, position := parseBodyWithCursor(`module app;
import sdl3;

fn void main()
{
	sdl3::create_window("Graphics Programming from Scratch", 800, 600, { .||| });
}`)

	state := NewTestState()
	search := NewSearchWithoutLog()
	state.registerDoc(
		"sdl3.c3",
		`module sdl3;

bitstruct WindowFlags : ulong
{
	bool fullscreen : 0;
	bool borderless : 4;
	bool resizable : 5;
}

fn void create_window(String title, int width, int height, WindowFlags flags)
{
}`,
	)
	state.registerDoc("app.c3", appSource)

	completionList := filterOutKeywordSuggestions(search.BuildCompletionList(
		context.CursorContext{
			Position: position,
			DocURI:   "app.c3",
		},
		&state.state,
	))

	assertCompletionLabels(t, completionList, "borderless", "fullscreen", "resizable")
	assertCompletionKind(t, completionList, "borderless", protocol.CompletionItemKindField)
}

func TestBuildCompletionList_initializer_struct_member_call_argument_suggests_members(t *testing.T) {
	completionList := filterOutKeywordSuggestions(CompleteAtCursor(`module app;

struct ColorBuffer {}

struct Rect
{
	int x;
	int y;
	int width;
	int height;
}

fn void ColorBuffer.draw_rect(&self, Rect rect, uint color)
{
}

fn void render()
{
	ColorBuffer color_buffer;
	color_buffer.draw_rect({ .||| }, 0xFFFF0000);
}`))

	assertCompletionLabels(t, completionList, "height", "width", "x", "y")
	assertCompletionKind(t, completionList, "height", protocol.CompletionItemKindField)
}

func TestBuildCompletionList_initializer_generic_container_method_argument_suggests_element_members(t *testing.T) {
	appSource, position := parseBodyWithCursor(`module app;

import std::collections::list;

struct Answers
{
	int day;
	String part1;
	String part2;
}

fn void render()
{
	List{Answers} answers;
	answers.push({ .||| });
}`)

	state := NewTestState()
	search := NewSearchWithoutLog()
	state.registerDoc(
		"list.c3",
		`module std::collections::list <Type>;

struct List
{
	Type *entries;
}

fn void List.push(&self, Type element)
{
}`,
	)
	state.registerDoc("app.c3", appSource)

	completionList := filterOutKeywordSuggestions(search.BuildCompletionList(
		context.CursorContext{
			Position: position,
			DocURI:   "app.c3",
		},
		&state.state,
	))

	assertCompletionLabels(t, completionList, "day", "part1", "part2")
	assertCompletionKind(t, completionList, "day", protocol.CompletionItemKindField)
}

func TestBuildCompletionList_method_prefix_inside_call_argument_does_not_replace_closing_paren(t *testing.T) {
	completionList := filterOutKeywordSuggestions(CompleteAtCursor(`module app;

struct Formatter {}

fn void Formatter.print(&self, String value) {}

struct HitRecord {}

fn String HitRecord.str_view(&self) { return ""; }

fn void render()
{
	Formatter fmt;
	HitRecord hr;
	fmt.print(hr.str_v|||)
}`))

	require.Len(t, completionList, 1)
	assert.Equal(t, "HitRecord.str_view", completionList[0].Label)
	textEdit, ok := completionList[0].TextEdit.(protocol.TextEdit)
	require.True(t, ok)
	assert.Equal(t, "str_view", textEdit.NewText)
	assert.Equal(t, protocol_utils.NewLSPRange(14, 14, 14, 19), textEdit.Range)
}

func TestBuildCompletionList_struct_bare_dot_cross_module(t *testing.T) {
	state := NewTestState()
	state.registerDoc("foo.c3",
		`module foo;
		struct Bar { int width; int height; }
		fn void Bar.resize(Bar* self) {}`)

	state.registerDoc("app.c3",
		`module app;
		import foo;
		fn void main() {
			Bar b;
			b.;
		}`)

	search := NewSearchWithoutLog()
	completionList := search.BuildCompletionList(
		context.CursorContext{
			Position: buildPosition(5, 5),
			DocURI:   "app.c3",
		},
		&state.state)

	assert.Equal(t, 3, len(completionList))
	expectedNames := map[string]bool{"Bar.resize": false, "height": false, "width": false}
	for _, item := range completionList {
		if _, ok := expectedNames[item.Label]; ok {
			expectedNames[item.Label] = true
		}
	}

	for name, found := range expectedNames {
		assert.True(t, found, "Expected value '%s' in completion list, got: %v", name, completionList)
	}
}

func TestBuildCompletionList_opaque_typedef_methods_in_child_module(t *testing.T) {
	state := NewTestState()
	state.registerDoc("sdl3.c3",
		`module sdl3;
		typedef Renderer = void;`)
	state.registerDoc("renderer.c3",
		`module sdl3::renderer;
		import sdl3;

		fn void Renderer.destroy(&self) {}
		fn void? Renderer.clear(&self) {}
		fn void? Renderer.present(&self) {}`)

	appSource, position := parseBodyWithCursor(`module gfx;
import sdl3;

Renderer* renderer;

fn void render() {
	renderer.|||;
}`)
	state.registerDoc("app.c3", appSource)

	search := NewSearchWithoutLog()
	completionList := filterOutKeywordSuggestions(search.BuildCompletionList(
		context.CursorContext{
			Position: position,
			DocURI:   "app.c3",
		},
		&state.state,
	))

	labels := completionLabelsByKind(completionList)
	assert.Contains(t, labels, "Renderer.clear")
	assert.Contains(t, labels, "Renderer.destroy")
	assert.Contains(t, labels, "Renderer.present")
	assert.Contains(t, labels["Renderer.clear"], protocol.CompletionItemKindMethod)
}

func TestBuildCompletionList_aliasReceiverMethodOnResolvedAlias(t *testing.T) {
	state := NewTestState()
	_, position := registerIndexedSignatureFixture(&state, `module ge2d::ecs;
import std::collections::bitset;

const int MAX_COMPONENTS = 64;
alias Signature = bitset::BitSet{MAX_COMPONENTS};

fn bool Signature.contains_all(&self, Signature other) { return true; }

fn void system_ready()
{
	Signature signature;
	signature.co|||
}`)

	search := NewSearchWithoutLog()
	completionList := filterOutKeywordSuggestions(search.BuildCompletionList(
		context.CursorContext{
			Position: position,
			DocURI:   "registry.c3",
		},
		&state.state,
	))

	assertCompletionLabels(t, completionList, "Signature.contains_all")
	assertCompletionKind(t, completionList, "Signature.contains_all", protocol.CompletionItemKindMethod)
}

func TestBuildCompletionList_typedPrefixPreservesAliasReceiverMethodOnPrimitiveAlias(t *testing.T) {
	completionList := filterOutKeywordSuggestions(CompleteAtCursor(`module rtiow;

alias Vec3 = double[<3>];

struct Ray
{
	Vec3 direction;
}

fn bool Vec3.near_zero(self) @inline { return true; }

fn void render()
{
	Ray current_ray;
	current_ray.direction.n|||
}`))

	assertCompletionLabels(t, completionList, "Vec3.near_zero")
	assertCompletionKind(t, completionList, "Vec3.near_zero", protocol.CompletionItemKindMethod)
}

func TestBuildCompletionList_typedPrefixFindsWildcardVectorReceiverMethods(t *testing.T) {
	state := NewTestState()
	state.registerDoc("vector.c3", `module std::math;

macro double[<*>] double[<*>].normalize(double[<*>] x) => x;
macro double double[<*>].length_sq(double[<*>] x) => 0.0;
`)
	source, position := parseBodyWithCursor(`module rtiow;
import std::math;

alias Vec3 = double[<3>];

struct Ray
{
	Vec3 direction;
}

fn void render()
{
	Ray current_ray;
	current_ray.direction.n|||
}`)
	state.registerDoc("camera.c3", source)

	search := NewSearchWithoutLog()
	completionList := filterOutKeywordSuggestions(search.BuildCompletionList(
		context.CursorContext{
			Position: position,
			DocURI:   "camera.c3",
		},
		&state.state,
	))

	assertCompletionLabels(t, completionList, "double[<*>].normalize")
	assertCompletionKind(t, completionList, "double[<*>].normalize", protocol.CompletionItemKindMethod)
}

func TestBuildCompletionList_bareDotOnNativeVectorAliasSuggestsComponents(t *testing.T) {
	completionList := filterOutKeywordSuggestions(CompleteAtCursor(`module rtiow;

alias Vec3 = double[<3>];

fn void render()
{
	Vec3 offset;
	offset.|||
}`))

	assertCompletionLabels(t, completionList, "x", "y", "z")
	assertCompletionKind(t, completionList, "x", protocol.CompletionItemKindField)
	assertCompletionKind(t, completionList, "y", protocol.CompletionItemKindField)
	assertCompletionKind(t, completionList, "z", protocol.CompletionItemKindField)
	assertCompletionLabelMissing(t, completionList, "w")
}

func TestBuildCompletionList_dotTriggerOnNativeVectorAliasWithExistingSuffixSuggestsComponents(t *testing.T) {
	source, position := parseBodyWithCursor(`module rtiow;

alias Vec3 = double[<3>];

fn void render()
{
	Vec3 offset;
	offset.|||x
}`)
	state := NewTestState()
	state.registerDoc("camera.c3", source)

	search := NewSearchWithoutLog()
	completionList := filterOutKeywordSuggestions(search.BuildCompletionList(
		context.CursorContext{
			Position:          position,
			DocURI:            "camera.c3",
			CompletionTrigger: ".",
		},
		&state.state,
	))

	assertCompletionLabels(t, completionList, "x", "y", "z")
	assertCompletionKind(t, completionList, "x", protocol.CompletionItemKindField)
	assertCompletionKind(t, completionList, "y", protocol.CompletionItemKindField)
	assertCompletionKind(t, completionList, "z", protocol.CompletionItemKindField)
}

func TestBuildCompletionList_dotTriggerOnNestedNativeVectorAliasSuggestsComponentsAndWildcardMethods(t *testing.T) {
	state := NewTestState()
	state.registerDoc("vector.c3", `module std::math;

macro double[<*>] double[<*>].normalize(double[<*>] x) => x;
macro double double[<*>].length_sq(double[<*>] x) => 0.0;
`)
	source, position := parseBodyWithCursor(`module rtiow;
import std::math;

alias Vec3 = double[<3>];

struct Ray
{
	Vec3 direction;
}

fn bool Vec3.near_zero(self) @inline { return true; }

fn void render()
{
	Ray current_ray;
	current_ray.direction.|||normalize()
}`)
	state.registerDoc("camera.c3", source)

	search := NewSearchWithoutLog()
	completionList := filterOutKeywordSuggestions(search.BuildCompletionList(
		context.CursorContext{
			Position:          position,
			DocURI:            "camera.c3",
			CompletionTrigger: ".",
		},
		&state.state,
	))

	assertCompletionLabels(t, completionList, "x", "y", "z", "Vec3.near_zero", "double[<*>].normalize", "double[<*>].length_sq")
	assertCompletionKind(t, completionList, "x", protocol.CompletionItemKindField)
	assertCompletionKind(t, completionList, "double[<*>].normalize", protocol.CompletionItemKindMethod)
	normalizeItem := requireCompletionItem(t, completionList, "double[<*>].normalize")
	require.NotNil(t, normalizeItem.SortText)
	assert.Less(t, *normalizeItem.SortText, "len")
}

func TestBuildCompletionList_bareDotOnPrimitiveScalarSuggestsImportedReceiverMethods(t *testing.T) {
	state := NewTestState()
	state.registerDoc("bits.c3", `module std::bits;

macro int int.popcount(self) => 0;
macro int int.ctz(self) => 0;
`)
	state.registerDoc("math.c3", `module std::math;

macro int int.sat_add(int x, int y) => x + y;
macro bool int.is_even(int x) => true;
`)
	source, position := parseBodyWithCursor(`module app;
import std::bits;
import std::math;

fn void main()
{
	int scalar;
	scalar.|||
}`)
	state.registerDoc("app.c3", source)

	search := NewSearchWithoutLog()
	completionList := filterOutKeywordSuggestions(search.BuildCompletionList(
		context.CursorContext{
			Position:          position,
			DocURI:            "app.c3",
			CompletionTrigger: ".",
		},
		&state.state,
	))

	assertCompletionLabels(t, completionList, "int.popcount", "int.ctz", "int.sat_add", "int.is_even")
	assertCompletionKind(t, completionList, "int.popcount", protocol.CompletionItemKindMethod)
	assertCompletionKind(t, completionList, "int.sat_add", protocol.CompletionItemKindMethod)
}

func TestBuildCompletionList_typedPrefixOnPrimitiveScalarSuggestsImportedReceiverMethods(t *testing.T) {
	state := NewTestState()
	state.registerDoc("math.c3", `module std::math;

macro int int.sat_add(int x, int y) => x + y;
macro int int.sat_sub(int x, int y) => x - y;
macro bool int.is_even(int x) => true;
`)
	source, position := parseBodyWithCursor(`module app;
import std::math;

fn void main()
{
	int scalar;
	scalar.sat_|||
}`)
	state.registerDoc("app.c3", source)

	search := NewSearchWithoutLog()
	completionList := filterOutKeywordSuggestions(search.BuildCompletionList(
		context.CursorContext{
			Position: position,
			DocURI:   "app.c3",
		},
		&state.state,
	))

	assertCompletionLabels(t, completionList, "int.sat_add", "int.sat_sub")
	assertCompletionLabelMissing(t, completionList, "int.is_even")
	assertCompletionKind(t, completionList, "int.sat_add", protocol.CompletionItemKindMethod)
}

func TestBuildCompletionList_bareDotOnNestedPrimitiveScalarInitializerSuggestsImportedReceiverMethods(t *testing.T) {
	state := NewTestState()
	state.registerDoc("math.c3", `module std::math;

macro double double.ceil(double x) => x;
macro double double.floor(double x) => x;
macro double double.to_degrees(double radians) => radians;
`)
	source, position := parseBodyWithCursor(`module app;
import std::math;

fn void main()
{
	if (true)
	{
		double a = 0.5;
		a.|||
	}
}`)
	state.registerDoc("app.c3", source)

	search := NewSearchWithoutLog()
	completionList := filterOutKeywordSuggestions(search.BuildCompletionList(
		context.CursorContext{
			Position:          position,
			DocURI:            "app.c3",
			CompletionTrigger: ".",
		},
		&state.state,
	))

	assertCompletionLabels(t, completionList, "double.ceil", "double.floor", "double.to_degrees")
	assertCompletionKind(t, completionList, "double.ceil", protocol.CompletionItemKindMethod)
}

func TestBuildCompletionList_bareDotOnPrimitiveScalarAfterAccessInitializerSuggestsImportedReceiverMethods(t *testing.T) {
	state := NewTestState()
	state.registerDoc("math.c3", `module std::math;

macro double double.ceil(double x) => x;
macro double double.floor(double x) => x;
macro double double.to_degrees(double radians) => radians;
`)
	source, position := parseBodyWithCursor(`module app;
import std::math;

def Vec3 = double[<3>];
struct Ray { Vec3 direction; }
struct Camera {}

fn void Camera.ray_color(&self, Ray r)
{
	Ray current_ray = r;
	if (true)
	{
		Vec3 unit_direction = current_ray.direction.normalize();
		double a = 0.5 * (unit_direction.y + 1.0);
		a.|||
	}
}`)
	state.registerDoc("app.c3", source)

	search := NewSearchWithoutLog()
	completionList := filterOutKeywordSuggestions(search.BuildCompletionList(
		context.CursorContext{
			Position:          position,
			DocURI:            "app.c3",
			CompletionTrigger: ".",
		},
		&state.state,
	))

	assertCompletionLabels(t, completionList, "double.ceil", "double.floor", "double.to_degrees")
	assertCompletionKind(t, completionList, "double.ceil", protocol.CompletionItemKindMethod)
}

func TestBuildCompletionList_typedPrefixOnTypedefReceiverPreservesAliasMethods(t *testing.T) {
	state := NewTestState()
	state.registerDoc("dstring.c3", `module std::core::dstring;

typedef DString (OutStream) = DStringOpaque*;
typedef DStringOpaque = void;
interface OutStream {}

fn void DString.append(&self, String suffix) {}
fn void DString.append_bytes(&self, char[] bytes) {}
fn void DString.reserve(&self, sz capacity) {}
`)
	state.registerDoc("io.c3", `module std::io;
`)
	source, position := parseBodyWithCursor(`module app;
import std::io;

fn void render()
{
	DString output;
	output.a|||
	output.init(mem);
}`)
	state.registerDoc("app.c3", source)

	search := NewSearchWithoutLog()
	completionList := filterOutKeywordSuggestions(search.BuildCompletionList(
		context.CursorContext{
			Position: position,
			DocURI:   "app.c3",
		},
		&state.state,
	))

	assertCompletionLabels(t, completionList, "DString.append", "DString.append_bytes")
	assertCompletionLabelMissing(t, completionList, "DString.reserve")
	assertCompletionKind(t, completionList, "DString.append", protocol.CompletionItemKindMethod)
}

func TestBuildCompletionList_receiverMethodIndexFiltersUnimportedMethodModule(t *testing.T) {
	state := NewTestState()
	state.registerDoc("lib.c3", `module lib;
struct Thing { int value; }
fn void Thing.visible(Thing* self) {}`)
	state.registerDoc("other.c3", `module other;
import lib;
fn void Thing.hidden(Thing* self) {}`)

	appSource, position := parseBodyWithCursor(`module app;
import lib;

fn void main() {
	Thing thing;
	thing.|||;
}`)
	state.registerDoc("app.c3", appSource)

	search := NewSearchWithoutLog()
	completionList := filterOutKeywordSuggestions(search.BuildCompletionList(
		context.CursorContext{Position: position, DocURI: "app.c3"},
		&state.state,
	))
	labels := completionLabelsByKind(completionList)
	assert.Contains(t, labels, "Thing.visible")
	assert.NotContains(t, labels, "Thing.hidden")
}

func TestBuildCompletionList_receiverMethodIndexHidesForeignPrivateMethods(t *testing.T) {
	state := NewTestState()
	state.registerDoc("lib.c3", `module lib;
struct Thing { int value; }
fn void Thing.public_method(Thing* self) {}
fn void Thing.private_method(Thing* self) @private {}`)

	appSource, position := parseBodyWithCursor(`module app;
import lib;

fn void main() {
	Thing thing;
	thing.|||;
}`)
	state.registerDoc("app.c3", appSource)

	search := NewSearchWithoutLog()
	completionList := filterOutKeywordSuggestions(search.BuildCompletionList(
		context.CursorContext{Position: position, DocURI: "app.c3"},
		&state.state,
	))
	labels := completionLabelsByKind(completionList)
	assert.Contains(t, labels, "Thing.public_method")
	assert.NotContains(t, labels, "Thing.private_method")
}

func TestBuildCompletionList_receiverMethodIndexShowsSameModulePrivateMethods(t *testing.T) {
	state := NewTestState()
	state.registerDoc("lib.c3", `module lib;
struct Thing { int value; }
fn void Thing.private_method(Thing* self) @private {}`)

	appSource, position := parseBodyWithCursor(`module lib;

fn void main() {
	Thing thing;
	thing.|||;
}`)
	state.registerDoc("app.c3", appSource)

	search := NewSearchWithoutLog()
	completionList := filterOutKeywordSuggestions(search.BuildCompletionList(
		context.CursorContext{Position: position, DocURI: "app.c3"},
		&state.state,
	))
	labels := completionLabelsByKind(completionList)
	assert.Contains(t, labels, "Thing.private_method")
}

func TestBuildCompletionList_bareDotPlaceholderDoesNotMutateProjectState(t *testing.T) {
	state := NewTestState()
	appSource, position := parseBodyWithCursor(`module app;

struct Pool { int value; }
fn void Pool.clean(Pool* self) {}

fn void main() {
	Pool pool;
	pool.|||
}`)
	state.registerDoc("app.c3", appSource)
	originalSource := state.state.GetDocument("app.c3").SourceCode.Text
	beforeMethods := state.state.SearchReceiverMethods("Pool", "clean")
	require.Len(t, beforeMethods, 1)

	search := NewSearchWithoutLog()
	completionList := filterOutKeywordSuggestions(search.BuildCompletionList(
		context.CursorContext{Position: position, DocURI: "app.c3"},
		&state.state,
	))

	assertCompletionLabels(t, completionList, "value", "Pool.clean")
	assert.Equal(t, originalSource, state.state.GetDocument("app.c3").SourceCode.Text)
	assert.NotContains(t, state.state.GetDocument("app.c3").SourceCode.Text, "_z")
	afterMethods := state.state.SearchReceiverMethods("Pool", "clean")
	if assert.Len(t, afterMethods, 1) {
		assert.Equal(t, beforeMethods[0].GetFQN(), afterMethods[0].GetFQN())
	}
}

func TestBuildCompletionList_enumMembersUseExpectedCallArgumentType(t *testing.T) {
	state := NewTestState()
	_, position := registerDuplicateEnumCallFixture(&state, duplicateEnumRegistrySource(
		"	r.get_component(TR|||, e);",
	))
	search := NewSearchWithoutLog()

	completionList := filterOutKeywordSuggestions(search.BuildCompletionList(
		context.CursorContext{Position: position, DocURI: "registry.c3"},
		&state.state,
	))

	assertCompletionLabels(t, completionList, "TRANSFORM", "ComponentType.TRANSFORM")
	assertCompletionKind(t, completionList, "TRANSFORM", protocol.CompletionItemKindEnumMember)
	assertCompletionKind(t, completionList, "ComponentType.TRANSFORM", protocol.CompletionItemKindEnumMember)
	assertCompletionLabelMissing(t, completionList, "Component.TRANSFORM")
}

func TestBuildCompletionList_enumMembersUseExpectedMacroArgumentType(t *testing.T) {
	state := NewTestState()
	_, position := registerDuplicateEnumCallFixture(&state, duplicateEnumRegistrySource(
		"	r.add_component(VE|||, e);",
	))
	search := NewSearchWithoutLog()

	completionList := filterOutKeywordSuggestions(search.BuildCompletionList(
		context.CursorContext{Position: position, DocURI: "registry.c3"},
		&state.state,
	))

	assertCompletionLabels(t, completionList, "VELOCITY", "ComponentType.VELOCITY")
	assertCompletionKind(t, completionList, "VELOCITY", protocol.CompletionItemKindEnumMember)
	assertCompletionKind(t, completionList, "ComponentType.VELOCITY", protocol.CompletionItemKindEnumMember)
	assertCompletionLabelMissing(t, completionList, "Component.VELOCITY")
}

func TestBuildCompletionList_enumMembersUseExpectedReceiverMacroArgumentType(t *testing.T) {
	state := NewTestState()
	_, position := registerSystemEnumCallFixture(&state,
		"	movement_system.require_component(Com|||);",
	)
	search := NewSearchWithoutLog()

	completionList := filterOutKeywordSuggestions(search.BuildCompletionList(
		context.CursorContext{Position: position, DocURI: "system.c3"},
		&state.state,
	))

	assertCompletionLabels(t, completionList, "ComponentType.TRANSFORM", "ComponentType.VELOCITY")
	assertCompletionKind(t, completionList, "ComponentType.TRANSFORM", protocol.CompletionItemKindEnumMember)
	assertCompletionKind(t, completionList, "ComponentType.VELOCITY", protocol.CompletionItemKindEnumMember)
	assertCompletionLabelMissing(t, completionList, "Component.TRANSFORM")

	qualifiedItem := requireCompletionItem(t, completionList, "ComponentType.TRANSFORM")
	require.NotNil(t, qualifiedItem.FilterText)
	assert.Equal(t, "ComponentType.TRANSFORM", *qualifiedItem.FilterText)
}

func TestBuildCompletionList_enumMembersUseExpectedReceiverMacroArgumentTypeAfterUnfinishedCall(t *testing.T) {
	state := NewTestState()
	_, position := registerSystemEnumCallFixture(&state, `	movement_system.require_component(
	movement_system.require_component(Com|||)`)
	search := NewSearchWithoutLog()

	completionList := filterOutKeywordSuggestions(search.BuildCompletionList(
		context.CursorContext{Position: position, DocURI: "system.c3"},
		&state.state,
	))

	assertCompletionLabels(t, completionList, "ComponentType.TRANSFORM", "ComponentType.VELOCITY")
	assertCompletionKind(t, completionList, "ComponentType.TRANSFORM", protocol.CompletionItemKindEnumMember)
	assertCompletionKind(t, completionList, "ComponentType.VELOCITY", protocol.CompletionItemKindEnumMember)
}

func TestBuildCompletionList_enumMembersCompleteExpectedReceiverMacroQualifiedPrefix(t *testing.T) {
	state := NewTestState()
	_, position := registerSystemEnumCallFixture(&state,
		"	movement_system.require_component(ComponentType.|||);",
	)
	search := NewSearchWithoutLog()

	completionList := filterOutKeywordSuggestions(search.BuildCompletionList(
		context.CursorContext{Position: position, DocURI: "system.c3", CompletionTrigger: "."},
		&state.state,
	))

	assertCompletionLabels(t, completionList, "TRANSFORM", "VELOCITY")
	assertCompletionKind(t, completionList, "TRANSFORM", protocol.CompletionItemKindEnumMember)
	assertCompletionKind(t, completionList, "VELOCITY", protocol.CompletionItemKindEnumMember)
	assertCompletionLabelMissing(t, completionList, "ComponentType.TRANSFORM")
}

func TestBuildCompletionList_dotTriggerOnMacroEnumArgumentSuggestsAssociatedValues(t *testing.T) {
	state := NewTestState()
	search := NewSearchWithoutLog()

	state.registerDoc("component.c3", `module ge2d::components;

enum ComponentType : int (bool initialized, typeid linked_type)
{
	TRANSFORM  { false, TransformComponent::typeid },
	VELOCITY   { false, VelocityComponent::typeid },
	RIGID_BODY { false, RigidBodyComponent::typeid },
}
`)

	entitySource, position := parseBodyWithCursor(`module ge2d::ecs;

import ge2d::components;

struct Entity
{
	int id;
}

macro void? Entity.add_component(&self, ComponentType $component_type, args...)
{
	var $Type = $Typefrom($component_type.|||)
}
`)
	state.registerDoc("entity.c3", entitySource)

	completionList := filterOutKeywordSuggestions(search.BuildCompletionList(
		context.CursorContext{Position: position, DocURI: "entity.c3", CompletionTrigger: "."},
		&state.state,
	))

	assertCompletionLabels(t, completionList, "initialized", "linked_type", "TRANSFORM", "VELOCITY", "RIGID_BODY")
	assertCompletionKind(t, completionList, "initialized", protocol.CompletionItemKindVariable)
	assertCompletionKind(t, completionList, "linked_type", protocol.CompletionItemKindVariable)
	assertCompletionKind(t, completionList, "TRANSFORM", protocol.CompletionItemKindEnumMember)
	assertCompletionKind(t, completionList, "VELOCITY", protocol.CompletionItemKindEnumMember)
	assertCompletionKind(t, completionList, "RIGID_BODY", protocol.CompletionItemKindEnumMember)
}

func TestPatchBrokenSeparatorsInRangeOnlyPatchesContainingRange(t *testing.T) {
	source := "module app;\nfn void first() {\n	a.\n}\nfn void second() {\n	b.\n}\n"
	secondRange := symbols.NewRange(4, 0, 6, 1)
	cursorOffset := strings.Index(source, "b.") + len("b.")

	modified, _, ok := patchBrokenSeparatorsInRange(source, secondRange, cursorOffset)

	require.True(t, ok)
	assert.Contains(t, modified, "	a.\n")
	assert.Contains(t, modified, "	b._z;\n")
}

func TestBuildCompletionList_struct_bare_dot_various_contexts(t *testing.T) {
	// Test dot-completion in every common context where a user might type "c."
	// without a semicolon yet (the realistic "typing" scenario).
	cases := []struct {
		name string
		body string
	}{
		// Basic cases
		{"bare statement c.;",
			`struct Color { int r; int g; int b; }
			fn void main() {
				Color c;
				c.|||;
			}`},
		{"bare statement c. (no semicolon)",
			`struct Color { int r; int g; int b; }
			fn void main() {
				Color c;
				c.|||
			}`},

		// After = (assignment)
		{"after = with semicolon",
			`struct Color { int r; int g; int b; }
			fn void main() {
				Color c;
				int a = c.|||;
			}`},
		{"after = without semicolon",
			`struct Color { int r; int g; int b; }
			fn void main() {
				Color c;
				int a = c.|||
			}`},

		// Inside function call arguments
		{"inside function call: foo(c.",
			`struct Color { int r; int g; int b; }
			fn void foo(int x) {}
			fn void main() {
				Color c;
				foo(c.|||
			}`},
		{"inside function call with semicolon: foo(c.);",
			`struct Color { int r; int g; int b; }
			fn void foo(int x) {}
			fn void main() {
				Color c;
				foo(c.|||);
			}`},
		{"inside function call after comma: foo(1, c.",
			`struct Color { int r; int g; int b; }
			fn void foo(int x, int y) {}
			fn void main() {
				Color c;
				foo(1, c.|||
			}`},

		// Return statement
		{"return c. (no semicolon)",
			`struct Color { int r; int g; int b; }
			fn int main() {
				Color c;
				return c.|||
			}`},
		{"return c.; (with semicolon)",
			`struct Color { int r; int g; int b; }
			fn int main() {
				Color c;
				return c.|||;
			}`},

		// Inside if condition
		{"inside if condition: if (c.)",
			`struct Color { int r; int g; int b; }
			fn void main() {
				Color c;
				if (c.|||) {}
			}`},

		// Inside while condition
		{"inside while condition: while (c.)",
			`struct Color { int r; int g; int b; }
			fn void main() {
				Color c;
				while (c.|||) {}
			}`},

		// Array index
		{"inside array index: arr[c.]",
			`struct Color { int r; int g; int b; }
			fn void main() {
				Color c;
				int[4] arr;
				arr[c.|||];
			}`},

		// After + operator
		{"after + operator: 1 + c.",
			`struct Color { int r; int g; int b; }
			fn void main() {
				Color c;
				int a = 1 + c.|||
			}`},

		// Chained: c.r + c.
		{"after chain expression: c.r + c.",
			`struct Color { int r; int g; int b; }
			fn void main() {
				Color c;
				int a = c.r + c.|||
			}`},

		// After comparison
		{"after comparison: a == c.",
			`struct Color { int r; int g; int b; }
			fn void main() {
				Color c;
				int a;
				bool x = a == c.|||
			}`},

		// Nested in ternary
		{"in ternary: true ? c. : 0",
			`struct Color { int r; int g; int b; }
			fn void main() {
				Color c;
				int a = true ? c.||| : 0;
			}`},
	}

	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			completionList := CompleteAtCursor(tt.body)
			completionList = filterOutKeywordSuggestions(completionList)
			t.Logf("Got %d items:", len(completionList))
			for _, item := range completionList {
				t.Logf("  - %s", item.Label)
			}

			expectedNames := map[string]bool{"r": false, "g": false, "b": false}
			for _, item := range completionList {
				if _, ok := expectedNames[item.Label]; ok {
					expectedNames[item.Label] = true
				}
			}
			for name, found := range expectedNames {
				assert.True(t, found, "Expected member '%s' in completion list", name)
			}
		})
	}
}

func TestBuildCompletionList_struct_dot_inside_nested_blocks(t *testing.T) {
	// Variables declared inside nested blocks (while, for, if, etc.)
	// must be found by the parser and available for dot-completion.
	cases := []struct {
		name string
		body string
	}{
		{"variable declared inside while block",
			`struct Page { int data; int flags; }
			fn void main() {
				int i = 0;
				while (i < 10) {
					Page p;
					p.|||;
				}
			}`},
		{"variable declared inside for block",
			`struct Page { int data; int flags; }
			fn void main() {
				for (int i = 0; i < 10; i++) {
					Page p;
					p.|||;
				}
			}`},
		{"variable declared inside if block",
			`struct Page { int data; int flags; }
			fn void main() {
				if (true) {
					Page p;
					p.|||;
				}
			}`},
		{"variable declared inside else block",
			`struct Page { int data; int flags; }
			fn void main() {
				if (false) {
				} else {
					Page p;
					p.|||;
				}
			}`},
		{"variable declared 2 levels deep (while > if)",
			`struct Page { int data; int flags; }
			fn void main() {
				while (true) {
					if (true) {
						Page p;
						p.|||;
					}
				}
			}`},
		{"bare dot without semicolon inside while block",
			`struct Page { int data; int flags; }
			fn void main() {
				while (true) {
					Page p;
					p.|||
				}
			}`},
	}

	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			completionList := CompleteAtCursor(tt.body)
			completionList = filterOutKeywordSuggestions(completionList)
			t.Logf("Got %d items:", len(completionList))
			for _, item := range completionList {
				t.Logf("  - %s", item.Label)
			}

			expectedNames := map[string]bool{"data": false, "flags": false}
			for _, item := range completionList {
				if _, ok := expectedNames[item.Label]; ok {
					expectedNames[item.Label] = true
				}
			}
			for name, found := range expectedNames {
				assert.True(t, found, "Expected member '%s' in completion list", name)
			}
		})
	}
}

func TestBuildCompletionList_struct_bare_dot_with_other_errors_in_file(t *testing.T) {
	// When the file has other broken lines (like an incomplete "pool." on a
	// different line), tree-sitter's error recovery can swallow the entire
	// function body into an ERROR node, hiding variable declarations.
	// The placeholder workaround must fix ALL bare dots, not just the one at cursor.
	cases := []struct {
		name string
		body string
	}{
		{"bare dot on earlier line, cursor on later bare dot",
			`struct Pool { int x; int y; int z; }
			fn void Pool.init(Pool* self, int n) {}
			fn void Pool.clean_pool(Pool* self) {}
			fn int main() {
				Pool pool;
				pool.init(3);
				defer pool.clean_pool();
				pool.
				int a = pool.|||;
				return 0;
			}`},
		{"bare dot on earlier line, cursor on bare dot without semicolon",
			`struct Pool { int x; int y; int z; }
			fn void Pool.init(Pool* self, int n) {}
			fn void Pool.clean_pool(Pool* self) {}
			fn int main() {
				Pool pool;
				pool.init(3);
				defer pool.clean_pool();
				pool.
				int b = pool.|||
				return 0;
			}`},
		{"multiple bare dots in file, cursor on the first one",
			`struct Pool { int x; int y; int z; }
			fn int main() {
				Pool pool;
				pool.|||
				int a = pool.;
				int b = pool.
				return 0;
			}`},
		{"bare dot without semicolon on earlier line, cursor on line with semicolon",
			`struct Pool { int x; int y; int z; }
			fn int main() {
				Pool pool;
				pool.
				int a = pool.|||;
				return 0;
			}`},
		{"valid code after bare dot line",
			`struct Pool { int x; int y; int z; }
			fn void Pool.do_thing(Pool* self) {}
			fn int main() {
				Pool pool;
				pool.
				pool.do_thing();
				pool.|||
				return 0;
			}`},
	}

	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			completionList := CompleteAtCursor(tt.body)
			completionList = filterOutKeywordSuggestions(completionList)
			t.Logf("Got %d items:", len(completionList))
			for _, item := range completionList {
				t.Logf("  - %s", item.Label)
			}

			expectedNames := map[string]bool{"x": false, "y": false, "z": false}
			for _, item := range completionList {
				if _, ok := expectedNames[item.Label]; ok {
					expectedNames[item.Label] = true
				}
			}
			for name, found := range expectedNames {
				assert.True(t, found, "Expected member '%s' in completion list", name)
			}
		})
	}
}

func TestPatchBrokenSeparators(t *testing.T) {
	cases := []struct {
		name           string
		source         string
		cursorOffset   int // cursor is right after the trigger separator
		expectedSource string
		expectedOffset int
	}{
		// --- Bare dots ---
		{
			"bare dot with semicolon, cursor at dot",
			"c.;", 2,
			"c._z;", 2,
		},
		{
			"bare dot at EOF, cursor at dot",
			"c.", 2,
			"c._z;", 2,
		},
		{
			"bare dot before newline, cursor at dot",
			"c.\nfoo;", 2,
			"c._z;\nfoo;", 2,
		},
		{
			"dot with identifier is not patched",
			"c.foo;", 2,
			"c.foo;", 2,
		},
		{
			"method declaration dot is not patched",
			"fn void Pool.init() {}", 13,
			"fn void Pool.init() {}", 13,
		},
		{
			"bare dot on earlier line shifts cursor on later line",
			// "a.\nb." cursor after second dot (offset 4)
			"a.\nb.", 4,
			"a._z;\nb._z;", 7,
			// a._z;\n = 6 bytes before b, cursor was at 4, shift +3 from first patch
		},
		{
			"multiple bare dots before cursor",
			// "a.\nb.\nc." cursor after third dot (offset 7)
			"a.\nb.\nc.", 7,
			"a._z;\nb._z;\nc._z;", 13,
		},
		{
			"assignment with bare dot and semicolon",
			"int x = a.;", 10,
			"int x = a._z;", 10,
		},
		{
			"assignment with bare dot, no semicolon before newline",
			"int x = a.\nreturn;", 10,
			"int x = a._z;\nreturn;", 10,
		},
		{
			"dot after closing paren",
			"foo().\nbar;", 6,
			"foo()._z;\nbar;", 6,
		},
		{
			"float literal is not patched",
			"3.14", 2,
			"3.14", 2,
		},
		{
			"cursor after earlier bare dot, later dot also patched",
			// "a.\nb.foo;" cursor after first dot (offset 2)
			"a.\nb.foo;", 2,
			"a._z;\nb.foo;", 2,
		},

		// --- Bare :: ---
		{
			"bare :: with semicolon, cursor at ::",
			"mod::;", 5,
			"mod::_z;", 5,
		},
		{
			"bare :: at EOF, cursor at ::",
			"mod::", 5,
			"mod::_z;", 5,
		},
		{
			"bare :: before newline, cursor at ::",
			"mod::\nfoo;", 5,
			"mod::_z;\nfoo;", 5,
		},
		{
			":: with identifier is not patched",
			"mod::func;", 5,
			"mod::func;", 5,
		},
		{
			"bare :: on earlier line shifts cursor",
			"mod::\nother::", 12,
			"mod::_z;\nother::_z;", 15,
		},

		// --- Unclosed parentheses ---
		{
			"bare dot inside unclosed paren, end of line",
			"bar(c.\nreturn;", 6,
			"bar(c._z);\nreturn;", 6,
		},
		{
			"bare dot inside unclosed paren at EOF",
			"bar(c.", 6,
			"bar(c._z);", 6,
		},
		{
			"bare dot inside unclosed paren with semicolon already",
			"bar(c.);", 6,
			"bar(c._z);", 6,
		},
		{
			"bare dot inside nested parens, end of line",
			"foo(bar(c.\nreturn;", 10,
			"foo(bar(c._z));\nreturn;", 10,
		},
		{
			"bare dot inside paren on earlier line shifts cursor",
			"bar(a.\nx.", 8,
			"bar(a._z);\nx._z;", 12,
		},
	}

	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			result, newOffset := patchBrokenSeparators(tt.source, tt.cursorOffset)
			assert.Equal(t, tt.expectedSource, result, "patched source mismatch")
			assert.Equal(t, tt.expectedOffset, newOffset, "adjusted cursor offset mismatch")
		})
	}
}

func TestPatchIncompleteStatementAtCursor(t *testing.T) {
	cases := []struct {
		name           string
		source         string
		expectedSource string
		shouldPatch    bool
	}{
		{
			name:           "unclosed function call argument",
			source:         "defer catch sdl::destroyWindow(windo|||\nRenderer* renderer;",
			expectedSource: "defer catch sdl::destroyWindow(windo);\nRenderer* renderer;",
			shouldPatch:    true,
		},
		{
			name:           "closed function call without semicolon",
			source:         "defer catch sdl::destroyWindow(windo)|||\nRenderer* renderer;",
			expectedSource: "defer catch sdl::destroyWindow(windo);\nRenderer* renderer;",
			shouldPatch:    true,
		},
		{
			name:           "already terminated statement",
			source:         "defer catch sdl::destroyWindow(window);|||\nRenderer* renderer;",
			expectedSource: "defer catch sdl::destroyWindow(window);\nRenderer* renderer;",
			shouldPatch:    false,
		},
		{
			name:           "parentheses inside string literal do not affect suffix",
			source:         "io::printf(\"(\", windo|||\nRenderer* renderer;",
			expectedSource: "io::printf(\"(\", windo);\nRenderer* renderer;",
			shouldPatch:    true,
		},
		{
			name:           "plain identifier prefix is terminated",
			source:         "windo|||\nRenderer* renderer;",
			expectedSource: "windo;\nRenderer* renderer;",
			shouldPatch:    true,
		},
		{
			name:           "compile-time type prefix is normalized and terminated",
			source:         "$T|||\nRenderer* renderer;",
			expectedSource: "_T;\nRenderer* renderer;",
			shouldPatch:    true,
		},
		{
			name:           "compile-time type prefix inside call is normalized",
			source:         "component_type_id($T|||)\nRenderer* renderer;",
			expectedSource: "component_type_id(_T);\nRenderer* renderer;",
			shouldPatch:    true,
		},
	}

	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			source, position := parseBodyWithCursor(tt.source)
			result, ok := patchIncompleteStatementAtCursor(source, position.IndexIn(source))

			assert.Equal(t, tt.shouldPatch, ok)
			if tt.shouldPatch {
				assert.Equal(t, tt.expectedSource, result)
			} else {
				assert.Equal(t, "", result)
			}
		})
	}
}

func TestBuildCompletionList_unclosed_paren_with_following_statements(t *testing.T) {
	cases := []struct {
		name string
		body string
	}{
		{"fn void, no following statement",
			`struct Foo { int x; }
			fn void bar(int a) {}
			fn void main() {
				Foo foo;
				bar(foo.|||
			}`},
		{"fn int, with return after",
			`struct Foo { int x; }
			fn void bar(int a) {}
			fn int main() {
				Foo foo;
				bar(foo.|||
				return 0;
			}`},
		{"fn void, with extra statement after",
			`struct Foo { int x; }
			fn void bar(int a) {}
			fn void main() {
				Foo foo;
				bar(foo.|||
				int y = 1;
			}`},
	}

	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			completionList := CompleteAtCursor(tt.body)
			completionList = filterOutKeywordSuggestions(completionList)
			t.Logf("Got %d items:", len(completionList))
			for _, item := range completionList {
				t.Logf("  - %s", item.Label)
			}
			assert.True(t, len(completionList) >= 1, "Expected at least 1 completion (x), got %d", len(completionList))
		})
	}
}
