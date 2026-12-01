package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	corev1 "k8s.io/api/core/v1"

	"github.com/MoranWeissman/sharko/internal/orchestrator"
	"github.com/MoranWeissman/sharko/internal/takeover"
)

// CLUSTERS-4: a cluster already in Sharko's list with nothing that says how
// it got there (no login, no secrets-store path, no "added by") may be left
// from an older adopt or take over that did not finish. The take over door
// must word the clash as "it may be either", not "a different cluster".
func TestTakeoverPreflight_OlderJoinShapedEntry_SaysItMayBeEither_CLUSTERS4(t *testing.T) {
	cases := []struct {
		name       string
		list       string
		wantDetail string
		wantDo     string
	}{
		{
			name:       "older-shaped entry",
			list:       "clusters:\n  - name: prod-eu\n",
			wantDetail: `Sharko already has a cluster called "prod-eu" in its list. It may be from an older adopt or take over that did not finish, or it may be a different cluster with the same name.`,
			wantDo:     `If it is this cluster: remove "prod-eu" from Sharko and keep its ArgoCD connection, then take it over again once that pull request has merged. If it is a different cluster: rename one of them so the names do not clash.`,
		},
		{
			name:       "entry with a login recorded",
			list:       "clusters:\n  - name: prod-eu\n    credsSource: eks-token\n",
			wantDetail: `Sharko already has a different cluster called "prod-eu".`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gp := newTakeoverFakeGP()
			gp.files[orchestrator.V4ManagedClustersPath] = []byte(tc.list)
			_, router, _ := takeoverTestServer(t, gp,
				[]*corev1.Secret{brownfieldSecret("prod-eu", nil, nil)}, fakeAppSetReader{})

			w := httptest.NewRecorder()
			router.ServeHTTP(w, roleReq(http.MethodGet, "/api/v1/clusters/prod-eu/takeover/preflight", "operator", nil))
			if w.Code != http.StatusOK {
				t.Fatalf("preflight: got %d, want 200 (body=%s)", w.Code, w.Body.String())
			}
			var report takeover.Report
			if err := json.Unmarshal(w.Body.Bytes(), &report); err != nil {
				t.Fatalf("decode report: %v", err)
			}
			for _, f := range report.Findings {
				if f.ID != takeover.FindingNameCollision {
					continue
				}
				if f.Status != takeover.StatusBlocked {
					t.Errorf("name check status = %q, want %q", f.Status, takeover.StatusBlocked)
				}
				if tc.wantDo != "" {
					if f.Detail != tc.wantDetail {
						t.Errorf("Detail =\n  %q\nwant\n  %q", f.Detail, tc.wantDetail)
					}
					if f.WhatToDo != tc.wantDo {
						t.Errorf("WhatToDo =\n  %q\nwant\n  %q", f.WhatToDo, tc.wantDo)
					}
				} else if len(f.Detail) < len(tc.wantDetail) || f.Detail[:len(tc.wantDetail)] != tc.wantDetail {
					t.Errorf("Detail = %q, want it to start with %q", f.Detail, tc.wantDetail)
				}
				return
			}
			t.Fatalf("no name-collision finding in the report: %s", w.Body.String())
		})
	}
}
