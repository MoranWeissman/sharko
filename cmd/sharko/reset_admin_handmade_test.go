package main

// reset_admin_handmade_test.go — `sharko reset-admin` deleted
// sharko-initial-admin-secret without looking at whose it was, while
// installation.md says "A Secret with this name that you made yourself is
// never deleted." Someone who points bootstrapAdmin.existingSecret at a
// Secret with that name lost it. Now reset-admin deletes or writes only the
// Secret Sharko made (it carries Sharko's labels).

import (
	"context"
	"errors"
	"reflect"
	"testing"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"
)

const handMadePassword = "installer-chosen-synthetic-pw"

// handMadeInitialSecret is a sharko-initial-admin-secret someone made by
// hand: no Sharko labels.
func handMadeInitialSecret() *corev1.Secret {
	return &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      initialAdminSecretName,
			Namespace: testNS,
			Labels:    map[string]string{"team": "platform"},
		},
		Type: corev1.SecretTypeOpaque,
		Data: map[string][]byte{"password": []byte(handMadePassword)},
	}
}

func assertHandMadeSecretUntouched(t *testing.T, cs *fake.Clientset) {
	t.Helper()
	got, err := cs.CoreV1().Secrets(testNS).Get(context.Background(), initialAdminSecretName, metav1.GetOptions{})
	if err != nil {
		t.Fatalf("the hand-made %s is gone: %v", initialAdminSecretName, err)
	}
	want := handMadeInitialSecret()
	if !reflect.DeepEqual(got.Data, want.Data) || !reflect.DeepEqual(got.Labels, want.Labels) || len(got.Annotations) != 0 {
		t.Errorf("the hand-made Secret was changed:\nlabels %v annotations %v data keys %d", got.Labels, got.Annotations, len(got.Data))
	}
}

func TestResetAdminLeavesAHandMadeInitialSecretAlone(t *testing.T) {
	for _, write := range []string{"", "false"} {
		t.Run("writeInitialSecret="+write, func(t *testing.T) {
			t.Setenv(envWriteInitialAdminSecret, write)
			cs := fake.NewSimpleClientset(newSharkoSecret(), handMadeInitialSecret())

			result, err := runResetAdmin(context.Background(), cs, testNS, testSecretName)
			if err != nil {
				t.Fatalf("runResetAdmin: %v", err)
			}
			assertHandMadeSecretUntouched(t, cs)
			if !result.LeftHandMadeInitialAdminSecret {
				t.Error("LeftHandMadeInitialAdminSecret = false, want true")
			}
			if result.RewroteInitialAdminSecret || result.DeletedStaleInitialAdminSecret {
				t.Errorf("result says the Secret was rewritten or deleted: %+v", result)
			}
			// The reset itself still happened.
			assertAdminPasswordHashMatches(t, cs, result.NewPassword)
			for _, a := range cs.Actions() {
				if a.GetVerb() == "delete" {
					t.Errorf("reset-admin sent a delete: %v", a)
				}
			}
		})
	}
}

// A Secret with only one of Sharko's two labels is not Sharko's.
func TestResetAdminNeedsBothOfSharkosLabels(t *testing.T) {
	t.Setenv(envWriteInitialAdminSecret, "")
	half := handMadeInitialSecret()
	half.Labels = map[string]string{"app.kubernetes.io/managed-by": "sharko"}
	cs := fake.NewSimpleClientset(newSharkoSecret(), half)
	result, err := runResetAdmin(context.Background(), cs, testNS, testSecretName)
	if err != nil {
		t.Fatalf("runResetAdmin: %v", err)
	}
	if !result.LeftHandMadeInitialAdminSecret {
		t.Errorf("a Secret with one of Sharko's labels was taken as Sharko's: %+v", result)
	}
}

// Between the delete of Sharko's Secret and the write of the new one,
// someone makes their own Secret with that name. The write must not take it
// over.
func TestResetAdminDoesNotTakeOverAHandMadeSecretThatAppearsMidWay(t *testing.T) {
	t.Setenv(envWriteInitialAdminSecret, "")
	cs := fake.NewSimpleClientset(newSharkoSecret(), newInitialAdminSecret("StaleSynthetic42"))
	cs.PrependReactor("create", "secrets", func(a k8stesting.Action) (bool, runtime.Object, error) {
		obj := a.(k8stesting.CreateAction).GetObject().(*corev1.Secret)
		if obj.Name != initialAdminSecretName {
			return false, nil, nil
		}
		if err := cs.Tracker().Add(handMadeInitialSecret()); err != nil {
			t.Fatal(err)
		}
		return true, nil, apierrors.NewAlreadyExists(corev1.Resource("secrets"), obj.Name)
	})

	result, err := runResetAdmin(context.Background(), cs, testNS, testSecretName)
	if err != nil {
		t.Fatalf("runResetAdmin: %v", err)
	}
	assertHandMadeSecretUntouched(t, cs)
	if !result.LeftHandMadeInitialAdminSecret || result.RewroteInitialAdminSecret {
		t.Errorf("result = %+v, want LeftHandMadeInitialAdminSecret only", result)
	}
	assertAdminPasswordHashMatches(t, cs, result.NewPassword)
}

