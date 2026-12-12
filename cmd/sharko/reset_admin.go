package main

import (
	"context"
	cryptoRand "crypto/rand"
	stderrors "errors"
	"fmt"
	"os"
	"strings"

	"github.com/spf13/cobra"
	"golang.org/x/crypto/bcrypt"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"

	"github.com/MoranWeissman/sharko/internal/auth"
)

// initialAdminSecretName is the Secret that holds the admin's first or
// reset password until the admin picks their own. It is the same name the
// server uses (auth.InitialAdminSecretName).
const initialAdminSecretName = auth.InitialAdminSecretName

// envWriteInitialAdminSecret turns that Secret off when it is "false"
// (Helm value bootstrapAdmin.writeInitialSecret). Same setting the server
// reads (auth.EnvWriteInitialAdminSecret).
const envWriteInitialAdminSecret = auth.EnvWriteInitialAdminSecret

// resetAdminPickNewLine is printed under the new admin password.
const resetAdminPickNewLine = "Sharko asks for a new password the next time you log in as admin."

// resetAdminLeftHandMadeLine is printed when sharko-initial-admin-secret is
// there but Sharko did not make it (it has not got Sharko's labels), for
// example because bootstrapAdmin.existingSecret points at it. reset-admin
// does not delete or change it.
const resetAdminLeftHandMadeLine = "%s/%s was left as it is, because Sharko did not make it. The new password is not in it.\n"

// errInitialAdminSecretHandMade says writeInitialAdminSecretCLI found a
// sharko-initial-admin-secret that Sharko did not make, and left it alone.
var errInitialAdminSecretHandMade = stderrors.New("sharko-initial-admin-secret was not made by Sharko")

var resetAdminCmd = &cobra.Command{
	Use:   "reset-admin",
	Short: "Reset the admin password (requires kubectl access)",
	Long: `Reset the admin user's password by directly updating the Kubernetes Secret.

This command connects to the Kubernetes cluster using in-cluster config or
the kubeconfig file specified by --kubeconfig / KUBECONFIG env var.
It generates a new 32-character random password, updates the bcrypt hash
in the Sharko Secret, prints the new password to stdout, and rotates the
dedicated 'sharko-initial-admin-secret' to carry the new plaintext (so
operators can retrieve it via kubectl after the rotation, mirroring the
ArgoCD argocd-initial-admin-secret pattern).

Set SHARKO_WRITE_INITIAL_ADMIN_SECRET=false (or Helm value
bootstrapAdmin.writeInitialSecret=false) to opt out of the dedicated
secret — in that mode reset-admin only deletes any stale secret and does
NOT recreate it.

A 'sharko-initial-admin-secret' that Sharko did not make (it has not got
Sharko's labels) is left as it is in both modes.`,
	RunE: func(cmd *cobra.Command, args []string) error {
		kubeconfigPath, _ := cmd.Flags().GetString("kubeconfig")
		namespace, _ := cmd.Flags().GetString("namespace")
		secretName, _ := cmd.Flags().GetString("secret")

		clientset, err := buildK8sClient(kubeconfigPath)
		if err != nil {
			return fmt.Errorf("failed to create Kubernetes client: %w", err)
		}

		ctx := context.Background()
		result, err := runResetAdmin(ctx, clientset, namespace, secretName)
		if err != nil {
			return err
		}

		if result.RewroteInitialAdminSecret {
			fmt.Printf("Rotated %s/%s to carry the new plaintext.\n", namespace, initialAdminSecretName)
		} else if result.LeftHandMadeInitialAdminSecret {
			fmt.Printf(resetAdminLeftHandMadeLine, namespace, initialAdminSecretName)
		} else if result.DeletedStaleInitialAdminSecret {
			fmt.Printf("Deleted stale %s/%s (writeInitialSecret=false; not recreated).\n", namespace, initialAdminSecretName)
		}

		if result.RestoredAdminAccount {
			fmt.Println(auth.AdminRestoredSentence)
		}
		fmt.Printf("Admin password has been reset.\n")
		fmt.Printf("New password: %s\n", result.NewPassword)
		fmt.Println()
		fmt.Println("WARNING: This password will not be shown again. Store it securely.")
		fmt.Println(resetAdminPickNewLine)
		if result.RewroteInitialAdminSecret {
			fmt.Printf("It is also available via:\n")
			fmt.Printf("  kubectl get secret %s -n %s -o jsonpath='{.data.password}' | base64 -d\n",
				initialAdminSecretName, namespace)
		}

		return nil
	},
}

