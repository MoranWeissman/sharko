package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/MoranWeissman/sharko/internal/capabilities"
)

// LO-23: Sharko's own AWS identity ARN holds the AWS account number. Only
// an admin may read it. A viewer or an operator still learns that Sharko
// has an AWS identity and how (detected + method), because the
// register-cluster screen needs that, but not the ARN itself.

const lo23FakeARN = "arn:aws:iam::000000000000:role/sharko-lo23"

func lo23Caps(t *testing.T, role string) (map[string]any, string) {
	t.Helper()
	s := &Server{}
	s.awsDetector = capabilities.NewStaticAWSDetector(capabilities.AWSIdentity{
		Detected:    true,
		Method:      "irsa",
		IdentityARN: lo23FakeARN,
	})
	req := httptest.NewRequest(http.MethodGet, "/api/v1/system/capabilities", nil)
	if role != "" {
		req = withRole(req, role)
	}
	rw := httptest.NewRecorder()
	s.handleGetSystemCapabilities(rw, req)
	if rw.Code != http.StatusOK {
		t.Fatalf("%s: status = %d, want 200; body = %s", role, rw.Code, rw.Body.String())
	}
	var body struct {
		AWS map[string]any `json:"aws"`
	}
	if err := json.Unmarshal(rw.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v; body = %s", err, rw.Body.String())
	}
	return body.AWS, rw.Body.String()
}

func TestLO23_ViewerAndOperatorDoNotGetTheIdentityARN(t *testing.T) {
	for _, role := range []string{"viewer", "operator"} {
		aws, raw := lo23Caps(t, role)
		if _, ok := aws["identity_arn"]; ok {
			t.Errorf("%s got identity_arn; it must be admin only. body = %s", role, raw)
		}
		if strings.Contains(raw, "000000000000") {
			t.Errorf("%s answer still carries the account number: %s", role, raw)
		}
		if aws["detected"] != true {
			t.Errorf("%s: detected = %v, want true (only the ARN is hidden)", role, aws["detected"])
		}
		if aws["method"] != "irsa" {
			t.Errorf("%s: method = %v, want irsa (only the ARN is hidden)", role, aws["method"])
		}
	}
}

func TestLO23_AdminGetsTheIdentityARN(t *testing.T) {
	aws, raw := lo23Caps(t, "admin")
	if aws["identity_arn"] != lo23FakeARN {
		t.Errorf("admin identity_arn = %v, want %s; body = %s", aws["identity_arn"], lo23FakeARN, raw)
	}
}

// With no login at all (auth not configured) every caller counts as admin,
// the same as everywhere else, so the ARN is shown.
func TestLO23_NoAuthConfiguredStillShowsTheARN(t *testing.T) {
	aws, raw := lo23Caps(t, "")
	if aws["identity_arn"] != lo23FakeARN {
		t.Errorf("no-auth identity_arn = %v, want %s; body = %s", aws["identity_arn"], lo23FakeARN, raw)
	}
}
