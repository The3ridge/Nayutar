package policy

import (
	"strings"
	"unicode/utf8"
)

type tokKind int

const (
	tokWord tokKind = iota
	tokOp
	tokRedir
)

type shellTok struct {
	kind              tokKind
	value             string
	heredoc           string
	quoted            bool
	hasShellExpansion bool
	expansionBeforeEq bool
	hasUnquotedGlob   bool
	hasUnquotedBrace  bool
	hasLocaleQuote    bool
	hasProcessSubst   bool
}

func at(s string, i int, prefix string) bool {
	return strings.HasPrefix(s[i:], prefix)
}

func isASCIIDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func isShellExpansionStart(ch byte) bool {
	return (ch >= 'A' && ch <= 'Z') || (ch >= 'a' && ch <= 'z') || (ch >= '0' && ch <= '9') ||
		strings.IndexByte("_{(@*?#$-!", ch) >= 0
}

func isHexDigit(ch byte) bool {
	return (ch >= '0' && ch <= '9') || (ch >= 'a' && ch <= 'f') || (ch >= 'A' && ch <= 'F')
}

func hexVal(ch byte) uint32 {
	switch {
	case ch >= '0' && ch <= '9':
		return uint32(ch - '0')
	case ch >= 'a' && ch <= 'f':
		return uint32(ch-'a') + 10
	default:
		return uint32(ch-'A') + 10
	}
}

func decodeANSICQuote(text string, start int) (string, int, string) {
	i, n := start+2, len(text)
	var buf strings.Builder
	for i < n && text[i] != '\'' {
		ch := text[i]
		if ch != '\\' {
			buf.WriteByte(ch)
			i++
			continue
		}
		if i+1 >= n {
			return "", n, "unterminated ANSI-C quote"
		}
		esc := text[i+1]
		switch esc {
		case 'a':
			buf.WriteByte('\a')
			i += 2
		case 'b':
			buf.WriteByte('\b')
			i += 2
		case 'e', 'E':
			buf.WriteByte(0x1b)
			i += 2
		case 'f':
			buf.WriteByte('\f')
			i += 2
		case 'n':
			buf.WriteByte('\n')
			i += 2
		case 'r':
			buf.WriteByte('\r')
			i += 2
		case 't':
			buf.WriteByte('\t')
			i += 2
		case 'v':
			buf.WriteByte('\v')
			i += 2
		case '\\', '\'', '"', '?':
			buf.WriteByte(esc)
			i += 2
		case '0', '1', '2', '3', '4', '5', '6', '7':
			var v uint32
			j := i + 1
			for count := 0; count < 3 && j < n && text[j] >= '0' && text[j] <= '7'; count++ {
				v = v*8 + uint32(text[j]-'0')
				j++
			}
			if (v & 0xff) == 0 {
				return "", j, "invalid ANSI-C escape"
			}
			buf.WriteRune(rune(v & 0xff))
			i = j
		case 'x':
			var v uint32
			j := i + 2
			digits := 0
			for digits < 2 && j < n && isHexDigit(text[j]) {
				v = v*16 + hexVal(text[j])
				j++
				digits++
			}
			if digits == 0 || (v&0xff) == 0 {
				return "", j, "invalid ANSI-C escape"
			}
			buf.WriteRune(rune(v & 0xff))
			i = j
		case 'u', 'U':
			maxDigits := 4
			if esc == 'U' {
				maxDigits = 8
			}
			var v uint32
			j := i + 2
			digits := 0
			for digits < maxDigits && j < n && isHexDigit(text[j]) {
				v = v*16 + hexVal(text[j])
				j++
				digits++
			}
			if digits == 0 || v == 0 || v > utf8.MaxRune || (v >= 0xD800 && v <= 0xDFFF) {
				return "", j, "invalid ANSI-C escape"
			}
			buf.WriteRune(rune(v))
			i = j
		case 'c':
			if i+2 >= n {
				return "", n, "invalid ANSI-C escape"
			}
			ctrl, size := utf8.DecodeRuneInString(text[i+2:])
			if (ctrl & 0x1f) == 0 {
				return "", i + 2 + size, "invalid ANSI-C escape"
			}
			if ctrl == '\\' && i+3 < n && text[i+3] == '\\' {
				buf.WriteByte(byte(ctrl & 0x1f))
				i += 4
			} else {
				buf.WriteByte(byte(ctrl & 0x1f))
				i += 2 + size
			}
		default:
			buf.WriteByte('\\')
			buf.WriteByte(esc)
			i += 2
		}
	}
	if i >= n || text[i] != '\'' {
		return "", n, "unterminated ANSI-C quote"
	}
	return buf.String(), i + 1, ""
}

