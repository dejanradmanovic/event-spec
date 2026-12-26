package audit

import "strings"

// tokenizePython splits Python source into lexemes, as tokenize does for the C-family
// languages: # comments are skipped, and string literals, with any prefix (r, b, u, f and
// their pairs), single or triple quoted, become one string lexeme. The code in an f-string's
// {…} fields is still lexed.
func tokenizePython(src []byte) []lexeme {
	l := &lexer{src: src, line: 1}
	l.python(0)
	return l.lexemes
}

// python lexes Python code until end, unmatched, is read (an f-string field's }), or the end
// of src when end is 0.
func (l *lexer) python(end byte) {
	depth := 0
	for l.i < len(l.src) {
		c := l.src[l.i]
		switch {
		case c == '\n':
			l.line++
			l.i++
		case c == ' ' || c == '\t' || c == '\r' || c == '\f' || c == '\\':
			l.i++
		case c == '#':
			for l.i < len(l.src) && l.src[l.i] != '\n' {
				l.i++
			}
		case c == '"' || c == '\'':
			l.pyStr("")
		case isIdentStart(c):
			start := l.i
			for l.i < len(l.src) && isIdentPart(l.src[l.i]) {
				l.i++
			}
			word := string(l.src[start:l.i])
			if q := l.peek(0); (q == '"' || q == '\'') && isStringPrefix(word) {
				l.pyStr(strings.ToLower(word))
				continue
			}
			l.emit(tokenIdent, word, l.line)
		case c >= '0' && c <= '9':
			for l.i < len(l.src) && (isIdentPart(l.src[l.i]) || l.src[l.i] == '.') {
				l.i++
			}
		default:
			l.i++
			if end != 0 {
				switch c {
				case '{':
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

// isStringPrefix reports whether word, just before a quote, is a string literal's prefix.
func isStringPrefix(word string) bool {
	switch strings.ToLower(word) {
	case "r", "u", "b", "f", "br", "rb", "fr", "rf":
		return true
	}
	return false
}

// pyStr lexes a string literal at its opening quote. Raw strings keep backslashes; f-strings'
// {…} fields are lexed as code, and {{ and }} are literal braces.
func (l *lexer) pyStr(prefix string) {
	quote := string(l.src[l.i])
	delim := quote
	if l.hasPrefix(strings.Repeat(quote, 3)) {
		delim = strings.Repeat(quote, 3)
	}
	l.i += len(delim)
	raw := strings.Contains(prefix, "r")
	format := strings.Contains(prefix, "f")
	multiline := len(delim) == 3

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
		case c == '\\' && !raw:
			if next := l.peek(1); next != 0 && next != '\n' {
				value = append(value, next)
				l.i += 2
			} else {
				l.i++
			}
		case format && (l.hasPrefix("{{") || l.hasPrefix("}}")):
			value = append(value, c)
			l.i += 2
		case format && c == '{':
			l.i++
			l.python('}')
		default:
			value = append(value, c)
			l.i++
		}
	}
	done()
}

// findPythonCalls finds calls to generated event functions, called bare (product_viewed(…))
// or through a module (events.product_viewed(…)), and raw track calls, in the shapes
// rawTrackName knows: client.track(Event("Event Name")) and Event(name="Event Name"). A def
// or class line is a definition, not a call.
func findPythonCalls(path string, lexemes []lexeme) (methodCalls, rawTrackCalls map[string][]Location) {
	methods := make(map[string][]Location)
	rawTracks := make(map[string][]Location)
	for i := 0; i+1 < len(lexemes); i++ {
		name, paren := lexemes[i], lexemes[i+1]
		if name.kind != tokenIdent || !isPunct(paren, "(") {
			continue
		}
		if i > 0 && lexemes[i-1].kind == tokenIdent && (lexemes[i-1].text == "def" || lexemes[i-1].text == "class") {
			continue
		}
		loc := Location{File: path, Line: name.line}
		afterDot := i > 0 && isPunct(lexemes[i-1], ".")
		if name.text == "track" && afterDot {
			if event, ok := rawTrackName(lexemes[i+2:]); ok {
				rawTracks[event] = append(rawTracks[event], loc)
			}
			continue
		}
		if afterDot && coreCalls[name.text] {
			continue
		}
		methods[name.text] = append(methods[name.text], loc)
	}
	return methods, rawTracks
}
