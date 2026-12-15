//go:build e2e && install

package install

import "testing"

func TestPinAnswerWhenTheEngineDidNotChange(t *testing.T) {
	same := []byte(`{"v4_repo":true,"bundled_version":"0.5.0","pinned_version":"0.5.0","upgrade_available":false,"message":"engine is up to date at 0.5.0"}`)
	if !enginePinUnchanged("0.5.0", "0.5.0") || enginePinUnchanged("0.4.0", "0.5.0") {
		t.Fatal("enginePinUnchanged is wrong")
	}
	if err := checkPinAnswer(200, same, "0.5.0", "0.5.0"); err != nil {
		t.Fatalf("equal versions with upgrade_available false are the honest answer: %v", err)
	}
	// Equal versions must not claim an upgrade.
	lie := []byte(`{"v4_repo":true,"bundled_version":"0.5.0","pinned_version":"0.5.0","upgrade_available":true}`)
	if checkPinAnswer(200, lie, "0.5.0", "0.5.0") == nil {
		t.Fatal("equal versions with upgrade_available true must fail")
	}
}

func TestPinAnswerWhenTheEngineMoved(t *testing.T) {
	up := []byte(`{"v4_repo":true,"bundled_version":"0.5.0","pinned_version":"0.4.0","upgrade_available":true}`)
	if err := checkPinAnswer(200, up, "0.4.0", "0.5.0"); err != nil {
		t.Fatalf("different versions with upgrade_available true: %v", err)
	}
	none := []byte(`{"v4_repo":true,"bundled_version":"0.5.0","pinned_version":"0.4.0","upgrade_available":false}`)
	if checkPinAnswer(200, none, "0.4.0", "0.5.0") == nil {
		t.Fatal("different versions with upgrade_available false must fail")
	}
	if checkPinAnswer(500, up, "0.4.0", "0.5.0") == nil {
		t.Fatal("status 500 must fail")
	}
}
