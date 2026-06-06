package search

import (
	"regexp"
	"strings"

	l "github.com/pherrymason/c3-lsp/internal/lsp/project_state"
	"github.com/pherrymason/c3-lsp/pkg/document"
	"github.com/pherrymason/c3-lsp/pkg/document/sourcecode"
	"github.com/pherrymason/c3-lsp/pkg/option"
	"github.com/pherrymason/c3-lsp/pkg/symbols"
)

// lexicalReceiverTypeForBareAccess finds the declared type of a simple local
// receiver used in a bare member-access completion such as `value.`.
//
// This deliberately stays narrow: it scans only text before the cursor and only
// recognizes obvious C3 local declarations where the receiver identifier is the
// declared name, plus method `self` parameters whose type is carried by the
// method receiver. It is a recovery seam for incomplete-code states where parser
// symbol extraction has lost function-local variables; ambiguous cases return
// None so callers can fall back to parser-backed lookup.
func lexicalReceiverTypeForBareAccess(doc *document.Document, cursorPos symbols.Position, receiver string) option.Option[string] {
	if receiver == "" {
		return option.None[string]()
	}

	cursorOffset := cursorPos.IndexIn(doc.SourceCode.Text)
	if cursorOffset <= 0 || cursorOffset > len(doc.SourceCode.Text) {
		return option.None[string]()
	}

	beforeCursor := doc.SourceCode.Text[:cursorOffset]
	if receiver == "self" {
		if receiverType := lexicalSelfReceiverTypeForBareAccess(beforeCursor); receiverType.IsSome() {
			return receiverType
		}
	}

	declarationPattern := regexp.MustCompile(`(?m)([A-Za-z_$][A-Za-z0-9_$]*(?:::[A-Za-z_$][A-Za-z0-9_$]*)?(?:\s*[\*\?])?)\s+` + regexp.QuoteMeta(receiver) + `\s*(?:[=;,)])`)
	matches := declarationPattern.FindAllStringSubmatch(beforeCursor, -1)
	if len(matches) == 0 {
		return option.None[string]()
	}

	typeName := strings.TrimSpace(matches[len(matches)-1][1])
	typeName = strings.TrimRight(typeName, "*?")
	if typeName == "" {
		return option.None[string]()
	}

	return option.Some(typeName)
}

// lexicalSelfReceiverTypeForBareAccess finds the receiver type from the nearest
// method declaration before a bare `self.` completion. Method parameters may be
// written as `&self`, so there is no local `Type self` declaration for the
// ordinary lexical declaration scan to find; the type lives in `Type.method`.
func lexicalSelfReceiverTypeForBareAccess(beforeCursor string) option.Option[string] {
	methodPattern := regexp.MustCompile(`(?ms)(?:^|\n)\s*(?:fn|macro)\s+[^{;\n]*?([A-Za-z_$][A-Za-z0-9_$]*(?:::[A-Za-z_$][A-Za-z0-9_$]*)?(?:\s*[\*\?])?)\s*\.\s*[@$#]?[A-Za-z_$][A-Za-z0-9_$]*\s*\([^)]*(?:&\s*)?self(?:\s*[,)]|$)`)
	matches := methodPattern.FindAllStringSubmatch(beforeCursor, -1)
	if len(matches) == 0 {
		return option.None[string]()
	}

	typeName := strings.TrimSpace(matches[len(matches)-1][1])
	typeName = strings.TrimRight(typeName, "*?")
	if typeName == "" {
		return option.None[string]()
	}

	return option.Some(typeName)
}

// lexicalReceiverIndexableForBareAccess resolves a simple textual receiver type
// into the indexed type declaration used by member/method completion.
//
// It is intentionally used only after parser-backed lookup failed for a bare dot.
// That keeps normal completion behavior parser-driven while giving incomplete
// control-flow bodies a cheap rescue path before speculative parsing.
func (s *Search) lexicalReceiverIndexableForBareAccess(
	doc *document.Document,
	cursorPos symbols.Position,
	state *l.ProjectState,
	symbolInPosition sourcecode.Word,
) option.Option[symbols.Indexable] {
	if !symbolInPosition.IsSeparator() || !symbolInPosition.HasAccessPath() {
		return option.None[symbols.Indexable]()
	}

	receiver := symbolInPosition.PrevAccessPath().Text()
	receiverType := lexicalReceiverTypeForBareAccess(doc, cursorPos, receiver)
	if receiverType.IsNone() {
		return option.None[symbols.Indexable]()
	}

	for _, fqn := range lexicalReceiverTypeCandidates(receiverType.Get(), doc.URI, cursorPos, state) {
		matches := state.SearchByFQN(fqn)
		if len(matches) > 0 {
			return option.Some(matches[0])
		}
	}

	return option.None[symbols.Indexable]()
}

// lexicalReceiverTypeCandidates returns FQN candidates for a textual type found
// by lexicalReceiverTypeForBareAccess, ordered from most explicit to most local.
func lexicalReceiverTypeCandidates(typeName string, docId string, cursorPos symbols.Position, state *l.ProjectState) []string {
	candidates := []string{typeName}
	if currentModule := currentModuleAtPosition(docId, cursorPos, state); currentModule.IsSome() {
		module := currentModule.Get()
		modulePath := module.GetModuleString()
		if modulePath != "" {
			candidates = append(candidates, modulePath+"::"+typeName)
		}

		for _, importedModule := range module.Imports {
			if !strings.Contains(typeName, "::") {
				candidates = append(candidates, importedModule+"::"+typeName)
				continue
			}

			importLeaf := importedModule
			if strings.Contains(importLeaf, "::") {
				importLeaf = importLeaf[strings.LastIndex(importLeaf, "::")+2:]
			}
			if strings.HasPrefix(typeName, importLeaf+"::") {
				candidates = append(candidates, importedModule+strings.TrimPrefix(typeName, importLeaf))
			}
		}
	}

	candidates = append(candidates, lexicalReceiverProjectQualifiedCandidates(typeName, state)...)

	return candidates
}

// lexicalReceiverProjectQualifiedCandidates expands a partially-qualified type
// such as `event::Event` against known project modules like `sdl3::event`. This
// is a fallback for incomplete parses where the current module/import range no
// longer contains the cursor, so currentModuleAtPosition cannot recover imports.
func lexicalReceiverProjectQualifiedCandidates(typeName string, state *l.ProjectState) []string {
	candidates := []string{}
	if !strings.Contains(typeName, "::") {
		for _, unitModules := range state.GetAllUnitModules() {
			for _, module := range unitModules.Modules() {
				modulePath := module.GetModuleString()
				if modulePath != "" {
					candidates = append(candidates, modulePath+"::"+typeName)
				}
			}
		}
		return candidates
	}

	firstSeparator := strings.Index(typeName, "::")
	moduleLeaf := typeName[:firstSeparator]
	typeSuffix := typeName[firstSeparator:]
	for _, unitModules := range state.GetAllUnitModules() {
		for _, module := range unitModules.Modules() {
			modulePath := module.GetModuleString()
			if modulePath == moduleLeaf || strings.HasSuffix(modulePath, "::"+moduleLeaf) {
				candidates = append(candidates, modulePath+typeSuffix)
			}
		}
	}

	return candidates
}
