package search

import (
	"strings"

	"github.com/pherrymason/c3-lsp/internal/lsp/project_state"
	"github.com/pherrymason/c3-lsp/internal/lsp/search_params"
	"github.com/pherrymason/c3-lsp/pkg/document/sourcecode"
	"github.com/pherrymason/c3-lsp/pkg/option"
	"github.com/pherrymason/c3-lsp/pkg/symbols"
)

// If `true`, this indexable is a type, and so one can access its parent type's (itself)
// associated members, as well as methods.
// If `false`, this indexable is a variable or similar, so its parent type is distinct
// from the indexable itself, therefore only methods can be accessed.
func canReadMembersOf(s symbols.Indexable) bool {
	switch s.(type) {

	// Theoretically, a 'distinct' cannot have members, and in fact any type obtained
	// from a distinct cannot have its members accessed, but, for consistency, we
	// specify 'true' here to indicate that we're handling a type, not some instance.
	case *symbols.Struct, *symbols.Bitstruct, *symbols.Enum, *symbols.ConstDef, *symbols.Fault, *symbols.Distinct:
		return true
	case *symbols.Def:
		// If Def resolves to a type, it can receive its members.
		return s.(*symbols.Def).ResolvesToType()
	default:
		return false
	}
}

// Search for a method for 'parentTypeName' given a symbol to search.
//
// Returns updated search parameters to progress the search, as well as
// the search result.
func (s *Search) findMethod(
	parentTypeName string,
	searchingSymbol sourcecode.Word,
	docId option.Option[string],
	searchParams search_params.SearchParams,
	projState *project_state.ProjectState,
	debugger FindDebugger,
) (search_params.SearchParams, SearchResult) {
	// Search in methods
	methodSymbol := sourcecode.NewWord(parentTypeName+"."+searchingSymbol.Text(), searchingSymbol.TextRange())
	iterSearch := search_params.NewSearchParamsBuilder().
		WithSymbolWord(methodSymbol).
		WithDocId(docId.Get()).
		WithContextModuleName(searchParams.ModuleInCursor()).
		WithScopeMode(search_params.InModuleRoot).
		Build()

	return iterSearch, s.findClosestSymbolDeclaration(iterSearch, projState, debugger.goIn())
}