// resetAdminResult carries the outcome of runResetAdmin so callers (cobra
// RunE in production, tests in cmd/sharko) can render output / make
// assertions without re-deriving state from the cluster.
type resetAdminResult struct {
	NewPassword                    string
	RewroteInitialAdminSecret      bool
	DeletedStaleInitialAdminSecret bool
	// LeftHandMadeInitialAdminSecret: sharko-initial-admin-secret is there
	// but Sharko did not make it, so it was not deleted or changed.
	LeftHandMadeInitialAdminSecret bool
	// RestoredAdminAccount: "admin" was missing from the user list, switched
	// off, or not an admin, and was put back as an enabled admin.
	RestoredAdminAccount bool
}

// runResetAdmin is the testable core of `sharko reset-admin`. It updates the
// admin password in the Sharko Secret (bcrypt hash) and rewrites (or, with
// the opt-out, only deletes) the dedicated `sharko-initial-admin-secret`, so
// the new password can be read with kubectl. That Secret lasts until the
// admin picks their own password: the server then deletes it, because the
// password in it no longer works (LO-24). The next reset-admin writes it
// again with the next password.
//
// Replace, not patch: we explicitly delete the old secret before writing a
// new one (rather than patching `data.password`) so no stale fields, labels,
// or annotations from a previous version of Sharko survive the rotation.
//
// Only the `sharko-initial-admin-secret` Sharko made (it carries Sharko's
// labels) is deleted or written. One that someone made by hand, for example
// for bootstrapAdmin.existingSecret, is left as it is: installation.md
// promises that.
func runResetAdmin(ctx context.Context, clientset kubernetes.Interface, namespace, secretName string) (resetAdminResult, error) {
	var result resetAdminResult

	// Read the existing Sharko Secret so we don't blow away other keys
	// (admin.password is one of many — bootstrap markers, github_token, etc.).
	secret, err := clientset.CoreV1().Secrets(namespace).Get(ctx, secretName, metav1.GetOptions{})
	if err != nil {
		return result, fmt.Errorf("failed to read Secret %s/%s: %w", namespace, secretName, err)
	}

	// Look at sharko-initial-admin-secret before anything changes, so a
	// read that fails stops the reset while the old password still works.
	initial, err := clientset.CoreV1().Secrets(namespace).Get(ctx, initialAdminSecretName, metav1.GetOptions{})
	switch {
	case errors.IsNotFound(err):
		initial = nil
	case err != nil:
		return result, fmt.Errorf("failed to read Secret %s/%s: %w", namespace, initialAdminSecretName, err)
	}
	handMade := initial != nil && !auth.IsSharkoMadeInitialAdminSecret(initial)

	// A login needs "admin" in the user list and switched on, with the
	// admin role. Put it back first, so the password printed below works.
	// When this fails nothing else has changed: the old password still
	// works where it did.
	restored, err := auth.RestoreAdminAccount(ctx, clientset, namespace, secretName)
	if err != nil {
		return result, fmt.Errorf("could not put the admin account back in the user list: %w", err)
	}
	result.RestoredAdminAccount = restored

	// Generate a new 32-char password and bcrypt-hash it.
	password := resetGeneratePassword(32)
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return result, fmt.Errorf("failed to hash password: %w", err)
	}

	// Update the Sharko Secret: bcrypt hash on admin.password, drop the
	// initialPassword marker (already rotated, so the marker is stale).
	if secret.Data == nil {
		secret.Data = make(map[string][]byte)
	}
	secret.Data["admin.password"] = hash
	delete(secret.Data, "admin.initialPassword")
	// Leftover LO-24: the new password is printed on a screen, so the admin
	// must pick their own at the next login. The server reads this mark at
	// every login.
	secret.Data[auth.MustChangePasswordKey("admin")] = []byte("true")

	if _, err := clientset.CoreV1().Secrets(namespace).Update(ctx, secret, metav1.UpdateOptions{}); err != nil {
		return result, fmt.Errorf("failed to update Secret: %w", err)
	}

	// Rotate (or delete-only, per opt-out) the dedicated initial-admin-secret.
	switch {
	case handMade:
		// Someone else's Secret: not deleted, not written.
		result.LeftHandMadeInitialAdminSecret = true
	case resetWriteInitialAdminSecretEnabled():
		// Rotate via delete-then-rewrite so no stale fields (labels,
		// annotations, extra data keys from a previous Sharko version)
		// survive across the rotation — replace, not patch.
		//
		// The password is already changed here, so a failure only warns:
		// returning it would hide the new password from the admin.
		if err := deleteInitialAdminSecret(ctx, clientset, namespace, initial); err != nil {
			fmt.Fprintf(os.Stderr, "warning: the new password could not be written into %s/%s: %v\n",
				namespace, initialAdminSecretName, err)
			break
		}
		switch err := writeInitialAdminSecretCLI(ctx, clientset, namespace, password); {
		case stderrors.Is(err, errInitialAdminSecretHandMade):
			result.LeftHandMadeInitialAdminSecret = true
		case err != nil:
			fmt.Fprintf(os.Stderr, "warning: the new password could not be written into %s/%s: %v\n",
				namespace, initialAdminSecretName, err)
		default:
			result.RewroteInitialAdminSecret = true
		}
	default:
		// Opt-out path: operator disabled the dedicated secret via
		// `bootstrapAdmin.writeInitialSecret: false` (Helm). Delete any
		// stale secret but DO NOT recreate. Idempotent if never created.
		err := deleteInitialAdminSecret(ctx, clientset, namespace, initial)
		switch {
		case initial == nil:
			// no-op: nothing to delete
		case err == nil:
			result.DeletedStaleInitialAdminSecret = true
		default:
			// Non-fatal: the password reset already succeeded. Surface the
			// error to the caller so the CLI can warn but not fail.
			fmt.Fprintf(os.Stderr, "warning: failed to delete %s/%s after reset: %v\n",
				namespace, initialAdminSecretName, err)
		}
	}

	result.NewPassword = password
	return result, nil
}

