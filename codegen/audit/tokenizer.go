package audit

// The C-family tokenizer the TypeScript and Swift matchers share, and the ones to come for
// other languages with // and /* */ comments. It isn't a parser: it yields identifiers,
// string literals and punctuation with their lines, skipping comments, so a matcher can match
// call shapes without being fooled by a call in a comment or a string.

type tokenKind int

const (
	tokenIdent tokenKind = iota
	tokenString
	tokenPunct
)

type lexeme struct {
	kind tokenKind
	// text is the identifier, the punctuation character, or the string's value without its
	// quotes, escapes resolved to the escaped character, and interpolations left out.
	text string
	line int
}

// cSyntax is what sets one C-family language's literals and comments apart.
type cSyntax struct {
	// nestedComments: /* /* */ */ is one comment (Swift, Kotlin, Rust, Dart).
	nestedComments bool
	// templateLiterals: `…${expr}…` strings (TypeScript and JavaScript).
	templateLiterals bool
	// tripleQuotes: """…""" multi-line strings (Swift, Kotlin, Dart, Java text blocks).
	tripleQuotes bool
	// rawStrings: #"…"# strings, with any number of #s (Swift).
	rawStrings bool
	// dollarInterpolation: "…${expr}…" in ordinary strings (Kotlin, Dart).
	dollarInterpolation bool
	// parenInterpolation: "…\(expr)…" in ordinary strings (Swift).
	parenInterpolation bool
}

var (
	typeScriptSyntax = cSyntax{templateLiterals: true}
	swiftSyntax      = cSyntax{nestedComments: true, tripleQuotes: true, rawStrings: true, parenInterpolation: true}
	kotlinSyntax     = cSyntax{nestedComments: true, tripleQuotes: true, dollarInterpolation: true}
)

type lexer struct {
	src     []byte
	i       int
	line    int
	syntax  cSyntax
	lexemes []lexeme
}

// tokenize splits src into lexemes. Unterminated comments and strings end at the end of src.
func tokenize(src []byte, syntax cSyntax) []lexeme {
	l := &lexer{src: src, line: 1, syntax: syntax}
	l.code(0)
	return l.lexemes
}

func (l *lexer) peek(offset int) byte {
	if j := l.i + offset; j < len(l.src) {
		return l.src[j]
	}
	return 0
}

func (l *lexer) hasPrefix(s string) bool {
	return len(l.src)-l.i >= len(s) && string(l.src[l.i:l.i+len(s)]) == s
}

// code lexes code until end, unmatched, is read (an interpolation's end), or the end of
// src when end is 0.
func (l *lexer) code(end byte) {
	var open byte
	switch end {
	case '}':
		open = '{'
	case ')':
		open = '('
	}
	depth := 0
	for l.i < len(l.src) {
		c := l.src[l.i]
		switch {
		case c == '\n':
			l.line++
			l.i++
		case c == ' ' || c == '\t' || c == '\r' || c == '\f' || c == '\v':
			l.i++
		case c == '/' && l.peek(1) == '/':
			for l.i < len(l.src) && l.src[l.i] != '\n' {
				l.i++
			}
		case c == '/' && l.peek(1) == '*':
			l.blockComment()
		case c == '"' && l.syntax.tripleQuotes && l.hasPrefix(`"""`):
			l.i += 3
			l.str(`"""`, true, l.syntax.dollarInterpolation, l.syntax.parenInterpolation)
		case c == '"' || c == '\'':
			l.i++
			l.str(string(c), false, l.syntax.dollarInterpolation, l.syntax.parenInterpolation)
		case c == '`' && l.syntax.templateLiterals:
			l.i++
			l.str("`", true, true, false)
		case c == '#' && l.syntax.rawStrings && l.rawStringAhead():
			l.rawStr()
		case isIdentStart(c):
			start := l.i
			for l.i < len(l.src) && isIdentPart(l.src[l.i]) {
				l.i++
			}
			l.emit(tokenIdent, string(l.src[start:l.i]), l.line)
		case c >= '0' && c <= '9':
			for l.i < len(l.src) && (isIdentPart(l.src[l.i]) || l.src[l.i] == '.') {
				l.i++
			}
		default:
			l.i++
			if end != 0 {
				switch c {
				case open:
					depth++
				case end:
					if depth == 0 {
						return
					}
					depth--
				}
			}
			l.emit(tokenPunct, string(c), l.line)
		}
	}
}

func (l *lexer) emit(kind tokenKind, text string, line int) {
	l.lexemes = append(l.lexemes, lexeme{kind: kind, text: text, line: line})
}

func (l *lexer) blockComment() {
	l.i += 2
	depth := 1
	for l.i < len(l.src) {
		switch {
		case l.src[l.i] == '\n':
			l.line++
			l.i++
		case l.hasPrefix("*/"):
			l.i += 2
			depth--
			if depth == 0 {
				return
			}
		case l.syntax.nestedComments && l.hasPrefix("/*"):
			l.i += 2
			depth++
		default:
			l.i++
		}
	}
}