func (s *Search) findInParentSymbols(searchParams search_params.SearchParams, projState *project_state.ProjectState, debugger FindDebugger) SearchResult {
	accessPath := searchParams.GetFullAccessPath()
	state := NewFindParentState(accessPath)
	trackedModules := searchParams.TrackTraversedModules()
	searchResult := NewSearchResult(trackedModules)
	symbolsHierarchy := []symbols.Indexable{}

	docId := searchParams.DocId()
	iterSearch := search_params.NewSearchParamsBuilder().
		WithSymbolWord(accessPath[0]).
		WithDocId(docId.Get()).
		WithContextModuleName(searchParams.ModuleInCursor()).
		WithScopeMode(search_params.InScope).
		Build()

	result := s.findClosestSymbolDeclaration(iterSearch, projState, debugger.goIn())
	if result.IsNone() {
		if lexicalVariable := s.lexicalLocalVariableDeclarationForBareIdentifier(
			projState.GetDocument(docId.Get()),
			searchParams.SymbolPosition(),
			projState,
			accessPath[0].Text(),
		); lexicalVariable.IsSome() {
			result.Set(lexicalVariable.Get())
		} else {
			return result
		}
	}

	elm := result.Get()
	protection := 0
	membersReadable := true

	// Indicates whether the current iteration is inspecting an element which was
	// transformed from a distinct into its base type. When this happens, enum
	// and fault constants cannot be accessed; in addition, if the distinct is
	// not inline, methods also cannot be accessed.
	fromDistinct := NotFromDistinct

	for {
		if protection > 500 {
			return searchResult
		}
		protection++

		// Check for readable members before converting the element from a variable
		// to its parent type, so we can know whether we were originally searching
		// a variable, from which we cannot read members (enum values and fault
		// constants).
		membersReadable = canReadMembersOf(elm)

		// An element came from walking into a distinct only if a distinct was found
		// in the type resolution loop below.
		fromDistinct = NotFromDistinct

		// This is used when type resolution is enough to fully resolve the parent type
		// for the current access path segment. Then, we skip to the next iteration,
		// resetting temporary variables accordingly.
		skip := false

		// Methods may become inaccessible due to distinct type casting
		methodsReadable := true

		// Resolve the element before inspecting it further.
		subprotection := 0
		for {
			if subprotection > 1000 {
				return searchResult
			}
			subprotection++

			distinct, isDistinct := elm.(*symbols.Distinct)

			if isDistinct && state.IsEnd() {
				// Don't convert distinct into its base type when there won't be any
				// further access to evaluate.
				break
			}

			// Possibly search for distinct methods, and if they aren't found, set whether
			// we are transforming from an inline or a non-inline distinct.
			// However, if we have already transformed from a non-inline distinct at some
			// point in a chain of distinct -> distinct -> ... -> distinct, then we
			// cannot access methods at all even if further distincts are inline, so
			// we keep the status as 'NonInlineDistinct' and don't search for methods.
			if isDistinct && fromDistinct != NonInlineDistinct {
				// Don't try to access methods if this distinct came from another distinct's
				// top-level type instead of an instance. Indeed, if `distinct1 -> distinct2`
				// and `distinct2.method()` exists, we cannot write `distinct1.method()`.
				if methodsReadable {
					// Check if we could be about to access a distinct's
					// own method. If so, don't resolve it to its inner type
					// and break out of type resolution.
					searchingSymbol := state.GetNextSymbol()
					newIterSearch, methodResult := s.findMethod(
						distinct.GetName(),
						searchingSymbol,
						docId,
						searchParams,
						projState,
						debugger,
					)

					if methodResult.IsSome() {
						iterSearch = newIterSearch
						elm = methodResult.Get()
						symbolsHierarchy = append(symbolsHierarchy, elm)
						state.Advance()

						// Skip type resolution entirely, found a method.
						// Skip the iteration in order to reset iteration variables.
						skip = true
						break
					}
				}

				// Let's try to access something under its base type by resolving.
				// The base methods are only available if the distinct is inline,
				// so we record whether or not we transformed from an inline distinct
				// in a variable. Still, non-inline distincts can access associated values
				// of enums and struct members, so we must keep searching.

				// Indicate to the new element that it was transformed from
				// a distinct of a certain kind.
				if distinct.IsInline() {
					fromDistinct = InlineDistinct

					// Methods on inline distincts are readable but only on instances,
					// not on the distinct top-level type, which it will be cast to.
					// For example, if there is a method 'Struct.receive(self)' and a
					// distinct 'distinct Abc = inline Struct;', then 'Abc.receive(...)' is not
					// valid, although if we have an instance 'Abc x = ...', then 'x.receive()'
					// is valid, as well as 'Struct.receive(x)', since the distinct is inline
					// and therefore freely casts into its base type.
					methodsReadable = methodsReadable && !membersReadable
				} else {
					fromDistinct = NonInlineDistinct
					methodsReadable = false
				}
			}

			definition, isDefinition := elm.(*symbols.Def)
			if isDefinition && state.IsEnd() {
				break
			}
			if isDefinition && !state.IsEnd() && methodsReadable && !membersReadable && fromDistinct != NonInlineDistinct {
				// Type aliases can define receiver methods on the alias name even when
				// their members come from the resolved target type. Try the alias
				// namespace before unwrapping the definition for member/base-method lookup.
				searchingSymbol := state.GetNextSymbol()
				newIterSearch, methodResult := s.findMethod(
					definition.GetName(),
					searchingSymbol,
					docId,
					searchParams,
					projState,
					debugger,
				)

				if methodResult.IsSome() {
					iterSearch = newIterSearch
					elm = methodResult.Get()
					symbolsHierarchy = append(symbolsHierarchy, elm)
					state.Advance()

					skip = true
					break
				}
			}

			if isDistinct || !isInspectable(elm) {
				symbolsHierarchy = appendResolutionContext(symbolsHierarchy, elm)
				elm = s.resolve(elm, docId.Get(), searchParams.ModuleInCursor(), projState, symbolsHierarchy, state.CurrentWord(), debugger)
				if elm == nil {
					return NewSearchResultEmptyWithTraversedModules(result.traversedModules)
				}
				symbolsHierarchy = appendResolutionContext(symbolsHierarchy, elm)
			} else {
				break
			}
		}

		if state.IsEnd() {
			break
		}

		if skip {
			continue
		}

		if state.GetNextSymbol().Text() == "[]" {
			indexedElement := s.indexedAccessElementValue(
				elm,
				state.GetNextSymbol(),
				docId.Get(),
				projState,
				symbolsHierarchy,
			)
			if indexedElement.IsNone() {
				return NewSearchResultEmpty(trackedModules)
			}

			elm = indexedElement.Get()
			symbolsHierarchy = append(symbolsHierarchy, elm)
			state.Advance()
			continue
		}

		// Here we can look inside elm
		switch elm.(type) {
		case *symbols.Enumerator:
			enumerator := elm.(*symbols.Enumerator)
			assocValues := enumerator.AssociatedValues
			searchingSymbol := state.GetNextSymbol()
			foundAssoc := false
			for i := 0; i < len(assocValues); i++ {
				if assocValues[i].GetName() == searchingSymbol.Text() {
					elm = &assocValues[i]
					symbolsHierarchy = append(symbolsHierarchy, elm)
					state.Advance()
					foundAssoc = true
					break
				}
			}

			if !foundAssoc {
				if !methodsReadable || enumerator.GetModuleString() == "" || enumerator.GetEnumName() == "" {
					// Methods inacessible from non-inline distincts that converted into this type
					// Also impossible to determine if we know nothing about the parent enum type
					return NewSearchResultEmpty(trackedModules)
				}

				// Search in methods
				// First get the enum
				enumSymbols := projState.SearchByFQN(enumerator.GetEnumFQN())
				if len(enumSymbols) > 0 {
					// Search the enum's methods
					newIterSearch, result := s.findMethod(
						enumSymbols[0].GetName(),
						searchingSymbol,
						docId,
						searchParams,
						projState,
						debugger,
					)
					if result.IsNone() {
						return NewSearchResultEmpty(trackedModules)
					}
					iterSearch = newIterSearch
					elm = result.Get()
					symbolsHierarchy = append(symbolsHierarchy, elm)
					state.Advance()
				}
			}

		case *symbols.FaultConstant:
			constant := elm.(*symbols.FaultConstant)

			if methodsReadable && constant.GetModuleString() != "" && constant.GetFaultName() != "" {
				// Search in methods
				// First get the fault
				faultSymbols := projState.SearchByFQN(constant.GetFaultFQN())
				if len(faultSymbols) > 0 {
					// Search the fault's methods
					searchingSymbol := state.GetNextSymbol()
					newIterSearch, result := s.findMethod(
						faultSymbols[0].GetName(),
						searchingSymbol,
						docId,
						searchParams,
						projState,
						debugger,
					)
					if result.IsNone() {
						return NewSearchResultEmpty(trackedModules)
					}
					iterSearch = newIterSearch
					elm = result.Get()
					symbolsHierarchy = append(symbolsHierarchy, elm)
					state.Advance()
				}
			} else {
				// Methods inaccessible.
				return NewSearchResultEmpty(trackedModules)
			}

		case *symbols.Enum:
			_enum := elm.(*symbols.Enum)
			foundMemberOrAssoc := false
			searchingSymbol := state.GetNextSymbol()

			// 'CoolEnum.VARIANT.VARIANT' is invalid (member not readable on member)
			// But 'CoolEnum.VARIANT' is ok, as well as 'AliasForEnum.VARIANT'.
			// However, cannot access 'DistinctEnum.VARIANT'.
			if membersReadable && fromDistinct == NotFromDistinct {
				enumerators := _enum.GetEnumerators()
				for i := 0; i < len(enumerators); i++ {
					if enumerators[i].GetName() == searchingSymbol.Text() {
						elm = enumerators[i]
						symbolsHierarchy = append(symbolsHierarchy, elm)
						state.Advance()
						foundMemberOrAssoc = true
						break
					}
				}
			} else if !membersReadable {
				// Members not readable => this is an instance, so we can read associated values.
				// This is always accessible, even when coming from distincts, so that is not checked.
				assocs := _enum.GetAssociatedValues()
				for i := 0; i < len(assocs); i++ {
					if assocs[i].GetName() == searchingSymbol.Text() {
						elm = &assocs[i]
						symbolsHierarchy = append(symbolsHierarchy, elm)
						state.Advance()
						foundMemberOrAssoc = true
						break
					}
				}
			}

			if !foundMemberOrAssoc {
				if !methodsReadable {
					return NewSearchResultEmpty(trackedModules)
				}

				// Search in methods
				newIterSearch, result := s.findMethod(
					_enum.GetName(),
					searchingSymbol,
					docId,
					searchParams,
					projState,
					debugger,
				)
				if result.IsNone() {
					return NewSearchResultEmpty(trackedModules)
				}
				iterSearch = newIterSearch
				elm = result.Get()
				symbolsHierarchy = append(symbolsHierarchy, elm)
				state.Advance()
			}

		case *symbols.Fault:
			fault := elm.(*symbols.Fault)
			searchingSymbol := state.GetNextSymbol()
			foundMember := false

			if membersReadable && fromDistinct == NotFromDistinct {
				constants := fault.GetConstants()
				for i := 0; i < len(constants); i++ {
					if constants[i].GetName() == searchingSymbol.Text() {
						elm = constants[i]
						symbolsHierarchy = append(symbolsHierarchy, elm)
						state.Advance()
						foundMember = true
						break
					}
				}
			}

			if !foundMember {
				if !methodsReadable {
					return NewSearchResultEmpty(trackedModules)
				}

				// Search in methods
				newIterSearch, result := s.findMethod(
					fault.GetName(),
					searchingSymbol,
					docId,
					searchParams,
					projState,
					debugger,
				)
				if result.IsNone() {
					return NewSearchResultEmpty(trackedModules)
				}
				iterSearch = newIterSearch
				elm = result.Get()
				symbolsHierarchy = append(symbolsHierarchy, elm)
				state.Advance()
			}

		case *symbols.ConstDef:
			constDef := elm.(*symbols.ConstDef)
			searchingSymbol := state.GetNextSymbol()
			foundMember := false

			if membersReadable && fromDistinct == NotFromDistinct {
				constants := constDef.GetConstants()
				for i := 0; i < len(constants); i++ {
					if constants[i].GetName() == searchingSymbol.Text() {
						elm = constants[i]
						symbolsHierarchy = append(symbolsHierarchy, elm)
						state.Advance()
						foundMember = true
						break
					}
				}
			}

			if !foundMember {
				return NewSearchResultEmpty(trackedModules)
			}

		case *symbols.Struct:
			strukt, _ := elm.(*symbols.Struct)
			members := strukt.GetMembers()
			searchingSymbol := state.GetNextSymbol()
			foundMember := false

			// Members are always readable when the parent type is struct
			// TODO: Maybe we should actually check for NOT membersReadable,
			// if anonymous substructs are found to not be usable anywhere
			// (Can't write methods for them, for example)
			for i := 0; i < len(members); i++ {
				if members[i].GetName() == searchingSymbol.Text() {
					member := members[i]
					if member.GetType().IsGenericArgument() {
						member = member.WithType(s.resolveType(*member.GetType(), symbolsHierarchy, projState))
					}
					elm = member
					symbolsHierarchy = append(symbolsHierarchy, elm)
					state.Advance()
					foundMember = true
					break
				}
			}

			if !foundMember && searchingSymbol.Text() == "len" && indexableHasBuiltinLen(strukt) {
				member := syntheticLenMember(strukt.GetModuleString(), docId.Get())
				elm = &member
				symbolsHierarchy = append(symbolsHierarchy, elm)
				state.Advance()
				foundMember = true
			}

			if !foundMember {
				if !methodsReadable {
					// Can't search further (methods inaccessible).
					return NewSearchResultEmpty(trackedModules)
				}

				// Search in methods
				newIterSearch, result := s.findMethod(
					strukt.GetName(),
					searchingSymbol,
					docId,
					searchParams,
					projState,
					debugger,
				)
				if result.IsNone() {
					return NewSearchResultEmpty(trackedModules)
				}
				iterSearch = newIterSearch
				elm = result.Get()
				if narrowed := s.narrowNodeAsCallReturn(elm, searchingSymbol, docId.Get(), projState); narrowed.IsSome() {
					elm = narrowed.Get()
				}
				symbolsHierarchy = append(symbolsHierarchy, elm)
				state.Advance()
			}

		case *symbols.Bitstruct:
			bitstruct := elm.(*symbols.Bitstruct)
			members := bitstruct.Members()
			searchingSymbol := state.GetNextSymbol()
			foundMember := false

			for i := 0; i < len(members); i++ {
				if members[i].GetName() == searchingSymbol.Text() {
					elm = members[i]
					symbolsHierarchy = append(symbolsHierarchy, elm)
					state.Advance()
					foundMember = true
					break
				}
			}

			if !foundMember {
				if !methodsReadable {
					return NewSearchResultEmpty(trackedModules)
				}

				newIterSearch, result := s.findMethod(
					bitstruct.GetName(),
					searchingSymbol,
					docId,
					searchParams,
					projState,
					debugger,
				)
				if result.IsNone() {
					return NewSearchResultEmpty(trackedModules)
				}
				iterSearch = newIterSearch
				elm = result.Get()
				symbolsHierarchy = append(symbolsHierarchy, elm)
				state.Advance()
			}
		}

		if state.IsEnd() {
			break
		}
	}
	searchResult.SetMembersReadable(membersReadable)
	searchResult.SetFromDistinct(fromDistinct)
	searchResult.Set(elm)

	return searchResult
}

