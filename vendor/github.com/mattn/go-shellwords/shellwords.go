package shellwords

import (
	"errors"
	"os"
	"strings"
	"unicode/utf8"
)

var (
	ParseEnv      bool = false
	ParseBacktick bool = false
	ParseComment  bool = false
)

var errInvalidCmdLine = errors.New("invalid command line string")

func isSpace(r rune) bool {
	switch r {
	case ' ', '\t', '\r', '\n':
		return true
	}
	return false
}

// isEnvNameRune reports whether r can be part of a variable name. As in a
// shell, a name is made of ASCII letters, digits and '_' only, so $FOOé is
// $FOO followed by "é".
func isEnvNameRune(r rune) bool {
	return ('a' <= r && r <= 'z') || ('A' <= r && r <= 'Z') || ('0' <= r && r <= '9') || r == '_'
}

func isDigit(r rune) bool {
	return '0' <= r && r <= '9'
}

// parseEnvName parses the variable reference that follows a '$' at the start
// of s, either NAME or {NAME}. A line continuation (backslash-newline) can
// appear anywhere in it and is skipped, as in a shell. It returns the name and
// the number of bytes of s consumed, or ok == false if s does not start with a
// reference.
func parseEnvName(s string) (name string, n int, ok bool) {
	// next returns the offset of the first byte at or after i that is not
	// part of a line continuation.
	next := func(i int) int {
		for strings.HasPrefix(s[i:], "\\\n") {
			i += 2
		}
		return i
	}
	braced := strings.HasPrefix(s[next(0):], "{")
	if braced {
		n = next(0) + 1
	}
	// The name is s[start:end] without its continuations. Only name runes
	// and skipped continuations lie in between, so removing every
	// backslash-newline is exact, and the common case allocates nothing.
	start := next(n)
	end := start
	for {
		i := next(n)
		r, size := utf8.DecodeRuneInString(s[i:])
		if size == 0 || !isEnvNameRune(r) {
			break
		}
		n = i + size
		end = n
		// A name can't start with a digit: $1abc is $1 followed by abc.
		if !braced && i == start && isDigit(r) {
			break
		}
	}
	name = strings.ReplaceAll(s[start:end], "\\\n", "")
	if braced {
		n = next(n)
		// An empty name, as in ${}, is not a reference, and neither is
		// one like ${1abc}. ${10} is.
		if end == start || n >= len(s) || s[n] != '}' ||
			(isDigit(rune(name[0])) && strings.TrimLeft(name, "0123456789") != "") {
			return "", 0, false
		}
		return name, n + 1, true
	}
	if end == start {
		return "", 0, false
	}
	return name, n, true
}

type Parser struct {
	ParseEnv      bool
	ParseBacktick bool
	ParseComment  bool
	Position      int
	Dir           string
	excludedSep   []rune

	// If ParseEnv is true, use this for getenv.
	// If nil, use os.Getenv.
	Getenv func(string) string
}

func NewParser() *Parser {
	return &Parser{
		ParseEnv:      ParseEnv,
		ParseBacktick: ParseBacktick,
		ParseComment:  ParseComment,
		Position:      0,
		Dir:           "",
		excludedSep:   []rune{},
	}
}

type argType int

const (
	argNo argType = iota
	argSingle
	argQuoted
)

// isExcluded checks if separator should be ignored
func (p *Parser) isExcluded(r rune) bool {
	for _, v := range p.excludedSep {
		if v == r {
			return true
		}
	}
	return false
}

// SetExcludeSeparators indicates the parser to ignore provided separators when parsing
// example: parser.SetExcludeSeparators(';','\t')
func (p *Parser) SetExcludeSeparators(r ...rune) {
	p.excludedSep = r
}

// ExcludedSeparators returns excluded separators
func (p *Parser) ExcludedSeparators() []rune {
	return p.excludedSep
}

func (p *Parser) Parse(line string) ([]string, error) {
	args, _, err := p.parse(line, false)
	return args, err
}