// The delete names the exact Secret reset-admin read.
func TestResetAdminDeletesOnlyTheSecretItRead(t *testing.T) {
	for _, write := range []string{"", "false"} {
		t.Run("writeInitialSecret="+write, func(t *testing.T) {
			t.Setenv(envWriteInitialAdminSecret, write)
			own := newInitialAdminSecret("StaleSynthetic42")
			own.UID = types.UID("uid-sharko-made")
			own.ResourceVersion = "17"
			cs := fake.NewSimpleClientset(newSharkoSecret(), own)
			var pre *metav1.Preconditions
			cs.PrependReactor("delete", "secrets", func(a k8stesting.Action) (bool, runtime.Object, error) {
				if d, ok := a.(k8stesting.DeleteActionImpl); ok && d.GetName() == initialAdminSecretName {
					pre = d.DeleteOptions.Preconditions
				}
				return false, nil, nil
			})
			if _, err := runResetAdmin(context.Background(), cs, testNS, testSecretName); err != nil {
				t.Fatalf("runResetAdmin: %v", err)
			}
			if pre == nil || pre.UID == nil || *pre.UID != "uid-sharko-made" || pre.ResourceVersion == nil || *pre.ResourceVersion != "17" {
				t.Errorf("the delete does not name the Secret that was read: %+v", pre)
			}
		})
	}
}

// When the initial Secret cannot be read, nothing changes: the old admin
// password still works.
func TestResetAdminStopsBeforeTheChangeWhenTheInitialSecretCannotBeRead(t *testing.T) {
	t.Setenv(envWriteInitialAdminSecret, "")
	cs := fake.NewSimpleClientset(newSharkoSecret())
	cs.PrependReactor("get", "secrets", func(a k8stesting.Action) (bool, runtime.Object, error) {
		if a.(k8stesting.GetAction).GetName() == initialAdminSecretName {
			return true, nil, errors.New("storage is down")
		}
		return false, nil, nil
	})
	if _, err := runResetAdmin(context.Background(), cs, testNS, testSecretName); err == nil {
		t.Fatal("runResetAdmin answered no error although the initial Secret could not be read")
	}
	got, err := cs.CoreV1().Secrets(testNS).Get(context.Background(), testSecretName, metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if string(got.Data["admin.password"]) != "$2a$10$staleHashFromBefore" {
		t.Error("the admin password was changed although the reset stopped")
	}
}

// The password is already changed when the Secret step runs, so a failure
// there must not hide the new password.
func TestResetAdminStillGivesTheNewPasswordWhenTheSecretStepFails(t *testing.T) {
	for _, verb := range []string{"delete", "create"} {
		t.Run(verb, func(t *testing.T) {
			t.Setenv(envWriteInitialAdminSecret, "")
			cs := fake.NewSimpleClientset(newSharkoSecret(), newInitialAdminSecret("StaleSynthetic42"))
			cs.PrependReactor(verb, "secrets", func(k8stesting.Action) (bool, runtime.Object, error) {
				return true, nil, apierrors.NewForbidden(corev1.Resource("secrets"), initialAdminSecretName, errors.New("no"))
			})
			result, err := runResetAdmin(context.Background(), cs, testNS, testSecretName)
			if err != nil {
				t.Fatalf("runResetAdmin answered an error, so the new password is never shown: %v", err)
			}
			if result.NewPassword == "" || result.RewroteInitialAdminSecret {
				t.Errorf("result = %+v, want the new password and no rewrite", result)
			}
			assertAdminPasswordHashMatches(t, cs, result.NewPassword)
		})
	}
}

func TestResetAdminLeftHandMadeLineExactText(t *testing.T) {
	if want := "%s/%s was left as it is, because Sharko did not make it. The new password is not in it.\n"; resetAdminLeftHandMadeLine != want {
		t.Errorf("resetAdminLeftHandMadeLine = %q, want %q", resetAdminLeftHandMadeLine, want)
	}
}