// indexedAccessElementValue creates the synthetic value produced by indexing
// into parent.
//
// The rest of parent lookup expects every hop in an access path to be an
// Indexable, but `items[i]` has no declaration of its own. Representing the hop
// as a source-ranged variable named `[]` lets generic substitution and alias
// resolution continue through the same shared resolver path used for ordinary
// variables and fields.
func (s *Search) indexedAccessElementValue(
	parent symbols.Indexable,
	indexWord sourcecode.Word,
	docId string,
	projState *project_state.ProjectState,
	symbolsHierarchy []symbols.Indexable,
) option.Option[symbols.Indexable] {
	elementType := s.indexedAccessElementType(parent, projState, symbolsHierarchy)
	if elementType.IsNone() || elementType.Get().GetName() == "" {
		return option.None[symbols.Indexable]()
	}

	elementValue := symbols.NewVariable(
		"[]",
		elementType.Get(),
		parent.GetModuleString(),
		docId,
		indexWord.TextRange(),
		indexWord.TextRange(),
	)

	return option.Some[symbols.Indexable](&elementValue)
}

// indexedAccessElementType resolves the element type produced by indexing into
// parent.
//
// Operator overloads are authoritative because C3 containers may expose
// `@operator([])` with a return type that differs from their first generic
// argument. When no operator is indexed, the resolver falls back to the current
// semantic hierarchy so generic containers (`List{T}`) and native collection
// values (`T[]`) still expose their element type.
func (s *Search) indexedAccessElementType(
	parent symbols.Indexable,
	projState *project_state.ProjectState,
	symbolsHierarchy []symbols.Indexable,
) option.Option[symbols.Type] {
	if operatorType := s.indexOperatorReturnType(parent, projState, symbolsHierarchy); operatorType.IsSome() {
		return operatorType
	}

	for i := len(symbolsHierarchy) - 1; i >= 0; i-- {
		switch symbol := symbolsHierarchy[i].(type) {
		case *symbols.StructMember:
			if elementType := collectionElementTypeFromType(*symbol.GetType()); elementType.IsSome() {
				return elementType
			}
		case *symbols.Variable:
			if elementType := collectionElementTypeFromType(*symbol.GetType()); elementType.IsSome() {
				return elementType
			}
		case *symbols.Def:
			if symbol.ResolvesToType() {
				if elementType := collectionElementTypeFromType(*symbol.ResolvedType()); elementType.IsSome() {
					return elementType
				}
			}
		case *symbols.Distinct:
			if elementType := collectionElementTypeFromType(*symbol.GetBaseType()); elementType.IsSome() {
				return elementType
			}
		}
	}

	return option.None[symbols.Type]()
}