// parse splits line into words. If withQuotedAt is true, it also reports
// for each word the byte offset of its first character that came from
// quoting, escaping or an expansion, or -1 if the whole word is plain text.
// Words after assignment position ends are marked with 0 as well.
func (p *Parser) parse(line string, withQuotedAt bool) ([]string, []int, error) {
	args := make([]string, 0, 1+len(line)/8)
	var quotedAts []int
	buf := make([]byte, 0, len(line))
	var escaped, doubleQuoted, singleQuoted, backQuote, dollarQuote, comment bool
	var backtick []byte
	// Number of '(' inside the open $(...) that are not closed yet.
	dollarDepth := 0
	// Whether the open $(...) is inside a single or double quoted string
	// of its own, where '(' and ')' do not count.
	var dollarSingle, dollarDouble bool

	pos := -1
	got := argNo
	// Whether the pending token contains any quoted or escaped character.
	tokenQuoted := false
	// Whether the pending token contains output of a command substitution
	// or an environment variable expansion.
	substituted := false
	// Byte offset in buf of the first character of the pending token that
	// came from quoting, escaping or an expansion, or -1 if there is none.
	quotedAt := -1
	markQuoted := func() {
		if quotedAt < 0 {
			quotedAt = len(buf)
		}
	}
	// Whether every word so far was an assignment, so the pending token is
	// still in assignment position. Only tracked when withQuotedAt is true.
	assignPos := withQuotedAt
	// Whether the previous character was an unquoted, unescaped '$'.
	afterDollar := false
	// Byte offset in line up to which characters were already consumed.
	skip := 0
	// Number of line continuation characters dropped inside the pending
	// token, so a redirect prefix can still point at its source offset.
	continued := 0

	getenv := p.Getenv
	if getenv == nil {
		getenv = os.Getenv
	}

	flush := func() {
		// A command word ends assignment position even if expansion removes it.
		if assignPos && (got != argNo || substituted) && !isAssignment(string(buf), quotedAt) {
			assignPos = false
		}
		if got == argQuoted || (got != argNo && len(buf) > 0) {
			args = append(args, string(buf))
			if withQuotedAt {
				quotedAts = append(quotedAts, quotedAt)
			}
		}
		buf = buf[:0]
		got = argNo
		tokenQuoted = false
		substituted = false
		quotedAt = -1
		continued = 0
		if withQuotedAt && !assignPos {
			quotedAt = 0
		}
	}

	i := -1
loop:
	for idx, r := range line {
		i++

		if idx < skip {
			continue
		}

		prevDollar := afterDollar
		afterDollar = false

		if comment {
			if r == '\n' {
				comment = false
				// Defensive only: a comment can begin just when got == argNo,
				// which is reached solely through flush (which clears this
				// flag), and nothing inside a comment sets it. Kept so the
				// invariant survives if either of those ever changes.
				tokenQuoted = false
			}
			continue
		}

		if escaped {
			escaped = false
			// A backslash-newline is a line continuation: both characters
			// are removed, as if they were never there.
			if r == '\n' && !backQuote && !dollarQuote {
				if len(buf) > 0 {
					continued += 2
				}
				afterDollar = prevDollar
				continue
			}
			tokenQuoted = true
			markQuoted()
			if backQuote || dollarQuote {
				buf = append(buf, '\\')
				buf = append(buf, string(r)...)
				backtick = append(backtick, '\\')
				backtick = append(backtick, string(r)...)
				if got == argNo {
					got = argSingle
				}
				continue
			}
			if r == 't' {
				r = '\t'
			}
			if r == 'n' {
				r = '\n'
			}
			buf = append(buf, string(r)...)
			if got == argNo {
				got = argSingle
			}
			continue
		}

		if r == '\\' {
			if singleQuoted {
				buf = append(buf, '\\')
			} else if dollarSingle {
				buf = append(buf, '\\')
				backtick = append(backtick, '\\')
			} else {
				escaped = true
				// Keep a '$' before a line continuation, so that
				// "$\<newline>(" still opens a substitution.
				afterDollar = prevDollar
			}
			continue
		}

		if p.isExcluded(r) {
			if got == argNo {
				got = argSingle
			}
			buf = append(buf, string(r)...)
			if backQuote || dollarQuote {
				backtick = append(backtick, string(r)...)
			}
			continue
		}

		if isSpace(r) {
			if singleQuoted || doubleQuoted || backQuote || dollarQuote {
				buf = append(buf, byte(r))
				if backQuote || dollarQuote {
					backtick = append(backtick, byte(r))
				}
			} else {
				flush()
			}
			continue
		}

		switch r {
		case '`':
			if !singleQuoted && !doubleQuoted && !dollarQuote {
				if p.ParseBacktick {
					if backQuote {
						out, err := shellRun(string(backtick), p.Dir)
						if err != nil {
							return nil, nil, err
						}
						buf = append(buf[:len(buf)-len(backtick)], out...)
						substituted = true
					} else {
						markQuoted()
					}
					backtick = backtick[:0]
					backQuote = !backQuote
					continue
				}
				backtick = backtick[:0]
				backQuote = !backQuote
			}

		case ')':
			if !singleQuoted && !doubleQuoted && !backQuote {
				// A quoted ')' does not end the substitution: $(echo ")").
				if dollarSingle || dollarDouble {
					break
				}
				// This closes a nested group, as in $(dirname $(pwd)),
				// not the substitution itself.
				if dollarQuote && dollarDepth > 0 {
					dollarDepth--
					break
				}
				if p.ParseBacktick {
					// Security fix:
					// A bare ')' must never open dollarQuote state.
					// Preserve prior behavior by rejecting unmatched ')'
					// when command substitution parsing is enabled.
					if !dollarQuote {
						return nil, nil, errInvalidCmdLine
					}

					out, err := shellRun(string(backtick), p.Dir)
					if err != nil {
						return nil, nil, err
					}

					// Defensive guard: valid $(...) implies the buffer must contain
					// the "$(" prefix plus the collected command body.
					if len(buf) < len(backtick)+2 {
						return nil, nil, errInvalidCmdLine
					}

					buf = append(buf[:len(buf)-len(backtick)-2], out...)
					substituted = true
					backtick = backtick[:0]
					dollarQuote = false
					continue
				}

				// Backtick parsing disabled:
				// A bare ')' is a syntax error, consistent with '(' handling.
				// Only close an already-open $(...) region.
				if !dollarQuote {
					return nil, nil, errInvalidCmdLine
				}

				buf = append(buf, ')')
				backtick = backtick[:0]
				dollarQuote = false
				if got == argNo {
					got = argSingle
				}
				continue
			}

		case '(':
			if !singleQuoted && !doubleQuoted && !backQuote {
				if dollarQuote {
					// A nested $( or ( is part of the command, so the
					// substitution ends only at the matching ')'.
					if !dollarSingle && !dollarDouble {
						dollarDepth++
					}
					break
				}
				if prevDollar {
					dollarQuote = true
					if p.ParseBacktick && quotedAt < 0 {
						quotedAt = len(buf) - 1
					}
					buf = append(buf, '(')
					continue
				} else {
					return nil, nil, errInvalidCmdLine
				}
			}

		case '"':
			if dollarQuote && !dollarSingle {
				dollarDouble = !dollarDouble
			}
			if !singleQuoted && !dollarQuote && !backQuote {
				if doubleQuoted {
					got = argQuoted
				}
				markQuoted()
				doubleQuoted = !doubleQuoted
				tokenQuoted = true
				continue
			}

		case '\'':
			if dollarQuote && !dollarDouble {
				dollarSingle = !dollarSingle
			}
			if !doubleQuoted && !dollarQuote && !backQuote {
				if singleQuoted {
					got = argQuoted
				}
				markQuoted()
				singleQuoted = !singleQuoted
				tokenQuoted = true
				continue
			}

		case ';', '&', '|', '<', '>':
			if !(escaped || singleQuoted || doubleQuoted || backQuote || dollarQuote) {
				// A file descriptor number is only a redirect prefix while it
				// is unquoted; quoting makes it an ordinary argument. Output of
				// a command substitution is never one either, and its length
				// does not match the source text.
				if (r == '>' || r == '<') && len(buf) > 0 && !tokenQuoted && !substituted {
					isDigits := true
					for _, c := range buf {
						if c < '0' || c > '9' {
							isDigits = false
							break
						}
					}
					if isDigits {
						i -= len(buf) + continued
						got = argNo
					}
				}
				pos = i
				break loop
			}
		case '$':
			if p.ParseEnv && !singleQuoted && !backQuote && !dollarQuote {
				name, n, ok := parseEnvName(line[idx+1:])
				if !ok {
					break
				}
				skip = idx + 1 + n
				value := getenv(name)
				// A shell does not split the value of an assignment, so
				// FOO=$X stays one word even if X contains spaces.
				inAssignment := assignPos && isAssignment(string(buf), quotedAt)
				// Even an empty expansion keeps the word from being an
				// assignment, as in a shell.
				markQuoted()
				if doubleQuoted || inAssignment {
					buf = append(buf, value...)
				} else {
					// Split the value into fields, but never interpret its
					// contents as shell syntax.
					for i := 0; i < len(value); i++ {
						c := value[i]
						if isSpace(rune(c)) && !p.isExcluded(rune(c)) {
							flush()
							// The rest of the token still comes from a word
							// with an expansion before it, so it can never
							// be an assignment: ${X}A=1 with X=" ".
							quotedAt = 0
							continue
						}
						markQuoted()
						buf = append(buf, c)
						if got == argNo {
							got = argSingle
						}
					}
				}
				substituted = true
				continue
			}

		case '#':
			if p.ParseComment && got == argNo && !substituted && !(escaped || singleQuoted || doubleQuoted || backQuote || dollarQuote) {
				comment = true
				continue loop
			}
		}

		if got == argNo {
			got = argSingle
		}
		buf = append(buf, string(r)...)
		if backQuote || dollarQuote {
			backtick = append(backtick, string(r)...)
		}
		afterDollar = r == '$' && !(singleQuoted || doubleQuoted || backQuote || dollarQuote)
	}

	flush()

	if escaped || singleQuoted || doubleQuoted || backQuote || dollarQuote {
		return nil, nil, errInvalidCmdLine
	}

	p.Position = pos

	return args, quotedAts, nil
}

