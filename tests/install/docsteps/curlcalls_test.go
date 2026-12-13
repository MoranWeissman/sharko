package docsteps

import (
	"strings"
	"testing"
)

const goodCurl = `# Compare the pin.
curl -s -H "Authorization: Bearer $SHARKO_TOKEN" \
  "$SHARKO_URL/api/v1/engine/pin" | jq

curl -s -X POST -H "Authorization: Bearer $SHARKO_TOKEN" \
  -H 'Content-Type: application/json' -d '{"dry_run": true}' \
  "$SHARKO_URL/api/v1/engine/pin/upgrade" | jq

curl -s -X POST -H "Authorization: Bearer $SHARKO_TOKEN" \
  -H 'Content-Type: application/json' -d '{}' \
  "$SHARKO_URL/api/v1/engine/pin/upgrade" | jq
`

func TestReadCurlCalls(t *testing.T) {
	got, err := ReadCurlCalls(goodCurl)
	if err != nil {
		t.Fatal(err)
	}
	want := []CurlCall{
		{"GET", "/api/v1/engine/pin", "", 2},
		{"POST", "/api/v1/engine/pin/upgrade", `{"dry_run": true}`, 5},
		{"POST", "/api/v1/engine/pin/upgrade", `{}`, 9},
	}
	if len(got) != 3 {
		t.Fatalf("got %d calls: %+v", len(got), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("call %d: got %+v, wanted %+v", i, got[i], want[i])
		}
	}
}

func TestReadCurlCallsRefuses(t *testing.T) {
	for name, tc := range map[string]struct{ in, want string }{
		"tee":       {`curl -s "$SHARKO_URL/api/v1/x" | jq | tee x`, "only pipe allowed"},
		"tee-first": {`curl -s "$SHARKO_URL/api/v1/x" | tee x`, "only pipe allowed"},
		"flag":      {`curl -sS "$SHARKO_URL/api/v1/x"`, "-sS"},
		"header":    {`curl -s -H "X-Evil: 1" "$SHARKO_URL/api/v1/x"`, "X-Evil"},
		"other-url": {`curl -s "https://example.com/api/v1/x"`, "https://example.com"},
		"no-api":    {`curl -s "$SHARKO_URL/health"`, "/api/v1/"},
		"redirect":  {`curl -s "$SHARKO_URL/api/v1/x" > out`, "not allowed"},
		"not-curl":  {`wget "$SHARKO_URL/api/v1/x"`, "not curl"},
	} {
		if _, err := ReadCurlCalls(tc.in); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: wanted an error with %q, got %v", name, tc.want, err)
		}
	}
	if _, err := ReadCurlCalls("# only a comment\n"); err == nil {
		t.Error("a block with no curl command must fail")
	}
}

const goodVerify = `TAG=v4.1.0
ARCHIVE=sharko_${TAG#v}_linux_amd64.tar.gz
cosign verify-blob ${ARCHIVE} \
  --signature  ${ARCHIVE}.sig \
  --certificate ${ARCHIVE}.pem \
  --certificate-identity-regexp '^https://github\.com/X/y/\.github/workflows/release\.yml@refs/heads/main$' \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com
`

func TestReadVerify(t *testing.T) {
	v, err := ReadVerify(goodVerify)
	if err != nil {
		t.Fatal(err)
	}
	if v.Kind != "verify-blob" || v.Issuer != "https://token.actions.githubusercontent.com" ||
		v.Identity != `^https://github\.com/X/y/\.github/workflows/release\.yml@refs/heads/main$` {
		t.Fatalf("got %+v", v)
	}
	if _, err := ReadVerify("TAG=v1\n"); err == nil {
		t.Error("no cosign line must fail")
	}
	if _, err := ReadVerify(strings.Replace(goodVerify, "--certificate-oidc-issuer https://token.actions.githubusercontent.com", "", 1)); err == nil {
		t.Error("a missing issuer must fail")
	}
	if _, err := ReadVerify(goodVerify + "  --insecure-ignore-tlog\n"); err == nil {
		// the extra line is not a continuation, so it is ignored; a flag on the cosign line is not
		t.Log("a stray line after the command is ignored")
	}
	if _, err := ReadVerify(strings.Replace(goodVerify, "--signature", "--insecure-ignore-tlog --signature", 1)); err == nil {
		t.Error("an unknown cosign flag must fail")
	}
}

// The real docs: the three engine pin calls and the three cosign blocks are
// read with the same readers the upgrade test uses.
func TestRealDocsEnginePinCallsAndVerifyBlocks(t *testing.T) {
	d, probs := Load(repoDocs(t), Manifest)
	if len(probs) > 0 {
		t.Fatalf("%v", probs[0])
	}
	body, err := d.Text("engine-pin-calls")
	if err != nil {
		t.Fatal(err)
	}
	calls, err := ReadCurlCalls(body)
	if err != nil {
		t.Fatalf("%s: %v", d.Source("engine-pin-calls"), err)
	}
	if len(calls) != 3 || calls[0].Method != "GET" || calls[0].Path != "/api/v1/engine/pin" ||
		calls[1].Method != "POST" || calls[1].Path != "/api/v1/engine/pin/upgrade" || calls[1].Body != `{"dry_run": true}` ||
		calls[2].Method != "POST" || calls[2].Path != "/api/v1/engine/pin/upgrade" || calls[2].Body != `{}` {
		t.Fatalf("the engine pin calls in the docs are not the three the upgrade test makes: %+v", calls)
	}
	for id, kind := range map[string]string{"verify-image": "verify", "verify-chart": "verify", "verify-cli": "verify-blob"} {
		body, err := d.Text(id)
		if err != nil {
			t.Fatal(err)
		}
		v, err := ReadVerify(body)
		if err != nil {
			t.Fatalf("%s: %v", d.Source(id), err)
		}
		if v.Kind != kind || v.Issuer != "https://token.actions.githubusercontent.com" || !strings.Contains(v.Identity, "release") {
			t.Errorf("%s: %+v", d.Source(id), v)
		}
	}
}
