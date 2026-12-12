// Package rawleak is for tests that check an answer does not carry a raw
// word from the other side (an HTTP status, a host name, a library message).
//
// A bare status such as "403" must not match inside the random ids Sharko
// makes itself (request ids, branch names with a hex suffix): those hold
// "403" by chance about one run in a few hundred.
package rawleak

import (
	"regexp"
	"strings"
)

var (
	requestID = regexp.MustCompile(`"request_id"\s*:\s*"[^"]*"`)
	statusNum = regexp.MustCompile(`^[1-5][0-9]{2}$`)
)

// Contains reports whether body carries banned.
//
// A banned word that is three digits (a status code) matches only as a
// whole token: not touching a letter, digit or underscore, so
// "req-042ad4b40341e49d" and "...-340403d0" do not match but
// "403 Forbidden", "status 403" and "code: 403" do. The value of any
// "request_id" field is removed first. Every other banned word is a plain
// substring check, as before.
func Contains(body, banned string) bool {
	if !statusNum.MatchString(banned) {
		return strings.Contains(body, banned)
	}
	body = requestID.ReplaceAllString(body, `"request_id":""`)
	return regexp.MustCompile(`(^|[^0-9A-Za-z_])` + banned + `([^0-9A-Za-z_]|$)`).MatchString(body)
}