// indexOperatorReturnType finds the return type of parent's `@operator([])`
// receiver method, applying generic substitution in the same context that led
// to parent.
//
// This keeps `List{Signature}[i]` typed as `Signature` even though the indexed
// stdlib declaration returns its module generic parameter `Type`.
func (s *Search) indexOperatorReturnType(
	parent symbols.Indexable,
	projState *project_state.ProjectState,
	symbolsHierarchy []symbols.Indexable,
) option.Option[symbols.Type] {
	for _, receiver := range methodReceiverQueryNames(parent) {
		for _, fn := range projState.SearchReceiverMethods(receiver, "") {
			if !methodReceiverMatchesType(fn, parent) || !hasAttribute(fn, "@operator([])") {
				continue
			}

			resolutionContext := appendResolutionContext(symbolsHierarchy, fn)
			return option.Some(s.resolveType(*fn.GetReturnType(), resolutionContext, projState))
		}
	}

	return option.None[symbols.Type]()
}

// collectionElementTypeFromType returns the conventional indexed element type
// for generic containers and native C3 collection syntax.
//
// It is intentionally a fallback behind `@operator([])` so custom operator
// return types can override the container convention.
func collectionElementTypeFromType(sourceType symbols.Type) option.Option[symbols.Type] {
	if !sourceType.HasGenericArguments() && !sourceType.IsCollection() {
		return option.None[symbols.Type]()
	}

	return option.Some(sourceType.CollectionElementType())
}

