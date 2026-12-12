package docsteps

import (
	"fmt"
	"strings"
)

// CurlCall is one `curl` line of a docs block, read for what it asks of
// Sharko: the method, the path after $SHARKO_URL, and the -d body. curl is
// never run (the suite runs only helm, kubectl and sharko). The suite makes the
// same call with its own HTTP client, so if the docs change a path or a body,
// the suite's call changes with them.
type CurlCall struct {
	Method string
	Path   string
	Body   string // the -d text, "" when there is none
	Line   int    // line of the block where the command starts
}

// curl flags the reader accepts. Anything else is a flag it has never been
// taught to read, and fails.
var curlHeaders = map[string]bool{
	"Authorization: Bearer $SHARKO_TOKEN": true,
	"Content-Type: application/json":      true,
}

// ReadCurlCalls reads every curl command of a block. It accepts only -s, -X,
// -H, -d, the URL, and a `| jq` tail. Comment lines and blank lines are
// skipped. Any other word, flag or shell feature is an error that names the line.
func ReadCurlCalls(body string) ([]CurlCall, error) {
	var calls []CurlCall
	lines := strings.Split(body, "\n")
	for i := 0; i < len(lines); i++ {
		start := i + 1
		l := strings.TrimSpace(lines[i])
		if l == "" || strings.HasPrefix(l, "#") {
			continue
		}
		joined := l
		for strings.HasSuffix(joined, "\\") && i+1 < len(lines) {
			i++
			joined = strings.TrimSuffix(joined, "\\") + " " + strings.TrimSpace(lines[i])
		}
		words, err := splitWords(joined)
		if err != nil {
			return nil, fmt.Errorf("line %d of the block: %v", start, err)
		}
		c, err := readCurlWords(words)
		if err != nil {
			return nil, fmt.Errorf("line %d of the block: %v", start, err)
		}
		c.Line = start
		calls = append(calls, c)
	}
	if len(calls) == 0 {
		return nil, fmt.Errorf("the block holds no curl command")
	}
	return calls, nil
}

func readCurlWords(w []string) (CurlCall, error) {
	var c CurlCall
	if len(w) == 0 || w[0] != "curl" {
		return c, fmt.Errorf("a command that is not curl (%q). The reader only knows curl lines", strings.Join(w, " "))
	}
	explicit, url := "", ""
	for i := 1; i < len(w); i++ {
		switch a := w[i]; {
		case a == "|":
			if i+2 != len(w) || w[i+1] != "jq" {
				return c, fmt.Errorf("the only pipe allowed is a final `| jq`, not `%s`", strings.Join(w[i:], " "))
			}
			i++
		case a == "-s":
		case a == "-X":
			if i+1 >= len(w) {
				return c, fmt.Errorf("-X has no method")
			}
			i++
			explicit = w[i]
		case a == "-H":
			if i+1 >= len(w) {
				return c, fmt.Errorf("-H has no header")
			}
			i++
			if !curlHeaders[w[i]] {
				return c, fmt.Errorf("the header %q is not one the suite knows how to send", w[i])
			}
		case a == "-d":
			if i+1 >= len(w) {
				return c, fmt.Errorf("-d has no body")
			}
			i++
			c.Body = w[i]
		case strings.HasPrefix(a, "$SHARKO_URL/"):
			if url != "" {
				return c, fmt.Errorf("two URLs on one line")
			}
			url = strings.TrimPrefix(a, "$SHARKO_URL")
		default:
			return c, fmt.Errorf("`%s` is not a curl word the reader allows. It allows only -s, -X, -H, -d, the URL and `| jq`", a)
		}
	}
	if url == "" {
		return c, fmt.Errorf("no URL that starts with $SHARKO_URL/")
	}
	if !strings.HasPrefix(url, "/api/v1/") {
		return c, fmt.Errorf("the path %q does not start with /api/v1/", url)
	}
	c.Path = url
	switch {
	case explicit != "":
		c.Method = explicit
	case c.Body != "":
		c.Method = "POST" // what curl does with -d
	default:
		c.Method = "GET"
	}
	return c, nil
}

// splitWords splits one shell line into words the way sh does for the little
// the docs use: single quotes, double quotes (no expansion is done, `$NAME`
// stays as written), and a bare `|` as its own word.
func splitWords(s string) ([]string, error) {
	var out []string
	var cur strings.Builder
	in := false
	flush := func() {
		if in {
			out = append(out, cur.String())
			cur.Reset()
			in = false
		}
	}
	for i := 0; i < len(s); i++ {
		ch := s[i]
		switch {
		case ch == ' ' || ch == '\t':
			flush()
		case ch == '|':
			flush()
			out = append(out, "|")
		case ch == '\'':
			j := strings.IndexByte(s[i+1:], '\'')
			if j < 0 {
				return nil, fmt.Errorf("a ' quote is never closed")
			}
			cur.WriteString(s[i+1 : i+1+j])
			in = true
			i += j + 1
		case ch == '"':
			j := strings.IndexByte(s[i+1:], '"')
			if j < 0 {
				return nil, fmt.Errorf("a \" quote is never closed")
			}
			cur.WriteString(s[i+1 : i+1+j])
			in = true
			i += j + 1
		case ch == ';' || ch == '&' || ch == '>' || ch == '<' || ch == '`':
			return nil, fmt.Errorf("the shell character %q is not allowed", string(ch))
		default:
			cur.WriteByte(ch)
			in = true
		}
	}
	flush()
	return out, nil
}

// Verify is what a cosign block of supply-chain.md asks for: the signer
// identity and the issuer the docs tell a user to check against.
type Verify struct {
	Kind     string // "verify", "verify-blob" or "verify-attestation"
	Target   string // the image, chart or archive word as written (with shell variables)
	Identity string // --certificate-identity-regexp
	Issuer   string // --certificate-oidc-issuer
}

// ReadVerify finds the one cosign command of a block (the other lines are
// shell variables like TAG=v4.1.0) and returns what it checks against. The
// block is never run: it uses shell variables on purpose.
func ReadVerify(body string) (Verify, error) {
	var v Verify
	lines := strings.Split(body, "\n")
	found := false
	for i := 0; i < len(lines); i++ {
		l := strings.TrimSpace(lines[i])
		if !strings.HasPrefix(l, "cosign ") {
			continue
		}
		if found {
			return v, fmt.Errorf("the block has more than one cosign command")
		}
		found = true
		for strings.HasSuffix(l, "\\") && i+1 < len(lines) {
			i++
			l = strings.TrimSuffix(l, "\\") + " " + strings.TrimSpace(lines[i])
		}
		w, err := splitWords(l)
		if err != nil {
			return v, err
		}
		v.Kind = w[1]
		if v.Kind != "verify" && v.Kind != "verify-blob" && v.Kind != "verify-attestation" {
			return v, fmt.Errorf("`cosign %s` is not a check the suite knows", v.Kind)
		}
		if len(w) > 2 {
			v.Target = w[2]
		}
		for j := 3; j < len(w); j++ {
			switch w[j] {
			case "--certificate-identity-regexp":
				j++
				v.Identity = w[j]
			case "--certificate-oidc-issuer":
				j++
				v.Issuer = w[j]
			case "--signature", "--certificate", "--type":
				j++
			default:
				return v, fmt.Errorf("the cosign word `%s` is one the reader does not know", w[j])
			}
		}
	}
	if !found {
		return v, fmt.Errorf("the block has no cosign command")
	}
	if v.Identity == "" || v.Issuer == "" {
		return v, fmt.Errorf("the cosign command has no --certificate-identity-regexp or no --certificate-oidc-issuer")
	}
	return v, nil
}