const (
	caseWaitWord = iota
	caseWaitIn
	caseInPattern
	caseInBody
)

type caseFrame struct {
	entryDepth int
	state      int
	patStart   bool
}

func isShellWordSep(b byte) bool {
	return strings.IndexByte(" \t\r\n;&|()<>", b) >= 0
}

func skipDoubleQuotedInSubst(text string, i int) (int, bool) {
	n := len(text)
	for i < n && text[i] != '"' {
		ch := text[i]
		if ch == '\\' && i+1 < n {
			i += 2
			continue
		}
		if at(text, i, "$((") {
			var dummy []string
			next, matched, errMsg := scanArithStrict(text, i, 3, true, &dummy)
			if errMsg != "" {
				return next, false
			}
			if matched {
				i = next
				continue
			}
		}
		if at(text, i, "$(") {
			_, next, ok := extractDollarParenStrict(text, i)
			if !ok {
				return next, false
			}
			i = next
			continue
		}
		if ch == '`' {
			_, next, ok := extractBacktickStrict(text, i)
			if !ok {
				return next, false
			}
			i = next
			continue
		}
		i++
	}
	if i >= n {
		return n, false
	}
	return i + 1, true
}

func extractDollarParenStrict(text string, start int) (string, int, bool) {
	depth, i, n := 1, start+2, len(text)
	cmdPos := true
	prevOpenParen := false
	var caseStack []caseFrame
	inCasePattern := func() bool {
		return len(caseStack) > 0 && caseStack[len(caseStack)-1].state == caseInPattern && depth == caseStack[len(caseStack)-1].entryDepth
	}
	inCaseBody := func() bool {
		return len(caseStack) > 0 && caseStack[len(caseStack)-1].state == caseInBody && depth == caseStack[len(caseStack)-1].entryDepth
	}
	for i < n && depth > 0 {
		ch := text[i]
		switch {
		case ch == ' ' || ch == '\t' || ch == '\r':
			i++
		case ch == '\n':
			cmdPos = true
			prevOpenParen = false
			i++
		case ch == '#' && (i == start+2 || isShellWordSep(text[i-1])):
			prevOpenParen = false
			if nl := strings.IndexByte(text[i:], '\n'); nl >= 0 {
				i += nl
			} else {
				i = n
			}
		case at(text, i, ";;&"):
			if inCaseBody() {
				caseStack[len(caseStack)-1].state = caseInPattern
				caseStack[len(caseStack)-1].patStart = true
			}
			cmdPos = true
			prevOpenParen = false
			i += 3
		case at(text, i, ";;") || at(text, i, ";&"):
			if inCaseBody() {
				caseStack[len(caseStack)-1].state = caseInPattern
				caseStack[len(caseStack)-1].patStart = true
			}
			cmdPos = true
			prevOpenParen = false
			i += 2
		case at(text, i, "&&") || at(text, i, "||") || at(text, i, "|&"):
			cmdPos = true
			prevOpenParen = false
			i += 2
		case ch == ';' || ch == '&' || ch == '|':
			if !(ch == '|' && inCasePattern()) {
				cmdPos = true
			}
			prevOpenParen = false
			i++
		case ch == '(':
			if inCasePattern() && caseStack[len(caseStack)-1].patStart {
				caseStack[len(caseStack)-1].patStart = false
				prevOpenParen = false
				i++
				continue
			}
			depth++
			cmdPos = true
			prevOpenParen = true
			i++
		case ch == ')':
			if inCasePattern() {
				caseStack[len(caseStack)-1].state = caseInBody
				caseStack[len(caseStack)-1].patStart = false
				cmdPos = true
				prevOpenParen = false
				i++
				continue
			}
			depth--
			if depth == 0 {
				return text[start+2 : i], i + 1, true
			}
			cmdPos = prevOpenParen
			prevOpenParen = false
			i++
		case at(text, i, "<(") || at(text, i, ">("):
			_, next, ok := extractDollarParenStrict(text, i)
			if !ok {
				return "", next, false
			}
			cmdPos = false
			prevOpenParen = false
			i = next
		case ch == '<' || ch == '>':
			prevOpenParen = false
			i++
		default:
			prevOpenParen = false
			wordStart := i
			plain := true
			for i < n && !isShellWordSep(text[i]) {
				c := text[i]
				switch {
				case c == '\\' && i+1 < n:
					plain = false
					i += 2
				case at(text, i, "$'"):
					plain = false
					_, next, errMsg := decodeANSICQuote(text, i)
					if errMsg != "" {
						return "", next, false
					}
					i = next
				case at(text, i, "$\""):
					plain = false
					next, ok := skipDoubleQuotedInSubst(text, i+2)
					if !ok {
						return "", next, false
					}
					i = next
				case c == '\'':
					plain = false
					end := strings.IndexByte(text[i+1:], '\'')
					if end < 0 {
						return "", n, false
					}
					i += end + 2
				case c == '"':
					plain = false
					next, ok := skipDoubleQuotedInSubst(text, i+1)
					if !ok {
						return "", next, false
					}
					i = next
				case at(text, i, "$(("):
					plain = false
					var dummy []string
					next, matched, errMsg := scanArithStrict(text, i, 3, true, &dummy)
					if errMsg != "" {
						return "", next, false
					}
					if matched {
						i = next
					} else {
						_, next, ok := extractDollarParenStrict(text, i)
						if !ok {
							return "", next, false
						}
						i = next
					}
				case at(text, i, "$("):
					plain = false
					_, next, ok := extractDollarParenStrict(text, i)
					if !ok {
						return "", next, false
					}
					i = next
				case c == '`':
					plain = false
					_, next, ok := extractBacktickStrict(text, i)
					if !ok {
						return "", next, false
					}
					i = next
				default:
					i++
				}
			}
			wordText := text[wordStart:i]
			if len(caseStack) > 0 && depth == caseStack[len(caseStack)-1].entryDepth {
				top := &caseStack[len(caseStack)-1]
				switch top.state {
				case caseWaitWord:
					top.state = caseWaitIn
					cmdPos = false
				case caseWaitIn:
					if plain && wordText == "in" {
						top.state = caseInPattern
						top.patStart = true
						cmdPos = false
					}
				case caseInPattern:
					if plain && wordText == "esac" && top.patStart {
						caseStack = caseStack[:len(caseStack)-1]
						cmdPos = true
					} else {
						top.patStart = false
					}
				case caseInBody:
					switch {
					case plain && cmdPos && wordText == "esac":
						caseStack = caseStack[:len(caseStack)-1]
						cmdPos = true
					case plain && cmdPos && wordText == "case":
						caseStack = append(caseStack, caseFrame{entryDepth: depth, state: caseWaitWord})
						cmdPos = false
					case plain && cmdPos && in(wordText, "{", "!", "if", "then", "elif", "else", "while", "until", "do", "time", "coproc"):
						cmdPos = true
					default:
						cmdPos = false
					}
				}
			} else {
				switch {
				case plain && cmdPos && wordText == "case":
					caseStack = append(caseStack, caseFrame{entryDepth: depth, state: caseWaitWord})
					cmdPos = false
				case plain && cmdPos && in(wordText, "{", "!", "if", "then", "elif", "else", "while", "until", "do", "time", "coproc"):
					cmdPos = true
				default:
					cmdPos = false
				}
			}
		}
	}
	return text[min(start+2, n):min(i, n)], i, false
}