// deleteInitialAdminSecret removes the dedicated bootstrap admin secret that
// runResetAdmin read (read, a Secret Sharko made, or nil when there was
// none). The delete names that exact Secret (its UID and version), so a
// Secret that was replaced in between, maybe by hand, is not the one
// deleted. Idempotent on missing — reset-admin always rotates, so callers
// can rely on this returning nil whether or not the secret previously
// existed.
func deleteInitialAdminSecret(ctx context.Context, clientset kubernetes.Interface, namespace string, read *corev1.Secret) error {
	if read == nil {
		return nil
	}
	uid, rv := read.UID, read.ResourceVersion
	err := clientset.CoreV1().Secrets(namespace).Delete(ctx, initialAdminSecretName, metav1.DeleteOptions{
		Preconditions: &metav1.Preconditions{UID: &uid, ResourceVersion: &rv},
	})
	if err == nil || errors.IsNotFound(err) {
		return nil
	}
	return fmt.Errorf("delete %s/%s: %w", namespace, initialAdminSecretName, err)
}

// writeInitialAdminSecretCLI creates `sharko-initial-admin-secret` with the
// given plaintext password. It writes the same labels, annotation and keys as
// `internal/auth.Store.writeInitialAdminSecret`; keep the two in step. The
// labels are how the server knows the Secret is Sharko's own, so it can
// delete it once the admin picks their own password (LO-24).
//
// The annotation `sharko.dev/initial-secret: "rotated-on-reset-admin"` says
// that each `sharko reset-admin` writes this Secret again with the new
// password. It does not stay after that: the server deletes it as soon as
// the admin changes the password, because the one in it no longer works.
//
// This helper assumes the previous version (if any) has already been deleted
// — callers do delete-then-write to enforce replace-not-patch semantics. If
// a Create returns AlreadyExists (e.g. a racing reconciler recreated it),
// we fall back to Update so reset-admin remains idempotent against
// transient races. When the Secret found then is not one Sharko made, it is
// left as it is and the answer is errInitialAdminSecretHandMade.
func writeInitialAdminSecretCLI(ctx context.Context, clientset kubernetes.Interface, namespace, password string) error {
	secret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      initialAdminSecretName,
			Namespace: namespace,
			Labels: map[string]string{
				"app.kubernetes.io/managed-by": "sharko",
				"app.kubernetes.io/component":  "bootstrap",
			},
			Annotations: map[string]string{
				"sharko.dev/initial-secret": "rotated-on-reset-admin",
			},
		},
		Type: corev1.SecretTypeOpaque,
		Data: map[string][]byte{
			"username": []byte("admin"),
			"password": []byte(password),
		},
	}

	if _, err := clientset.CoreV1().Secrets(namespace).Create(ctx, secret, metav1.CreateOptions{}); err != nil {
		if !errors.IsAlreadyExists(err) {
			return fmt.Errorf("create %s/%s: %w", namespace, initialAdminSecretName, err)
		}
		// Race fallback: someone (or the auth-store reconciler) recreated the
		// secret between our Delete and our Create. Update it instead so we
		// still end up with the new plaintext + annotation/labels.
		existing, getErr := clientset.CoreV1().Secrets(namespace).Get(ctx, initialAdminSecretName, metav1.GetOptions{})
		if getErr != nil {
			return fmt.Errorf("get existing %s/%s for update: %w", namespace, initialAdminSecretName, getErr)
		}
		if !auth.IsSharkoMadeInitialAdminSecret(existing) {
			return errInitialAdminSecretHandMade
		}
		existing.Labels = secret.Labels
		existing.Annotations = secret.Annotations
		existing.Data = secret.Data
		existing.Type = secret.Type
		if _, err := clientset.CoreV1().Secrets(namespace).Update(ctx, existing, metav1.UpdateOptions{}); err != nil {
			return fmt.Errorf("update %s/%s: %w", namespace, initialAdminSecretName, err)
		}
	}
	return nil
}