// hasAttribute reports whether symbol carries the exact parser attribute text.
//
// Receiver functions expose operator overloads through their attributes rather
// than through a distinct symbol kind, so indexed access resolution uses this to
// identify `@operator([])` without coupling to Function directly.
func hasAttribute(symbol symbols.Indexable, attribute string) bool {
	attributed, ok := symbol.(interface{ GetAttributes() []string })
	if !ok {
		return false
	}

	for _, candidate := range attributed.GetAttributes() {
		if candidate == attribute {
			return true
		}
	}

	return false
}

func isInspectable(elm symbols.Indexable) bool {
	isInspectable := true
	switch elm.(type) {
	case *symbols.Variable, *symbols.Function, *symbols.StructMember, *symbols.Def:
		isInspectable = false
	}

	return isInspectable
}

// appendResolutionContext records the semantic chain that led to the current
// symbol while avoiding adjacent duplicates.
//
// Generic substitution in resolveType needs both sides of a hop: the concrete
// receiver, such as `List{Token} contract_tokens`, and the unresolved generic
// declaration currently being resolved, such as `fn Type? List.last(&self)`.
// Keeping that context in one ordered slice lets hover, definition, and
// completion reuse the same resolver behavior while avoiding mutation of the
// indexed project symbols.
func appendResolutionContext(hierarchy []symbols.Indexable, elm symbols.Indexable) []symbols.Indexable {
	if elm == nil {
		return hierarchy
	}
	if len(hierarchy) > 0 && hierarchy[len(hierarchy)-1] == elm {
		return hierarchy
	}

	return append(hierarchy, elm)
}