// str lexes a string literal's body, after its opening quote, up to and past delim. A string
// that can't span lines ends at a line break, so a stray quote doesn't swallow the file.
func (l *lexer) str(delim string, multiline, dollar, paren bool) {
	// The string goes before the tokens of its interpolations, where it starts.
	slot := len(l.lexemes)
	l.emit(tokenString, "", l.line)
	var value []byte
	done := func() { l.lexemes[slot].text = string(value) }
	for l.i < len(l.src) {
		c := l.src[l.i]
		switch {
		case l.hasPrefix(delim):
			l.i += len(delim)
			done()
			return
		case c == '\n':
			if !multiline {
				done()
				return
			}
			l.line++
			l.i++
			value = append(value, c)
		case c == '\\' && paren && l.peek(1) == '(':
			l.i += 2
			l.code(')')
		case c == '\\':
			if next := l.peek(1); next != 0 && next != '\n' {
				value = append(value, next)
				l.i += 2
			} else {
				l.i++
			}
		case c == '$' && dollar && l.peek(1) == '{':
			l.i += 2
			l.code('}')
		default:
			value = append(value, c)
			l.i++
		}
	}
	done()
}

// rawStringAhead reports whether a Swift raw string, #"…"# or ##"""…"""##, starts here.
func (l *lexer) rawStringAhead() bool {
	j := l.i
	for j < len(l.src) && l.src[j] == '#' {
		j++
	}
	return j < len(l.src) && l.src[j] == '"'
}

// rawStr lexes a Swift raw string: escapes and interpolations are text unless they carry as
// many #s as the delimiters, and those are rare enough in event names to leave as text.
func (l *lexer) rawStr() {
	hashes := 0
	for l.src[l.i] == '#' {
		hashes++
		l.i++
	}
	quote := `"`
	if l.hasPrefix(`"""`) {
		quote = `"""`
	}
	l.i += len(quote)
	closing := quote
	for range hashes {
		closing += "#"
	}
	line := l.line
	start := l.i
	for l.i < len(l.src) && !l.hasPrefix(closing) {
		if l.src[l.i] == '\n' {
			l.line++
		}
		l.i++
	}
	value := string(l.src[start:l.i])
	if l.i < len(l.src) {
		l.i += len(closing)
	}
	l.emit(tokenString, value, line)
}

func isIdentStart(c byte) bool {
	return c == '_' || c == '$' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= 0x80
}

func isIdentPart(c byte) bool { return isIdentStart(c) || c >= '0' && c <= '9' }

// coreCalls are the SDK's own methods, which are never generated event wrappers.
var coreCalls = map[string]bool{"track": true, "identify": true, "group": true, "page": true, "alias": true}

// findCalls finds, in lexemes, calls to generated event methods (.name( ), and raw track
// calls with an event name as a literal, in each shape the SDKs accept:
//
//	.track("Event Name", …)              TypeScript, and Swift's older form
//	.track(event: "Event Name")          Swift's older form
//	.track({ name: "Event Name", … })    TypeScript
//	.track(Event(name: "Event Name"))    Swift
//	.track(Event(name = "Event Name"))   Kotlin
//	.track(Event("Event Name", …))       Swift and Kotlin
func findCalls(path string, lexemes []lexeme) (methodCalls, rawTrackCalls map[string][]Location) {
	methods := make(map[string][]Location)
	rawTracks := make(map[string][]Location)
	for i := 0; i+2 < len(lexemes); i++ {
		dot, name, paren := lexemes[i], lexemes[i+1], lexemes[i+2]
		if !isPunct(dot, ".") || name.kind != tokenIdent || !isPunct(paren, "(") {
			continue
		}
		// fun EventSpec.productViewed(…) defines a Kotlin extension function; it isn't a call.
		if i >= 2 && lexemes[i-2].kind == tokenIdent && lexemes[i-2].text == "fun" {
			continue
		}
		loc := Location{File: path, Line: name.line}
		if name.text == "track" {
			if event, ok := rawTrackName(lexemes[i+3:]); ok {
				rawTracks[event] = append(rawTracks[event], loc)
			}
			continue
		}
		if !coreCalls[name.text] {
			methods[name.text] = append(methods[name.text], loc)
		}
	}
	return methods, rawTracks
}

// rawTrackName returns the event name a raw track call's arguments, args, start with.
func rawTrackName(args []lexeme) (string, bool) {
	at := func(i int) lexeme {
		if i < len(args) {
			return args[i]
		}
		return lexeme{kind: tokenPunct}
	}
	// "Event Name", or a label first: event: "Event Name".
	if at(0).kind == tokenString {
		return at(0).text, true
	}
	if at(0).kind == tokenIdent && (at(0).text == "event" || at(0).text == "name") && isPunct(at(1), ":") && at(2).kind == tokenString {
		return at(2).text, true
	}
	// Event("Event Name"), Event(name: "Event Name") or Event(name = "Event Name").
	if at(0).kind == tokenIdent && at(0).text == "Event" && isPunct(at(1), "(") {
		if at(2).kind == tokenString {
			return at(2).text, true
		}
		if at(2).kind == tokenIdent && at(2).text == "name" && (isPunct(at(3), ":") || isPunct(at(3), "=")) && at(4).kind == tokenString {
			return at(4).text, true
		}
		return "", false
	}
	// { name: "Event Name", … }: the object's own name key, not one nested deeper.
	if isPunct(at(0), "{") {
		depth := 0
		for i, t := range args {
			if t.kind == tokenPunct {
				switch t.text {
				case "{", "(", "[":
					depth++
				case "}", ")", "]":
					depth--
				}
				if depth == 0 {
					return "", false
				}
			}
			if depth == 1 && t.kind == tokenIdent && t.text == "name" && isPunct(at(i+1), ":") && at(i+2).kind == tokenString {
				return at(i + 2).text, true
			}
		}
	}
	return "", false
}

func isPunct(t lexeme, text string) bool { return t.kind == tokenPunct && t.text == text }