// resetWriteInitialAdminSecretEnabled mirrors
// `internal/auth.writeInitialAdminSecretEnabled`. Default true; "false"/"0"/"no"
// (case-insensitive) opts out. Helm value `bootstrapAdmin.writeInitialSecret`
// drives this via the SHARKO_WRITE_INITIAL_ADMIN_SECRET env var on the pod.
func resetWriteInitialAdminSecretEnabled() bool {
	v := strings.ToLower(strings.TrimSpace(os.Getenv(envWriteInitialAdminSecret)))
	if v == "false" || v == "0" || v == "no" {
		return false
	}
	return true
}

func buildK8sClient(kubeconfigPath string) (kubernetes.Interface, error) {
	// Try in-cluster config first
	config, err := rest.InClusterConfig()
	if err == nil {
		return kubernetes.NewForConfig(config)
	}

	// Fall back to kubeconfig
	if kubeconfigPath == "" {
		kubeconfigPath = os.Getenv("KUBECONFIG")
	}
	if kubeconfigPath == "" {
		home, _ := os.UserHomeDir()
		kubeconfigPath = home + "/.kube/config"
	}

	config, err = clientcmd.BuildConfigFromFlags("", kubeconfigPath)
	if err != nil {
		return nil, fmt.Errorf("failed to build config from %s: %w", kubeconfigPath, err)
	}

	return kubernetes.NewForConfig(config)
}

// resetGeneratePassword generates a random password of the given length.
// internal/auth keeps its own generator unexported, so the CLI has this copy.
func resetGeneratePassword(length int) string {
	const chars = "abcdefghijkmnpqrstuvwxyzABCDEFGHJKLMNPQRSTUVWXYZ23456789"
	b := make([]byte, length)
	randBytes := make([]byte, length)
	cryptoRand.Read(randBytes)
	for i := range b {
		b[i] = chars[int(randBytes[i])%len(chars)]
	}
	return string(b)
}

func resetDetectNamespace() string {
	data, err := os.ReadFile("/var/run/secrets/kubernetes.io/serviceaccount/namespace")
	if err == nil && len(data) > 0 {
		return strings.TrimSpace(string(data))
	}
	if ns := os.Getenv("SHARKO_NAMESPACE"); ns != "" {
		return ns
	}
	return "sharko"
}

// resetDefaultSecretName is the default of --secret: the Secret the server
// keeps passwords in. Inside the Sharko pod the chart sets
// SHARKO_AUTH_SECRET_NAME (and SHARKO_SECRET_NAME), so the default is right
// for any release name. Elsewhere it is "sharko-auth", the name for the
// release "sharko". Same rule as the server (internal/auth/store.go).
func resetDefaultSecretName() string {
	if name := strings.TrimSpace(os.Getenv("SHARKO_AUTH_SECRET_NAME")); name != "" {
		return name
	}
	if name := strings.TrimSpace(os.Getenv("SHARKO_SECRET_NAME")); name != "" {
		return name + "-auth"
	}
	return "sharko-auth"
}

func init() {
	resetAdminCmd.Flags().String("kubeconfig", "", "Path to kubeconfig file (defaults to KUBECONFIG env or ~/.kube/config)")
	resetAdminCmd.Flags().String("namespace", resetDetectNamespace(), "Kubernetes namespace where Sharko is installed")
	resetAdminCmd.Flags().String("secret", resetDefaultSecretName(), "Name of the Secret Sharko keeps passwords in: your release name plus -auth (inside the Sharko pod the default is already right)")

	rootCmd.AddCommand(resetAdminCmd)
}