func (l *Search) resolve(elm symbols.Indexable, docId string, moduleName string, projState *project_state.ProjectState, symbolsHierarchy []symbols.Indexable, callWord sourcecode.Word, debugger FindDebugger) symbols.Indexable {
	var symbol sourcecode.Word
	var unresolvedType option.Option[symbols.Type]
	switch elm.(type) {
	case *symbols.Variable:
		variable, _ := elm.(*symbols.Variable)
		variable = l.resolveForeachVariableType(variable, projState.GetDocument(docId), projState, debugger)
		variable = l.resolveOptionalFlowVariableType(variable, projState.GetDocument(docId), projState, debugger)
		if variable.GetType().GetName() == "" {
			return nil
		}
		unresolvedType = option.Some(*variable.GetType())
		symbol = sourcecode.NewWord(variable.GetType().GetName(), variable.GetIdRange())
	case *symbols.StructMember:
		sm, _ := elm.(*symbols.StructMember)
		if sm.IsStruct() {
			// This is an inline struct definition, just return it
			return sm.Substruct().Get()
		} else {
			unresolvedType = option.Some(*sm.GetType())
			if sm.GetType().IsCollection() && sm.GetType().GetName() != "String" {
				if synthetic := syntheticInspectableTypeFor(*sm.GetType(), docId); synthetic.IsSome() {
					return synthetic.Get()
				}
			}
			symbol := projState.SearchByFQN(sm.GetType().GetFullQualifiedName())
			if len(symbol) > 0 {
				return symbol[0]
			} else {
				if synthetic := syntheticInspectableTypeFor(*sm.GetType(), docId); synthetic.IsSome() {
					return synthetic.Get()
				}
				return nil
				//panic(fmt.Sprintf("Could not resolve structmember symbol: %s, with query: %s", elm.GetName(), sm.GetType().GetFullQualifiedName()))
			}
		}

	case *symbols.Function:
		fun, _ := elm.(*symbols.Function)

		returnType := fun.GetReturnType()
		_type := *returnType
		if fun.FunctionType() == symbols.Macro && returnType.GetName() == "" {
			if inferredType := l.inferUntypedMacroReturnType(fun, projState); inferredType.IsSome() {
				_type = inferredType.Get()
			}
		}
		_type = l.resolveType(_type, symbolsHierarchy, projState)
		if substituted := substituteFunctionGenericReturnType(_type, fun, callWord); substituted.IsSome() {
			_type = substituted.Get()
		}

		unresolvedType = option.Some(_type)
		symbol = sourcecode.NewWord(_type.GetName(), fun.GetIdRange())

	case *symbols.Def:
		// Translate to the real symbol
		def := elm.(*symbols.Def)
		var query string
		if def.ResolvesToType() {
			resolvedType := *def.ResolvedType()
			unresolvedType = option.Some(resolvedType)
			query = resolvedType.GetFullQualifiedName()
			if synthetic := syntheticInspectableTypeForIndexable(def, docId); synthetic.IsSome() {
				return synthetic.Get()
			}
		} else {
			// ??? This was first version of this search
			query = def.GetModuleString() + "::" + def.GetResolvesTo()
		}

		symbols := projState.SearchByFQN(query)
		if len(symbols) > 0 {
			return symbols[0]
			// Do not advance state, we need to look inside
		}

	case *symbols.Distinct:
		// Translate to the real symbol
		distinct := elm.(*symbols.Distinct)
		query := distinct.GetBaseType().GetFullQualifiedName()
		if synthetic := syntheticInspectableTypeForIndexable(distinct, docId); synthetic.IsSome() {
			return synthetic.Get()
		}
		if synthetic := syntheticInspectableTypeFor(*distinct.GetBaseType(), docId); synthetic.IsSome() {
			return synthetic.Get()
		}

		symbols := projState.SearchByFQN(query)
		if len(symbols) > 0 {
			return symbols[0]
			// Do not advance state, we need to look inside
		}
	}

	iterSearch := search_params.NewSearchParamsBuilder().
		WithSymbolWord(symbol).
		WithDocId(docId).
		WithContextModuleName(moduleName).
		WithScopeMode(search_params.InModuleRoot).
		Build()

	found := l.findClosestSymbolDeclaration(iterSearch, projState, debugger.goIn())

	if found.IsNone() {
		if unresolvedType.IsSome() {
			if synthetic := syntheticInspectableTypeFor(unresolvedType.Get(), docId); synthetic.IsSome() {
				return synthetic.Get()
			}
		}
		return nil
		//panic(fmt.Sprintf("Could not resolve symbol: %s", elm.GetName()))
	}
	return found.Get()
}

