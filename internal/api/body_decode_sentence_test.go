package api

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// LO-81: one plain sentence for a bad request body, never Go words.
func TestFriendlyBodyDecodeError_Sentences_LO81(t *testing.T) {
	type body struct {
		Name string `json:"name"`
		N    int    `json:"n"`
	}
	decode := func(in string, strict bool) error {
		d := json.NewDecoder(strings.NewReader(in))
		if strict {
			d.DisallowUnknownFields()
		}
		var b body
		return d.Decode(&b)
	}
	cases := []struct {
		name string
		err  error
		want string
	}{
		{"empty", decode("", false), "request body is empty: send a JSON body"},
		{"syntax", decode("{nope", false), "request body is not valid JSON"},
		{"wrong type", decode(`{"name": 5}`, false), `the "name" field in the request body has the wrong kind of value: it must be text`},
		{"wrong type number", decode(`{"n": "x"}`, false), `the "n" field in the request body has the wrong kind of value: it must be a number`},
		{"unknown field", decode(`{"zzz": 1}`, true), `request body has a field Sharko does not know: "zzz"`},
		{"eof", io.ErrUnexpectedEOF, "request body is not valid JSON"},
	}
	for _, c := range cases {
		if c.err == nil {
			t.Fatalf("%s: decode did not fail", c.name)
		}
		got := friendlyBodyDecodeError(c.err)
		if got != c.want {
			t.Errorf("%s: got %q want %q", c.name, got, c.want)
		}
		for _, bad := range []string{"json:", "cannot unmarshal", "Go struct", "Go value", "unexpected end", "invalid character", "EOF", "map[string]"} {
			if strings.Contains(got, bad) {
				t.Errorf("%s: raw Go wording %q in %q", c.name, bad, got)
			}
		}
	}
}

// No handler may put err.Error() of a body decode into the answer.
func TestNoHandlerShowsRawDecodeError_LO81(t *testing.T) {
	files, _ := filepath.Glob("*.go")
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		b, _ := os.ReadFile(f)
		if strings.Contains(string(b), `"invalid request body: "+err.Error()`) {
			t.Errorf("%s still shows the raw decode error to the caller; use friendlyBodyDecodeError(err)", f)
		}
		// The old fixed words too: they do not say what was wrong. A decode
		// added by another story after the LO-81 sweep (the password reset
		// body, LO-21) came back with them at the join.
		if strings.Contains(string(b), `"invalid request body"`) {
			t.Errorf("%s still answers a bad body with \"invalid request body\"; use friendlyBodyDecodeError(err)", f)
		}
	}
}