func extractDollarParen(text string, start int) (string, int) {
	body, next, _ := extractDollarParenStrict(text, start)
	return body, next
}

func extractBacktickStrict(text string, start int) (string, int, bool) {
	i, n := start+1, len(text)
	var buf strings.Builder
	for i < n {
		ch := text[i]
		if ch == '\\' && i+1 < n && strings.IndexByte("\\`$", text[i+1]) >= 0 {
			buf.WriteByte(text[i+1])
			i += 2
			continue
		}
		if ch == '`' {
			return buf.String(), i + 1, true
		}
		buf.WriteByte(ch)
		i++
	}
	return buf.String(), i, false
}

func extractBacktick(text string, start int) (string, int) {
	body, next, _ := extractBacktickStrict(text, start)
	return body, next
}

func scanArithStrict(text string, start, offset int, allowBacktrack bool, subcommands *[]string) (int, bool, string) {
	i, n := start+offset, len(text)
	parenDepth := 0
	inSQ, inDQ := false, false
	var localSubs []string
	for i < n {
		ch := text[i]
		switch {
		case inSQ:
			if ch == '\'' {
				inSQ = false
			}
			i++
		case inDQ:
			if ch == '\\' && i+1 < n {
				i += 2
				continue
			}
			if at(text, i, "$((") {
				next, matched, errMsg := scanArithStrict(text, i, 3, true, &localSubs)
				if errMsg != "" {
					return next, false, errMsg
				}
				if matched {
					i = next
					continue
				}
			}
			if at(text, i, "$(") {
				inner, next, ok := extractDollarParenStrict(text, i)
				if !ok {
					return next, false, "unterminated command substitution"
				}
				localSubs = append(localSubs, inner)
				i = next
				continue
			}
			if ch == '`' {
				inner, next, ok := extractBacktickStrict(text, i)
				if !ok {
					return next, false, "unterminated backtick"
				}
				localSubs = append(localSubs, inner)
				i = next
				continue
			}
			if ch == '"' {
				inDQ = false
			}
			i++
		default:
			if ch == '\\' && i+1 < n {
				i += 2
				continue
			}
			if at(text, i, "$((") {
				next, matched, errMsg := scanArithStrict(text, i, 3, true, &localSubs)
				if errMsg != "" {
					return next, false, errMsg
				}
				if matched {
					i = next
					continue
				}
			}
			if at(text, i, "$(") {
				inner, next, ok := extractDollarParenStrict(text, i)
				if !ok {
					return next, false, "unterminated command substitution"
				}
				localSubs = append(localSubs, inner)
				i = next
				continue
			}
			if ch == '`' {
				inner, next, ok := extractBacktickStrict(text, i)
				if !ok {
					return next, false, "unterminated backtick"
				}
				localSubs = append(localSubs, inner)
				i = next
				continue
			}
			if at(text, i, "$'") {
				_, next, errMsg := decodeANSICQuote(text, i)
				if errMsg != "" {
					return next, false, errMsg
				}
				i = next
				continue
			}
			if ch == '\'' {
				inSQ = true
				i++
				continue
			}
			if ch == '"' {
				inDQ = true
				i++
				continue
			}
			if ch == '(' {
				parenDepth++
				i++
				continue
			}
			if ch == ')' {
				if parenDepth > 0 {
					parenDepth--
					i++
					continue
				}
				if i+1 < n && text[i+1] == ')' {
					*subcommands = append(*subcommands, localSubs...)
					return i + 2, true, ""
				}
				if allowBacktrack {
					return start, false, ""
				}
				i++
				continue
			}
			i++
		}
	}
	return n, false, "unterminated arithmetic expansion"
}