// narrowNodeAsCallReturn resolves the C3 parser AST helper `Node.as($kind)` to
// the concrete node payload selected by the compile-time enum argument.
//
// The real stdlib/parser macro has no ordinary return type for the LSP to index:
// it returns `&self.<lowercase kind>` via compile-time evaluation. Rather than
// teaching every macro body to the resolver, this helper handles that documented
// AST idiom at the method-call boundary. The caller supplies the source word for
// the method token, so the helper can read the immediate call argument from the
// active document and then continue through the normal struct member/type lookup
// path.
func (s *Search) narrowNodeAsCallReturn(method symbols.Indexable, callWord sourcecode.Word, docId string, projState *project_state.ProjectState) option.Option[symbols.Indexable] {
	function, ok := method.(*symbols.Function)
	if !ok {
		return option.None[symbols.Indexable]()
	}
	if function.GetTypeIdentifier() != "Node" || function.GetMethodName() != "as" {
		return option.None[symbols.Indexable]()
	}

	doc := projState.GetDocument(docId)
	argument := firstCallArgumentAfterWord(doc.SourceCode.Text, callWord)
	if argument.IsNone() {
		return option.None[symbols.Indexable]()
	}

	memberName := nodeAsMemberName(argument.Get())
	if memberName.IsNone() {
		return option.None[symbols.Indexable]()
	}

	nodeSymbols := projState.SearchByFQN(function.GetModuleString() + "::" + function.GetTypeIdentifier())
	for _, nodeSymbol := range nodeSymbols {
		nodeStruct, ok := nodeSymbol.(*symbols.Struct)
		if !ok {
			continue
		}

		for _, member := range nodeStruct.GetMembers() {
			if member.GetName() != memberName.Get() {
				continue
			}

			if member.IsStruct() {
				substruct := member.Substruct()
				if substruct.IsSome() {
					return option.Some[symbols.Indexable](substruct.Get())
				}
			}

			memberType := member.GetType()
			if memberType.GetName() == "" {
				return option.None[symbols.Indexable]()
			}

			for _, typeSymbol := range projState.SearchByFQN(memberType.GetFullQualifiedName()) {
				return option.Some(typeSymbol)
			}

			// Some parser fixtures omit the module on member types even though the
			// member belongs to the same module as Node. Try that local module before
			// giving up.
			for _, typeSymbol := range projState.SearchByFQN(function.GetModuleString() + "::" + memberType.GetName()) {
				return option.Some(typeSymbol)
			}

			return option.Some[symbols.Indexable](member)
		}
	}

	return option.None[symbols.Indexable]()
}

// firstCallArgumentAfterWord returns the first top-level argument inside the
// call expression immediately following word.
//
// SourceCode intentionally stores access-path words without method-call
// argument text. This scanner recovers just enough call-site syntax for targeted
// semantic refinements such as `Node.as(TYPE_EXPR)`, while ignoring nested
// parentheses so expressions like `as(kind_for(TYPE_EXPR), other)` still return
// the complete first argument.
func firstCallArgumentAfterWord(sourceText string, word sourcecode.Word) option.Option[string] {
	index := word.TextRange().End.IndexIn(sourceText)
	if index > len(sourceText) {
		return option.None[string]()
	}

	for index < len(sourceText) && (sourceText[index] == ' ' || sourceText[index] == '\t' || sourceText[index] == '\n' || sourceText[index] == '\r') {
		index++
	}
	if index >= len(sourceText) || sourceText[index] != '(' {
		return option.None[string]()
	}

	start := index + 1
	depth := 0
	for index = start; index < len(sourceText); index++ {
		switch sourceText[index] {
		case '(':
			depth++
		case ')':
			if depth == 0 {
				return option.Some(strings.TrimSpace(sourceText[start:index]))
			}
			depth--
		case ',':
			if depth == 0 {
				return option.Some(strings.TrimSpace(sourceText[start:index]))
			}
		}
	}

	return option.None[string]()
}

// nodeAsMemberName converts the enum argument used by `Node.as` into the union
// member that the macro returns.
//
// C3 parser AST kinds are named in enum style (`TYPE_EXPR`) while the `Node`
// payload fields use lowercase snake case (`type_expr`). Qualified references
// such as `NodeKind.TYPE_EXPR` and `parser::ast::TYPE_EXPR` are accepted by
// looking at the final identifier segment only.
func nodeAsMemberName(argument string) option.Option[string] {
	argument = strings.TrimSpace(argument)
	if argument == "" {
		return option.None[string]()
	}

	end := len(argument)
	for end > 0 {
		ch := argument[end-1]
		if isIdentifierByte(ch) {
			break
		}
		end--
	}
	if end == 0 {
		return option.None[string]()
	}

	start := end - 1
	for start >= 0 && isIdentifierByte(argument[start]) {
		start--
	}
	identifier := argument[start+1 : end]
	if identifier == "" {
		return option.None[string]()
	}

	return option.Some(strings.ToLower(identifier))
}

