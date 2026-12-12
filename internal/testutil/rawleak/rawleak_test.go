package rawleak

import "testing"

func TestContains_StatusIgnoresRandomIds(t *testing.T) {
	ok := []string{
		`{"error":"x","request_id":"req-042ad4b40341e49d"}`,
		`branch upgrade-engine-pin-from-0.0.1-to-0.5.0-340403d0 failed`,
		`branch a-403d0abc and 4030 bytes`,
		`{"request_id":"req-403"}`,
	}
	for _, b := range ok {
		if Contains(b, "403") {
			t.Errorf("false alarm on %q", b)
		}
	}
	bad := []string{
		`403 Forbidden`, `status 403`, `code: 403`, `{"error":"HTTP 403."}`, `(403)`, `403`,
		`{"request_id":"req-1","error":"got 403 Forbidden"}`,
	}
	for _, b := range bad {
		if !Contains(b, "403") {
			t.Errorf("missed a real leak in %q", b)
		}
	}
}

func TestContains_OtherWordsStayPlainSubstring(t *testing.T) {
	if !Contains("a RAW-UPSTREAM-WORDS b", "RAW-UPSTREAM-WORDS") || Contains("abc", "xyz") {
		t.Fatal("plain words must stay a substring check")
	}
	if !Contains("zz403zz", "zz4") {
		t.Fatal("non-status words must stay a substring check")
	}
}
