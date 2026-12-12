package serverrender

// encryption_existing_secret_test.go - the encryption key comes from the
// operator's own Secret when encryption.existingSecret.name is set, and is
// left exactly as it was when it is not.
//
// # What was wrong
//
// The chart made a random SHARKO_ENCRYPTION_KEY with randAlphaNum whenever
// `lookup` found no live Secret. ArgoCD and `helm template` have no live
// cluster, so every sync made a new key and the saved Git token, ArgoCD token,
// personal tokens and AI key could no longer be read. The same happened after
// `helm uninstall` and `helm install`.
//
// # Two renders, both pinned
//
//	default (empty)   the chart's own Secret holds a generated
//	                  SHARKO_ENCRYPTION_KEY, and the Deployment has NO
//	                  SHARKO_ENCRYPTION_KEY entry of its own (envFrom only).
//	existingSecret    the chart's Secret holds NO key, and the Deployment has
//	                  SHARKO_ENCRYPTION_KEY from secretKeyRef to the named
//	                  Secret and key.

import (
	"bytes"
	"os/exec"
	"path/filepath"
	"testing"

	"gopkg.in/yaml.v3"
)

type encEnv struct {
	Name      string `yaml:"name"`
	Value     string `yaml:"value"`
	ValueFrom *struct {
		SecretKeyRef *struct {
			Name string `yaml:"name"`
			Key  string `yaml:"key"`
		} `yaml:"secretKeyRef"`
	} `yaml:"valueFrom"`
}

type encDoc struct {
	Kind     string `yaml:"kind"`
	Metadata struct {
		Name string `yaml:"name"`
	} `yaml:"metadata"`
	Data       map[string]string `yaml:"data"`
	StringData map[string]string `yaml:"stringData"`
	Spec       struct {
		Template struct {
			Spec struct {
				Containers []struct {
					Name string   `yaml:"name"`
					Env  []encEnv `yaml:"env"`
				} `yaml:"containers"`
			} `yaml:"spec"`
		} `yaml:"template"`
	} `yaml:"spec"`
}

func renderEnc(t *testing.T, extra ...string) (secret *encDoc, env []encEnv) {
	t.Helper()
	helm, err := exec.LookPath("helm")
	if err != nil {
		t.Fatalf("helm is not on PATH: %v", err)
	}
	root := repoRoot(t)
	args := append([]string{"template", "sharko", filepath.Join(root, "charts", "sharko")}, extra...)
	cmd := exec.Command(helm, args...)
	cmd.Dir = root
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("helm template failed: %v\n%s", err, stderr.String())
	}
	dec := yaml.NewDecoder(bytes.NewReader(out))
	for {
		var d encDoc
		if dec.Decode(&d) != nil {
			break
		}
		switch {
		case d.Kind == "Secret" && d.Metadata.Name == "sharko":
			dd := d
			secret = &dd
		case d.Kind == "Deployment" && d.Metadata.Name == "sharko":
			for _, c := range d.Spec.Template.Spec.Containers {
				if c.Name == "sharko" {
					env = c.Env
				}
			}
		}
	}
	if secret == nil || env == nil {
		t.Fatalf("render has no Secret/sharko or no sharko container env (secret=%v env=%d)", secret != nil, len(env))
	}
	return secret, env
}

func secretHasKey(s *encDoc, key string) bool {
	_, a := s.Data[key]
	_, b := s.StringData[key]
	return a || b
}

func encEnvEntries(env []encEnv) (n int, e encEnv) {
	for _, x := range env {
		if x.Name == "SHARKO_ENCRYPTION_KEY" {
			n++
			e = x
		}
	}
	return
}

func TestEncryptionKey_DefaultRenderIsTheOldBehaviour(t *testing.T) {
	secret, env := renderEnc(t)
	if !secretHasKey(secret, "SHARKO_ENCRYPTION_KEY") {
		t.Fatal("with no encryption.existingSecret the chart must still make the key in its own Secret")
	}
	if n, _ := encEnvEntries(env); n != 0 {
		t.Fatalf("with no encryption.existingSecret the Deployment must have no SHARKO_ENCRYPTION_KEY entry of its own (envFrom carries it), got %d", n)
	}
}

func TestEncryptionKey_ExistingSecretIsReadByReferenceAndNothingIsGenerated(t *testing.T) {
	secret, env := renderEnc(t,
		"--set", "encryption.existingSecret.name=my-key",
		"--set", "encryption.existingSecret.key=the-key")
	if secretHasKey(secret, "SHARKO_ENCRYPTION_KEY") {
		t.Fatal("with encryption.existingSecret the chart must not generate or store a key")
	}
	n, e := encEnvEntries(env)
	if n != 1 {
		t.Fatalf("want exactly one SHARKO_ENCRYPTION_KEY entry in the Deployment, got %d", n)
	}
	if e.Value != "" || e.ValueFrom == nil || e.ValueFrom.SecretKeyRef == nil {
		t.Fatalf("the key must come from secretKeyRef, never a literal value: %+v", e)
	}
	if e.ValueFrom.SecretKeyRef.Name != "my-key" || e.ValueFrom.SecretKeyRef.Key != "the-key" {
		t.Fatalf("secretKeyRef = %+v, want my-key / the-key", *e.ValueFrom.SecretKeyRef)
	}
}

func TestEncryptionKey_ExistingSecretKeyDefaultsToTheEnvName(t *testing.T) {
	_, env := renderEnc(t, "--set", "encryption.existingSecret.name=my-key")
	_, e := encEnvEntries(env)
	if e.ValueFrom == nil || e.ValueFrom.SecretKeyRef == nil || e.ValueFrom.SecretKeyRef.Key != "SHARKO_ENCRYPTION_KEY" {
		t.Fatalf("default key = %+v, want SHARKO_ENCRYPTION_KEY", e)
	}
}