// isIdentifierByte reports whether b is part of the ASCII identifier surface
// used by C3 enum constants and struct members.
func isIdentifierByte(b byte) bool {
	return (b >= 'a' && b <= 'z') ||
		(b >= 'A' && b <= 'Z') ||
		(b >= '0' && b <= '9') ||
		b == '_'
}

// substituteFunctionGenericReturnType replaces a free generic function's return
// type with the concrete type argument supplied at the call site.
//
// A call such as `getSystem{RenderSystem}(r)` invokes
// `fn SystemType*? getSystem(Registry* self)<SystemType>`. The declared return
// type names the generic parameter `SystemType`, which is matched positionally
// against the `{RenderSystem}` argument carried on callWord to produce
// `RenderSystem*?`. The pointer/optional/collection shape of the declaration is
// preserved via WithDerivedShapeFrom.
func substituteFunctionGenericReturnType(returnType symbols.Type, fun *symbols.Function, callWord sourcecode.Word) option.Option[symbols.Type] {
	genericParameters := fun.GenericParameters()
	genericArguments := callWord.GenericArguments()
	if len(genericParameters) == 0 || len(genericArguments) == 0 {
		return option.None[symbols.Type]()
	}

	for index, parameter := range genericParameters {
		if parameter != returnType.GetName() || index >= len(genericArguments) {
			continue
		}

		concrete := symbols.NewTypeFromString(genericArguments[index], fun.GetModuleString())
		return option.Some(concrete.WithDerivedShapeFrom(returnType))
	}

	return option.None[symbols.Type]()
}

func (l *Search) resolveType(_type symbols.Type, hierarchySymbols []symbols.Indexable, projState *project_state.ProjectState) symbols.Type {
	if !_type.IsGenericArgument() {
		return _type
	}

	// This type is refering to a Generic Argument of the current module.
	// We cannot use _type.GetName() because it does not contain the real type name.
	// We need to seach up in the hierarchySymbols for the actual type "injected"

	// V1: Naive implementation: iterate hierarchySymbols in reverse, search first item with a genericArgument field and take that
	var parentType *symbols.Type
	escape := false
	for i := len(hierarchySymbols) - 1; i >= 0 && !escape; i-- {
		elm := hierarchySymbols[i]

		switch elm.(type) {
		case *symbols.StructMember:
			sm := elm.(*symbols.StructMember)
			if sm.GetType().HasGenericArguments() {
				parentType = sm.GetType()
				escape = true
			}

		case *symbols.Def:
			def := elm.(*symbols.Def)
			if def.ResolvesToType() && def.ResolvedType().HasGenericArguments() {
				parentType = def.ResolvedType()
				escape = true
			}

		case *symbols.Distinct:
			distinct := elm.(*symbols.Distinct)
			if distinct.GetBaseType().HasGenericArguments() {
				parentType = distinct.GetBaseType()
				escape = true
			}

		case *symbols.Variable:
			variable := elm.(*symbols.Variable)
			if variable.GetType().HasGenericArguments() {
				parentType = variable.GetType()
				escape = true
			}

		case *symbols.Function:
		}
	}

	if parentType != nil {
		_type = parentType.GetGenericArgument(0).WithDerivedShapeFrom(_type)

		return _type
	}

	return _type
}

type FindParentState struct {
	currentStep int
	accessPath  []sourcecode.Word

	needsSearch bool
	nextSearch  search_params.SearchParams
}

func NewFindParentState(accessPath []sourcecode.Word) FindParentState {
	return FindParentState{
		currentStep: 0,
		accessPath:  accessPath,
		needsSearch: false,
	}
}

func (s FindParentState) GetNextSymbol() sourcecode.Word {
	return s.accessPath[s.currentStep+1]
}

func (s FindParentState) CurrentStep() int {
	return s.currentStep
}

// CurrentWord returns the access-path token currently being resolved. It carries
// call-site details such as generic arguments (`getSystem{RenderSystem}`).
func (s FindParentState) CurrentWord() sourcecode.Word {
	return s.accessPath[s.currentStep]
}

func (s *FindParentState) Advance() {
	if s.currentStep < (len(s.accessPath) - 1) {
		s.currentStep++
	}
}

func (s FindParentState) IsEnd() bool {
	return s.currentStep >= (len(s.accessPath) - 1)
}
