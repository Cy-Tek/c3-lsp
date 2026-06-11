package c3

// keywords is the C3 0.8 reserved-word and compile-time-token surface used by
// completion, filtering, and symbol lookup.
//
// ref: https://c3-lang.org/implementation-details/grammar/#keywords
var keywords = map[string]struct{}{
	"void": {}, "bool": {}, "char": {}, "double": {},
	"float": {}, "float16": {}, "int128": {}, "ichar": {},
	"int": {}, "iptr": {}, "sz": {}, "long": {},
	"short": {}, "uint128": {}, "uint": {}, "ulong": {},
	"uptr": {}, "ushort": {}, "usz": {}, "float128": {},
	"any": {}, "fault": {}, "typeid": {}, "untypedlist": {}, "assert": {},
	"asm": {}, "bitstruct": {}, "break": {}, "case": {},
	"catch": {}, "const": {}, "continue": {}, "alias": {},
	"default": {}, "defer": {}, "typedef": {}, "do": {},
	"else": {}, "enum": {}, "extern": {}, "false": {},
	"for": {}, "foreach": {}, "foreach_r": {}, "fn": {},
	"tlocal": {}, "if": {}, "inline": {}, "import": {},
	"macro": {}, "module": {}, "nextcase": {}, "null": {},
	"return": {}, "static": {}, "struct": {}, "switch": {},
	"true": {}, "try": {}, "union": {}, "var": {},
	"while": {}, "attrdef": {},

	"$alignof": {}, "$assert": {}, "$case": {}, "$default": {},
	"$defined": {}, "$echo": {}, "$embed": {}, "$exec": {},
	"$else": {}, "$endfor": {}, "$endforeach": {}, "$endif": {},
	"$endswitch": {}, "$eval": {}, "$error": {}, "$expand": {},
	"$for": {}, "$foreach": {}, "$if": {},
	"$include": {}, "$reflect": {},
	"$stringify": {}, "$switch": {}, "$Typefrom": {},
	"$Typeof": {}, "$vaarg": {},
}

// attributes is the built-in C3 attribute surface offered by completion when
// the user starts an @-prefixed token.
var attributes = map[string]struct{}{
	"@align": {}, "@benchmark": {}, "@builtin": {}, "@callconv": {},
	"@cname": {}, "@deprecated": {}, "@dynamic": {}, "@export": {},
	"@extern": {}, "@finalizer": {}, "@format": {}, "@if": {},
	"@inline": {}, "@jump": {}, "@local": {}, "@maydiscard": {},
	"@naked": {}, "@noinit": {}, "@noinline": {}, "@nodiscard": {},
	"@operator": {}, "@overlap": {}, "@packed": {}, "@private": {},
	"@public": {}, "@pure": {}, "@reflect": {}, "@section": {}, "@test": {},
	"@used": {}, "@wasm": {},
}

// Keywords returns the C3 language tokens that should be treated as reserved
// words by completion and symbol lookup.
func Keywords() map[string]struct{} {
	return keywords
}

// Attributes returns built-in @-prefixed C3 attributes for completion.
func Attributes() map[string]struct{} {
	return attributes
}

// IsLanguageKeyword reports whether symbol is a reserved C3 language token.
func IsLanguageKeyword(symbol string) bool {
	_, exists := keywords[symbol]
	return exists
}
