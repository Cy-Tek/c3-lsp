package symbols

import (
	"cmp"
	"slices"
)

// CompareRangesByStart orders ranges by their starting source position.
//
// This comparison is intentionally limited to the start line and character
// because symbol lists use it to present declarations in the same order a user
// reads the file. End positions are not part of the ordering invariant.
func CompareRangesByStart(a Range, b Range) int {
	if byLine := cmp.Compare(a.Start.Line, b.Start.Line); byLine != 0 {
		return byLine
	}

	return cmp.Compare(a.Start.Character, b.Start.Character)
}

// SortIndexablesByRange returns a copy of indexables ordered by source start.
//
// Callers receive a new slice so parser-owned child and nested-scope ordering
// remains untouched while UI-facing views such as document symbols and
// workspace symbols can share deterministic source ordering.
func SortIndexablesByRange(indexables []Indexable) []Indexable {
	sorted := append([]Indexable(nil), indexables...)
	slices.SortFunc(sorted, func(a Indexable, b Indexable) int {
		return CompareRangesByStart(a.GetDocumentRange(), b.GetDocumentRange())
	})

	return sorted
}

// SortModulesByRange returns a copy of modules ordered by source start.
//
// Modules are sorted separately from general Indexable values so callers do not
// need to allocate an intermediate interface slice when working with
// UnitModules.Modules().
func SortModulesByRange(modules []*Module) []*Module {
	sorted := append([]*Module(nil), modules...)
	slices.SortFunc(sorted, func(a *Module, b *Module) int {
		return CompareRangesByStart(a.GetDocumentRange(), b.GetDocumentRange())
	})

	return sorted
}