func (p *Parser) ParseWithEnvs(line string) (envs []string, args []string, err error) {
	_args, quotedAts, err := p.parse(line, true)
	if err != nil {
		return nil, nil, err
	}
	envs = []string{}
	args = []string{}
	parsingEnv := true
	for i, arg := range _args {
		if parsingEnv && isAssignment(arg, quotedAts[i]) {
			envs = append(envs, arg)
		} else {
			if parsingEnv {
				parsingEnv = false
			}
			args = append(args, arg)
		}
	}
	return envs, args, nil
}

// isAssignment reports whether word, whose first quoted, escaped or expanded
// byte is at quotedAt (-1 if none), is a NAME=value assignment. Only a word
// whose name and '=' are plain text is one; "A=1", A\=1 or the result of an
// expansion is an ordinary word.
func isAssignment(word string, quotedAt int) bool {
	return isEnv(word) && (quotedAt < 0 || quotedAt > strings.IndexByte(word, '='))
}

func isEnv(arg string) bool {
	i := strings.IndexByte(arg, '=')
	if i <= 0 {
		return false
	}
	for j := 0; j < i; j++ {
		c := arg[j]
		if c == '_' || ('a' <= c && c <= 'z') || ('A' <= c && c <= 'Z') || (j > 0 && '0' <= c && c <= '9') {
			continue
		}
		return false
	}
	return true
}

func Parse(line string) ([]string, error) {
	return NewParser().Parse(line)
}

func ParseWithEnvs(line string) (envs []string, args []string, err error) {
	return NewParser().ParseWithEnvs(line)
}
