package docsteps

import (
	"fmt"
	"strings"
)

// Command is one command of a block, already split into words the way sh
// would split it. It is never given to a shell.
type Command struct {
	Words      []string
	Line       int  // line inside the block where the command starts (1 = first line)
	PipeBase64 bool // the command ended with "| base64 -d": the caller decodes
}

// Text is the command with its words joined by one space. It is for matching
// and for messages, not for running.
func (c Command) Text() string { return strings.Join(c.Words, " ") }

// ShellError says what is not allowed and where, in plain words.
type ShellError struct {
	Line int // line inside the block
	Msg  string
}

func (e *ShellError) Error() string { return fmt.Sprintf("line %d of the block: %s", e.Line, e.Msg) }

// ParseShell turns a block into commands without a shell. It follows sh for
// what it accepts: backslash at the end of a line joins lines, # starts a
// comment at the start of a word, single quotes keep everything, double
// quotes keep everything except backslash before $ ` " \ and a new line, and
// a backslash outside quotes keeps the next character as a plain one.
//
// It refuses everything else that a shell would act on: pipes (except the
// one tail "| base64 -d"), ; & > <, $ and backticks, ( ) groups and shell
// functions, and unquoted * and ?. A word like <name> is a placeholder, not a
// redirect, and is kept as it is.
func ParseShell(body string) ([]Command, error) {
	p := &shParser{src: []rune(body), line: 1}
	return p.run()
}

type shParser struct {
	src  []rune
	pos  int
	line int

	cmds     []Command
	cur      []string // words of the command being read
	curLine  int
	word     []rune
	inWord   bool
	piped    bool
	tail     []string // words after a pipe
	pipeLine int
}

func (p *shParser) fail(msg string) error { return &ShellError{Line: p.line, Msg: msg} }

func (p *shParser) endWord() {
	if !p.inWord {
		return
	}
	w := string(p.word)
	if p.piped {
		p.tail = append(p.tail, w)
	} else {
		p.cur = append(p.cur, w)
	}
	p.word, p.inWord = nil, false
}

func (p *shParser) endCommand() error {
	p.endWord()
	if p.piped {
		if len(p.tail) != 2 || p.tail[0] != "base64" || p.tail[1] != "-d" || len(p.cur) == 0 {
			return &ShellError{Line: p.pipeLine, Msg: "a pipe is not allowed. The one tail the suite knows is `| base64 -d`"}
		}
	}
	if len(p.cur) > 0 {
		p.cmds = append(p.cmds, Command{Words: p.cur, Line: p.curLine, PipeBase64: p.piped})
	}
	p.cur, p.piped, p.tail = nil, false, nil
	return nil
}

func (p *shParser) startWordIfNeeded() {
	if !p.inWord {
		p.inWord = true
		if len(p.cur) == 0 && !p.piped {
			p.curLine = p.line
		}
	}
}

func (p *shParser) peek(n int) rune {
	if p.pos+n < len(p.src) {
		return p.src[p.pos+n]
	}
	return 0
}

// placeholderAt reports the length of a <name> placeholder that starts at pos.
func (p *shParser) placeholderAt() int {
	if p.src[p.pos] != '<' {
		return 0
	}
	for j := p.pos + 1; j < len(p.src); j++ {
		c := p.src[j]
		switch {
		case c == '>':
			if j > p.pos+1 {
				return j - p.pos + 1
			}
			return 0
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9', c == '-', c == '_', c == '.':
		default:
			return 0
		}
	}
	return 0
}

func (p *shParser) run() ([]Command, error) {
	for p.pos < len(p.src) {
		c := p.src[p.pos]
		switch {
		case c == '\\':
			n := p.peek(1)
			if n == '\n' { // line continuation
				p.pos += 2
				p.line++
				continue
			}
			if n == 0 {
				return nil, p.fail("the block ends with a lone backslash")
			}
			p.startWordIfNeeded()
			p.word = append(p.word, n)
			p.pos += 2
		case c == '\'':
			p.startWordIfNeeded()
			p.pos++
			closed := false
			for p.pos < len(p.src) {
				if p.src[p.pos] == '\'' {
					closed = true
					p.pos++
					break
				}
				if p.src[p.pos] == '\n' {
					p.line++
				}
				p.word = append(p.word, p.src[p.pos])
				p.pos++
			}
			if !closed {
				return nil, p.fail("a single quote is never closed")
			}
		case c == '"':
			p.startWordIfNeeded()
			p.pos++
			closed := false
			for p.pos < len(p.src) {
				d := p.src[p.pos]
				if d == '"' {
					closed = true
					p.pos++
					break
				}
				if d == '$' || d == '`' {
					return nil, p.fail("a shell variable or command (`$` or a backtick) is not allowed. The suite does not run a shell")
				}
				if d == '\\' {
					n := p.peek(1)
					switch n {
					case '$', '`', '"', '\\':
						p.word = append(p.word, n)
						p.pos += 2
						continue
					case '\n':
						p.pos += 2
						p.line++
						continue
					}
				}
				if d == '\n' {
					p.line++
				}
				p.word = append(p.word, d)
				p.pos++
			}
			if !closed {
				return nil, p.fail("a double quote is never closed")
			}
		case c == ' ' || c == '\t' || c == '\r':
			p.endWord()
			p.pos++
		case c == '\n':
			if err := p.endCommand(); err != nil {
				return nil, err
			}
			p.line++
			p.pos++
		case c == '#' && !p.inWord:
			for p.pos < len(p.src) && p.src[p.pos] != '\n' {
				p.pos++
			}
		case c == '|':
			if p.peek(1) == '|' {
				return nil, p.fail("`||` is not allowed")
			}
			if p.piped {
				return nil, p.fail("a pipe is not allowed. The one tail the suite knows is `| base64 -d`")
			}
			p.endWord()
			p.piped, p.pipeLine = true, p.line
			p.pos++
		case c == ';':
			return nil, p.fail("`;` is not allowed. Put each command on its own line")
		case c == '&':
			return nil, p.fail("`&` and `&&` are not allowed. Put each command on its own line")
		case c == '>':
			return nil, p.fail("`>` (writing to a file) is not allowed")
		case c == '<':
			n := p.placeholderAt()
			if n == 0 {
				return nil, p.fail("`<` (reading from a file) is not allowed")
			}
			p.startWordIfNeeded()
			p.word = append(p.word, p.src[p.pos:p.pos+n]...)
			p.pos += n
		case c == '$' || c == '`':
			return nil, p.fail("a shell variable or command (`$` or a backtick) is not allowed. The suite does not run a shell")
		case c == '(' || c == ')':
			return nil, p.fail("`( )` (a group, a sub-shell or a shell function) is not allowed")
		case c == '*' || c == '?':
			return nil, p.fail("`*` and `?` (file name patterns) are not allowed outside quotes")
		default:
			p.startWordIfNeeded()
			p.word = append(p.word, c)
			p.pos++
		}
	}
	if err := p.endCommand(); err != nil {
		return nil, err
	}
	return p.cmds, nil
}
