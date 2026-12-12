package main

import (
	"encoding/json"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"
)

// The quickstart's first add-on command: add cert-manager and switch it on
// for a cluster, with the setting it needs and the confirmation.
func TestAddToCatalog_EnableOn_SendsYesAndValues(t *testing.T) {
	var got map[string]interface{}
	startCLITestServer(t, func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(b, &got)
		jsonReply(w, 201, map[string]interface{}{"pr_url": "https://git.example/pr/1"})
	})
	resetFlags(addToCatalogCmd)
	setFlags(t, addToCatalogCmd, map[string]string{"version": "1.14.5", "enable-on": "my-cluster", "yes": "true"})
	setRepeatedFlag(t, addToCatalogCmd, "set", "installCRDs=true", "a.b=3", "name=x")
	setFlags(t, addToCatalogCmd, map[string]string{"from-marketplace": "true"})
	if _, err := captureStdoutT(t, func() error { return addToCatalogCmd.RunE(addToCatalogCmd, []string{"cert-manager"}) }); err != nil {
		t.Fatal(err)
	}
	if got["yes"] != true || got["enable_on_cluster"] != "my-cluster" {
		t.Errorf("yes and the cluster must be sent: %v", got)
	}
	addon := got["addons"].([]interface{})[0].(map[string]interface{})
	want := map[string]interface{}{"installCRDs": true, "a": map[string]interface{}{"b": float64(3)}, "name": "x"}
	if !reflect.DeepEqual(addon["values"], want) {
		t.Errorf("values = %v, want %v", addon["values"], want)
	}
}

func TestAddToCatalog_EnableOnWithoutYes_SaysHowToConfirm(t *testing.T) {
	called := false
	startCLITestServer(t, func(w http.ResponseWriter, r *http.Request) { called = true })
	resetFlags(addToCatalogCmd)
	setFlags(t, addToCatalogCmd, map[string]string{"version": "1.14.5", "enable-on": "my-cluster", "from-marketplace": "true"})
	_, err := captureStdoutT(t, func() error { return addToCatalogCmd.RunE(addToCatalogCmd, []string{"cert-manager"}) })
	want := "this also switches the addon on for my-cluster, which changes what runs on a real cluster. Run it again with --yes to confirm."
	if err == nil || err.Error() != want {
		t.Fatalf("err = %v, want %q", err, want)
	}
	if called {
		t.Error("the server must not be called before the confirmation")
	}
}

func TestAddToCatalog_SetWithoutEnableOn_Refused(t *testing.T) {
	startCLITestServer(t, func(w http.ResponseWriter, r *http.Request) { t.Error("server must not be called") })
	resetFlags(addToCatalogCmd)
	setFlags(t, addToCatalogCmd, map[string]string{"version": "1.14.5", "from-marketplace": "true"})
	setRepeatedFlag(t, addToCatalogCmd, "set", "installCRDs=true")
	_, err := captureStdoutT(t, func() error { return addToCatalogCmd.RunE(addToCatalogCmd, []string{"cert-manager"}) })
	want := "--set writes settings into the cluster's own values file, so it needs --enable-on <cluster>. Without a cluster there is nowhere to put them."
	if err == nil || err.Error() != want {
		t.Fatalf("err = %v, want %q", err, want)
	}
}

func TestParseSetFlags_BadPairSaysWhy(t *testing.T) {
	_, err := parseSetFlags([]string{"installCRDs"})
	if err == nil || !strings.Contains(err.Error(), `--set "installCRDs" is not key=value, for example --set installCRDs=true`) {
		t.Fatalf("err = %v", err)
	}
}
