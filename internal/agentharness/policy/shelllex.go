package policy

import "strings"

type tokKind int

const (
	tokWord tokKind = iota
	tokOp
	tokRedir
)

type shellTok struct {
	kind    tokKind
	value   string
	heredoc string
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

// extractDollarParen returns the body of the $( ... ) starting at start and
// the index just past it.
func extractDollarParen(text string, start int) (string, int) {
	depth, i, n := 1, start+2, len(text)
	inSQ, inDQ := false, false
	for i < n && depth > 0 {
		ch := text[i]
		switch {
		case inSQ:
			if ch == '\'' {
				inSQ = false
			}
		case inDQ:
			if ch == '\\' && i+1 < n {
				i += 2
				continue
			}
			if ch == '"' {
				inDQ = false
			}
		default:
			if ch == '\\' && i+1 < n {
				i += 2
				continue
			}
			switch ch {
			case '\'':
				inSQ = true
			case '"':
				inDQ = true
			case '(':
				depth++
			case ')':
				depth--
				if depth == 0 {
					return text[start+2 : i], i + 1
				}
			}
		}
		i++
	}
	return text[min(start+2, n):min(i, n)], i
}

func extractBacktick(text string, start int) (string, int) {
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
			return buf.String(), i + 1
		}
		buf.WriteByte(ch)
		i++
	}
	return buf.String(), i
}

func readHeredocDelim(text string, pos int) (string, int) {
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
			if pos < n {
				pos++
			}
		case ch == '\\' && pos+1 < n:
			delim.WriteByte(text[pos+1])
			pos += 2
		default:
			delim.WriteByte(ch)
			pos++
		}
	}
	return delim.String(), pos
}

type pendingHeredoc struct {
	delim     string
	stripTabs bool
	tok       int
}

// lexShell splits a command line into words, operators and redirections, and
// returns the bodies of command substitutions separately.
func lexShell(command string) ([]shellTok, []string) {
	var (
		tokens      []shellTok
		subcommands []string
		buf         strings.Builder
		quoted      bool
		pending     []pendingHeredoc
	)
	flush := func() {
		if buf.Len() > 0 || quoted {
			tokens = append(tokens, shellTok{kind: tokWord, value: buf.String()})
			buf.Reset()
			quoted = false
		}
	}
	substitution := func(i int) int {
		var inner string
		var next int
		if command[i] == '`' {
			inner, next = extractBacktick(command, i)
		} else {
			inner, next = extractDollarParen(command, i)
		}
		subcommands = append(subcommands, inner)
		buf.WriteString(command[i:next])
		return next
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
						break
					}
					body = append(body, line)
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
			if i+1 >= n {
				i++
			} else if command[i+1] == '\n' {
				i += 2
			} else {
				buf.WriteByte(command[i+1])
				quoted = true
				i += 2
			}
		case ch == '\'':
			quoted = true
			i++
			if end := strings.IndexByte(command[i:], '\''); end >= 0 {
				buf.WriteString(command[i : i+end])
				i += end + 1
			} else {
				buf.WriteString(command[i:])
				i = n
			}
		case ch == '"':
			quoted = true
			i++
			for i < n && command[i] != '"' {
				c := command[i]
				switch {
				case c == '\\' && i+1 < n && strings.IndexByte("\"\\$`\n", command[i+1]) >= 0:
					if command[i+1] != '\n' {
						buf.WriteByte(command[i+1])
					}
					i += 2
				case at(command, i, "$(") || c == '`':
					i = substitution(i)
				default:
					buf.WriteByte(c)
					i++
				}
			}
			if i < n {
				i++
			}
		case at(command, i, "$(") || ch == '`':
			i = substitution(i)
		case ch == '&' && buf.Len() == 0 && !quoted && i+1 < n && command[i+1] == '>':
			if at(command, i, "&>>") {
				tokens = append(tokens, shellTok{kind: tokRedir, value: "&>>"})
				i += 3
			} else {
				tokens = append(tokens, shellTok{kind: tokRedir, value: "&>"})
				i += 2
			}
		case (ch == '>' || ch == '<') && !quoted && (buf.Len() == 0 || isASCIIDigits(buf.String())):
			fd := buf.String()
			buf.Reset()
			switch {
			case at(command, i, "<<<"):
				tokens = append(tokens, shellTok{kind: tokRedir, value: fd + "<<<"})
				i += 3
			case at(command, i, "<<"):
				op := "<<"
				if at(command, i, "<<-") {
					op = "<<-"
				}
				var delim string
				delim, i = readHeredocDelim(command, i+len(op))
				pending = append(pending, pendingHeredoc{delim, op == "<<-", len(tokens)})
				tokens = append(tokens, shellTok{kind: tokRedir, value: fd + op})
			case at(command, i, ">>") || at(command, i, ">|") || at(command, i, ">&") || at(command, i, "<>") || at(command, i, "<&"):
				tokens = append(tokens, shellTok{kind: tokRedir, value: fd + command[i:i+2]})
				i += 2
			default:
				tokens = append(tokens, shellTok{kind: tokRedir, value: fd + string(ch)})
				i++
			}
		case strings.IndexByte(";|&()", ch) >= 0:
			flush()
			if at(command, i, "&&") || at(command, i, "||") || at(command, i, "|&") {
				tokens = append(tokens, shellTok{kind: tokOp, value: command[i : i+2]})
				i += 2
			} else {
				tokens = append(tokens, shellTok{kind: tokOp, value: string(ch)})
				i++
			}
		default:
			buf.WriteByte(ch)
			i++
		}
	}
	flush()
	return tokens, subcommands
}