func readHeredocDelimStrict(text string, pos int) (string, int, bool) {
	n := len(text)
	for pos < n && (text[pos] == ' ' || text[pos] == '\t') {
		pos++
	}
	var delim strings.Builder
	for pos < n && strings.IndexByte(" \t\r\n;&|()", text[pos]) < 0 {
		ch := text[pos]
		switch {
		case ch == '\'' || ch == '"':
			pos++
			for pos < n && text[pos] != ch {
				delim.WriteByte(text[pos])
				pos++
			}
			if pos >= n {
				return "", pos, false
			}
			pos++
		case ch == '\\' && pos+1 < n:
			delim.WriteByte(text[pos+1])
			pos += 2
		default:
			delim.WriteByte(ch)
			pos++
		}
	}
	return delim.String(), pos, delim.Len() > 0
}

func readHeredocDelim(text string, pos int) (string, int) {
	d, next, _ := readHeredocDelimStrict(text, pos)
	return d, next
}

type pendingHeredoc struct {
	delim     string
	stripTabs bool
	tok       int
}

func lexShellStrict(command string) ([]shellTok, []string, string) {
	var (
		tokens             []shellTok
		subcommands        []string
		buf                strings.Builder
		quoted             bool
		hasShellExpansion  bool
		expansionBeforeEq  bool
		seenEq             bool
		hasUnquotedGlob    bool
		hasUnquotedBrace   bool
		hasLocaleQuote     bool
		hasProcessSubst    bool
		prevUnquotedDollar bool
		pending            []pendingHeredoc
	)
	markExpansion := func() {
		hasShellExpansion = true
		if !seenEq {
			expansionBeforeEq = true
		}
	}
	writeByte := func(b byte) {
		if b == '=' {
			seenEq = true
		}
		buf.WriteByte(b)
	}
	writeString := func(s string) {
		if strings.IndexByte(s, '=') >= 0 {
			seenEq = true
		}
		buf.WriteString(s)
	}
	flush := func() {
		if buf.Len() > 0 || quoted {
			tokens = append(tokens, shellTok{
				kind:              tokWord,
				value:             buf.String(),
				quoted:            quoted,
				hasShellExpansion: hasShellExpansion,
				expansionBeforeEq: expansionBeforeEq,
				hasUnquotedGlob:   hasUnquotedGlob,
				hasUnquotedBrace:  hasUnquotedBrace,
				hasLocaleQuote:    hasLocaleQuote,
				hasProcessSubst:   hasProcessSubst,
			})
			buf.Reset()
			quoted = false
			hasShellExpansion = false
			expansionBeforeEq = false
			seenEq = false
			hasUnquotedGlob = false
			hasUnquotedBrace = false
			hasLocaleQuote = false
			hasProcessSubst = false
		}
		prevUnquotedDollar = false
	}
	substitution := func(i int) (int, string) {
		if command[i] == '`' {
			inner, next, ok := extractBacktickStrict(command, i)
			if !ok {
				return next, "unterminated backtick"
			}
			markExpansion()
			subcommands = append(subcommands, inner)
			writeString(command[i:next])
			return next, ""
		}
		inner, next, ok := extractDollarParenStrict(command, i)
		if !ok {
			return next, "unterminated command substitution"
		}
		markExpansion()
		subcommands = append(subcommands, inner)
		writeString(command[i:next])
		return next, ""
	}
	lexDoubleQuoted := func(i int) (int, string) {
		n := len(command)
		for i < n && command[i] != '"' {
			c := command[i]
			switch {
			case c == '\\' && i+1 < n && strings.IndexByte("\"\\$`\n", command[i+1]) >= 0:
				if command[i+1] != '\n' {
					writeByte(command[i+1])
				}
				i += 2
			case at(command, i, "$(("):
				next, matched, errMsg := scanArithStrict(command, i, 3, true, &subcommands)
				if errMsg != "" {
					return next, errMsg
				}
				if matched {
					markExpansion()
					writeString(command[i:next])
					i = next
				} else {
					next, errMsg = substitution(i)
					if errMsg != "" {
						return next, errMsg
					}
					i = next
				}
			case at(command, i, "$(") || c == '`':
				next, errMsg := substitution(i)
				if errMsg != "" {
					return next, errMsg
				}
				i = next
			case c == '$':
				if i+1 < n && isShellExpansionStart(command[i+1]) {
					markExpansion()
				}
				writeByte(c)
				i++
			default:
				writeByte(c)
				i++
			}
		}
		if i >= n {
			return n, "unterminated double quote"
		}
		return i + 1, ""
	}
	i, n := 0, len(command)
	for i < n {
		ch := command[i]
		switch {
		case ch == '\n':
			flush()
			tokens = append(tokens, shellTok{kind: tokOp, value: "\n"})
			i++
			for _, hd := range pending {
				var body []string
				found := false
				for i < n {
					line := command[i:]
					if nl := strings.IndexByte(line, '\n'); nl >= 0 {
						line = line[:nl]
						i += nl + 1
					} else {
						i = n
					}
					line = strings.TrimRight(line, "\r")
					cmp := line
					if hd.stripTabs {
						cmp = strings.TrimLeft(line, "\t")
					}
					if hd.delim != "" && cmp == hd.delim {
						found = true
						break
					}
					body = append(body, line)
				}
				if !found {
					return nil, nil, "unterminated heredoc"
				}
				tokens[hd.tok].heredoc = strings.Join(body, "\n")
			}
			pending = nil
		case ch == ' ' || ch == '\t' || ch == '\r':
			flush()
			i++
		case ch == '#' && buf.Len() == 0 && !quoted:
			if nl := strings.IndexByte(command[i:], '\n'); nl >= 0 {
				i += nl
			} else {
				i = n
			}
		case ch == '\\':
			prevUnquotedDollar = false
			if i+1 >= n {
				i++
			} else if command[i+1] == '\n' {
				i += 2
			} else {
				writeByte(command[i+1])
				quoted = true
				i += 2
			}
		case at(command, i, "$'"):
			prevUnquotedDollar = false
			quoted = true
			decoded, next, errMsg := decodeANSICQuote(command, i)
			if errMsg != "" {
				return nil, nil, errMsg
			}
			writeString(decoded)
			i = next
		case at(command, i, "$\""):
			prevUnquotedDollar = false
			quoted = true
			hasLocaleQuote = true
			next, errMsg := lexDoubleQuoted(i + 2)
			if errMsg != "" {
				return nil, nil, errMsg
			}
			i = next
		case ch == '\'':
			prevUnquotedDollar = false
			quoted = true
			i++
			if end := strings.IndexByte(command[i:], '\''); end >= 0 {
				writeString(command[i : i+end])
				i += end + 1
			} else {
				return nil, nil, "unterminated single quote"
			}
		case ch == '"':
			prevUnquotedDollar = false
			quoted = true
			next, errMsg := lexDoubleQuoted(i + 1)
			if errMsg != "" {
				return nil, nil, errMsg
			}
			i = next
		case at(command, i, "$(("):
			prevUnquotedDollar = false
			next, matched, errMsg := scanArithStrict(command, i, 3, true, &subcommands)
			if errMsg != "" {
				return nil, nil, errMsg
			}
			if matched {
				markExpansion()
				writeString(command[i:next])
				i = next
			} else {
				next, errMsg = substitution(i)
				if errMsg != "" {
					return nil, nil, errMsg
				}
				i = next
			}
		case at(command, i, "$(") || ch == '`':
			prevUnquotedDollar = false
			next, errMsg := substitution(i)
			if errMsg != "" {
				return nil, nil, errMsg
			}
			i = next
		case at(command, i, "<(") || at(command, i, ">("):
			prevUnquotedDollar = false
			inner, next, ok := extractDollarParenStrict(command, i)
			if !ok {
				return nil, nil, "unterminated command substitution"
			}
			hasProcessSubst = true
			subcommands = append(subcommands, inner)
			writeString(command[i:next])
			i = next
		case ch == '&' && i+1 < n && command[i+1] == '>':
			flush()
			if at(command, i, "&>>") {
				tokens = append(tokens, shellTok{kind: tokRedir, value: "&>>"})
				i += 3
			} else {
				tokens = append(tokens, shellTok{kind: tokRedir, value: "&>"})
				i += 2
			}
		case ch == '>' || ch == '<':
			fd := ""
			if !quoted && isASCIIDigits(buf.String()) {
				fd = buf.String()
				buf.Reset()
				seenEq = false
				prevUnquotedDollar = false
			} else {
				flush()
			}
			switch {
			case at(command, i, "<<<"):
				tokens = append(tokens, shellTok{kind: tokRedir, value: fd + "<<<"})
				i += 3
			case at(command, i, "<<"):
				op := "<<"
				if at(command, i, "<<-") {
					op = "<<-"
				}
				var (
					delim string
					ok    bool
				)
				delim, i, ok = readHeredocDelimStrict(command, i+len(op))
				if !ok {
					return nil, nil, "unterminated heredoc"
				}
				pending = append(pending, pendingHeredoc{delim, op == "<<-", len(tokens)})
				tokens = append(tokens, shellTok{kind: tokRedir, value: fd + op})
			case at(command, i, ">>") || at(command, i, ">|") || at(command, i, ">&") || at(command, i, "<>") || at(command, i, "<&"):
				tokens = append(tokens, shellTok{kind: tokRedir, value: fd + command[i:i+2]})
				i += 2
			default:
				tokens = append(tokens, shellTok{kind: tokRedir, value: fd + string(ch)})
				i++
			}
		case buf.Len() == 0 && !quoted && at(command, i, "(("):
			next, matched, errMsg := scanArithStrict(command, i, 2, true, &subcommands)
			if errMsg != "" {
				return nil, nil, errMsg
			}
			if matched {
				tokens = append(tokens, shellTok{kind: tokWord, value: "(())"})
				i = next
			} else {
				tokens = append(tokens, shellTok{kind: tokOp, value: "("})
				i++
			}
		case strings.IndexByte(";|&()", ch) >= 0:
			flush()
			if at(command, i, ";;&") {
				tokens = append(tokens, shellTok{kind: tokOp, value: ";;&"})
				i += 3
			} else if at(command, i, ";;") || at(command, i, ";&") || at(command, i, "&&") || at(command, i, "||") || at(command, i, "|&") {
				tokens = append(tokens, shellTok{kind: tokOp, value: command[i : i+2]})
				i += 2
			} else {
				tokens = append(tokens, shellTok{kind: tokOp, value: string(ch)})
				i++
			}
		default:
			if ch == '$' && i+1 < n && isShellExpansionStart(command[i+1]) {
				markExpansion()
			}
			if strings.IndexByte("*?[{", ch) >= 0 {
				hasUnquotedGlob = true
			}
			if ch == '{' && !prevUnquotedDollar {
				hasUnquotedBrace = true
			}
			prevUnquotedDollar = ch == '$'
			writeByte(ch)
			i++
		}
	}
	if len(pending) > 0 {
		return nil, nil, "unterminated heredoc"
	}
	flush()
	return tokens, subcommands, ""
}

func lexShell(command string) ([]shellTok, []string) {
	toks, subs, _ := lexShellStrict(command)
	return toks, subs
}
