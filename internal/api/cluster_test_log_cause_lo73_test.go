package api

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/MoranWeissman/sharko/internal/credsafe"
)

// LO-73 (the log-line part): when Test connection could not read a cluster's
// login, the server log line "[cluster-test] failed" was written BEFORE the
// real cause was picked. So the log said the general "The server log for
// this request id says which step failed." sentence while the answer named
// the cause (no AWS login, login turned down, no answer from AWS). Now the
// log line says the same sentence the answer says, and still carries none of
// the store's own words.

// clusterTestFailedLogError returns the "error" field of the one
// "[cluster-test] failed" line in the captured log.
func clusterTestFailedLogError(t *testing.T, logs string) string {
	t.Helper()
	found := ""
	n := 0
	for _, line := range strings.Split(strings.TrimSpace(logs), "\n") {
		var rec map[string]interface{}
		if err := json.Unmarshal([]byte(line), &rec); err != nil {
			continue
		}
		if rec["msg"] != "[cluster-test] failed" {
			continue
		}
		n++
		found, _ = rec["error"].(string)
	}
	if n != 1 {
		t.Fatalf("want exactly one [cluster-test] failed line, got %d; logs:\n%s", n, logs)
	}
	return found
}

func TestTestCluster_LogLineSaysTheSameCauseAsTheAnswer_LO73(t *testing.T) {
	for _, tc := range roundTAWSCases() {
		t.Run(tc.name, func(t *testing.T) {
			var body string
			logs := captureSlog(t, func() {
				_, body = testClusterSuggestions(t, roundTProvider(tc.err), roundTCluster)
			})
			var resp testClusterResponse
			if err := json.Unmarshal([]byte(body), &resp); err != nil {
				t.Fatal(err)
			}
			got := clusterTestFailedLogError(t, logs)
			if got != tc.want {
				t.Errorf("log error field:\n got: %q\nwant: %q", got, tc.want)
			}
			if got != resp.ErrorMessage {
				t.Errorf("the log says %q but the answer says %q", got, resp.ErrorMessage)
			}
			if strings.Contains(got, oldTestRequestIDWords) {
				t.Errorf("the log line still says the general sentence: %q", got)
			}
			assertNoAWSWords(t, "the log", logs)
		})
	}

	// Any other store failure: the answer and the log both keep the general
	// sentence, and the store's words never reach either.
	t.Run("some other store failure", func(t *testing.T) {
		var body string
		logs := captureSlog(t, func() {
			_, body = testClusterSuggestions(t, &recordingCredProvider{err: credsafe.Mark(errors.New("zz9-other-store-words"))}, roundTCluster)
		})
		if got := clusterTestFailedLogError(t, logs); got != credsafe.Message {
			t.Errorf("log error field = %q, want %q", got, credsafe.Message)
		}
		if strings.Contains(logs, "zz9-other-store-words") || strings.Contains(body, "zz9-other-store-words") {
			t.Errorf("the store's words leaked")
		}
	})
}
