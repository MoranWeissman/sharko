package auth

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"time"

	"golang.org/x/crypto/bcrypt"
	"gopkg.in/yaml.v3"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/util/retry"
)

// V411 Story U: Sharko owns its users and password hashes.
//
// Up to 4.1.0 the Helm chart rendered the users ConfigMap and the admin hash
// with a `lookup` copy of the live data. Helm saves that rendered copy in each
// revision, so `helm rollback` wrote an old users list and an old admin hash
// back, and an ArgoCD sync (where `lookup` finds nothing) reset users to admin
// only with a new random password.
//
// From 4.1.1 the users list and the hashes live in objects Sharko makes
// itself at start: the Secret named by SHARKO_AUTH_SECRET_NAME (chart:
// "<fullname>-auth") and the ConfigMap "<that name>-users". No chart template
// renders them, so no Helm revision and no ArgoCD sync carries a copy.

// OwnedByLabelValue is the managed-by label value on the objects Sharko makes
// for its users store. It is not "Helm", on purpose.
const OwnedByLabelValue = "sharko"

// chartOnlyKeys are the keys in the chart's own Secret that are not part of
// the users store. They are never copied into the store Sharko owns.
var chartOnlyKeys = map[string]bool{
	"SHARKO_ENCRYPTION_KEY":   true,
	"AI_API_KEY":              true,
	"SHARKO_WEBHOOK_SECRET":   true,
	"admin.bootstrapPassword": true,
}

// defaultAccountsYAML is the users list of a brand-new install.
const defaultAccountsYAML = "admin:\n  enabled: true\n  role: admin\n"

func ownedStoreLabels() map[string]string {
	return map[string]string{
		"app.kubernetes.io/managed-by": OwnedByLabelValue,
		"app.kubernetes.io/part-of":    "sharko",
		"app.kubernetes.io/component":  "auth",
	}
}

// EnsureOwnedStore makes sure the users store Sharko owns exists. It is run
// once at start, before the first load.
//
// When the store Secret or ConfigMap is missing it is made, copying what the
// old chart-rendered objects hold (legacySecretName and
// "<legacySecretName>-users"), so an existing install keeps every user, role
// and hash exactly. When an object already exists it is left as it is; the
// old objects are never read again for it.
//
// Any read error other than "not found" is returned and nothing is made: a
// store made on a passing error would hide the real users for good.
func (s *Store) EnsureOwnedStore(ctx context.Context, legacySecretName string) error {
	if s.mode != ModeK8s || s.clientset == nil {
		return nil
	}
	if err := s.ensureOwnedSecret(ctx, legacySecretName); err != nil {
		return err
	}
	return s.ensureOwnedUsersConfigMap(ctx, legacySecretName+"-users")
}

func (s *Store) ensureOwnedSecret(ctx context.Context, legacySecretName string) error {
	secrets := s.clientset.CoreV1().Secrets(s.namespace)
	if _, err := secrets.Get(ctx, s.secretName, metav1.GetOptions{}); err == nil {
		return nil
	} else if !apierrors.IsNotFound(err) {
		return fmt.Errorf("reading Secret %s: %w", s.secretName, err)
	}

	data := map[string][]byte{}
	copied := 0
	if legacySecretName != "" && legacySecretName != s.secretName {
		legacy, err := secrets.Get(ctx, legacySecretName, metav1.GetOptions{})
		switch {
		case err == nil:
			for k, v := range legacy.Data {
				if chartOnlyKeys[k] {
					continue
				}
				data[k] = append([]byte(nil), v...)
				copied++
			}
		case apierrors.IsNotFound(err):
		default:
			return fmt.Errorf("reading the old Secret %s to copy its passwords: %w", legacySecretName, err)
		}
	}

	// No admin hash to keep and no operator password on its way: make the
	// first password here. MaybeLogBootstrapCredential logs it once, writes
	// the initial-admin Secret, and the first login has to change it.
	if len(data["admin.password"]) == 0 && os.Getenv("SHARKO_BOOTSTRAP_ADMIN_PASSWORD") == "" {
		first := generateTempPassword() + generateTempPassword()[:4]
		hash, err := bcrypt.GenerateFromPassword([]byte(first), bcrypt.DefaultCost)
		if err != nil {
			return fmt.Errorf("hashing the first admin password: %w", err)
		}
		data["admin.password"] = hash
		data["admin.initialPassword"] = []byte(first)
	}

	secret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: s.secretName, Namespace: s.namespace, Labels: ownedStoreLabels()},
		Type:       corev1.SecretTypeOpaque,
		Data:       data,
	}
	if _, err := secrets.Create(ctx, secret, metav1.CreateOptions{}); err != nil && !apierrors.IsAlreadyExists(err) {
		return fmt.Errorf("creating Secret %s: %w", s.secretName, err)
	}
	slog.Info("auth store: made the Secret Sharko keeps passwords in",
		"secret", s.secretName, "keys_copied_from_old_secret", copied)
	return nil
}

func (s *Store) ensureOwnedUsersConfigMap(ctx context.Context, legacyCMName string) error {
	cms := s.clientset.CoreV1().ConfigMaps(s.namespace)
	name := s.secretName + "-users"
	if _, err := cms.Get(ctx, name, metav1.GetOptions{}); err == nil {
		return nil
	} else if !apierrors.IsNotFound(err) {
		return fmt.Errorf("reading ConfigMap %s: %w", name, err)
	}

	accounts := defaultAccountsYAML
	from := "default"
	if legacyCMName != "" && legacyCMName != name {
		legacy, err := cms.Get(ctx, legacyCMName, metav1.GetOptions{})
		switch {
		case err == nil:
			if a, ok := legacy.Data["accounts"]; ok && a != "" {
				accounts = a
				from = legacyCMName
			}
		case apierrors.IsNotFound(err):
		default:
			return fmt.Errorf("reading the old ConfigMap %s to copy its users: %w", legacyCMName, err)
		}
	}

	cm := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: s.namespace, Labels: ownedStoreLabels()},
		Data:       map[string]string{"accounts": accounts},
	}
	if _, err := cms.Create(ctx, cm, metav1.CreateOptions{}); err != nil && !apierrors.IsAlreadyExists(err) {
		return fmt.Errorf("creating ConfigMap %s: %w", name, err)
	}
	slog.Info("auth store: made the ConfigMap Sharko keeps users in", "configmap", name, "users_from", from)
	return nil
}

// ensureOwnedStoreWithRetry runs EnsureOwnedStore a few times, so a slow API
// server at pod start does not leave the store unmade.
func (s *Store) ensureOwnedStoreWithRetry(legacySecretName string, attempts int, wait time.Duration) error {
	var err error
	for i := 0; i < attempts; i++ {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		err = s.EnsureOwnedStore(ctx, legacySecretName)
		cancel()
		if err == nil {
			return nil
		}
		slog.Warn("auth store: could not make or copy the users store yet, trying again", "attempt", i+1, "error", err)
		time.Sleep(wait)
	}
	return err
}

// AdminRestoredSentence is what `sharko reset-admin` prints when it had to
// put the admin account back in the user list.
const AdminRestoredSentence = "The admin account was missing, switched off or not an admin. It is back as an admin that can log in."

// RestoreAdminAccount makes sure the users ConfigMap of the store named
// secretName ("<secretName>-users") has the user "admin" switched on with the
// admin role. It is what `sharko reset-admin` runs, so the new password it
// prints can be used: a login needs the user in the list and switched on.
//
// Every other user is kept. A missing ConfigMap is made with only the admin
// in it. A user list that cannot be read is never written back: that would
// throw away every other user. The write reads the ConfigMap fresh and
// retries on a conflict. It reports whether it changed anything.
func RestoreAdminAccount(ctx context.Context, clientset kubernetes.Interface, namespace, secretName string) (bool, error) {
	cms := clientset.CoreV1().ConfigMaps(namespace)
	name := secretName + "-users"
	changed := false
	err := retry.RetryOnConflict(retry.DefaultRetry, func() error {
		changed = false
		cm, err := cms.Get(ctx, name, metav1.GetOptions{})
		if apierrors.IsNotFound(err) {
			made := &corev1.ConfigMap{
				ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: namespace, Labels: ownedStoreLabels()},
				Data:       map[string]string{"accounts": defaultAccountsYAML},
			}
			_, err := cms.Create(ctx, made, metav1.CreateOptions{})
			if apierrors.IsAlreadyExists(err) {
				// Made by someone else in between: read it again.
				return apierrors.NewConflict(corev1.Resource("configmaps"), name, err)
			}
			if err != nil {
				return fmt.Errorf("creating ConfigMap %s: %w", name, err)
			}
			changed = true
			return nil
		}
		if err != nil {
			return fmt.Errorf("reading ConfigMap %s: %w", name, err)
		}
		existing := cm.Data["accounts"]
		typed := make(map[string]usersAccount)
		kept := make(map[string]interface{})
		if existing != "" {
			if err := yaml.Unmarshal([]byte(existing), &typed); err != nil {
				return fmt.Errorf("reading the user list in ConfigMap %s: %w", name, err)
			}
			if err := yaml.Unmarshal([]byte(existing), &kept); err != nil {
				return fmt.Errorf("reading the user list in ConfigMap %s: %w", name, err)
			}
		}
		if a, ok := typed["admin"]; ok && isEnabledAdmin(a.Enabled, a.Role) {
			return nil
		}
		kept["admin"] = usersAccount{Enabled: true, Role: "admin"}
		data, err := yaml.Marshal(kept)
		if err != nil {
			return fmt.Errorf("writing the user list: %w", err)
		}
		if cm.Data == nil {
			cm.Data = make(map[string]string)
		}
		cm.Data["accounts"] = string(data)
		if _, err := cms.Update(ctx, cm, metav1.UpdateOptions{}); err != nil {
			// Wrapped with %w so RetryOnConflict still sees a conflict.
			return fmt.Errorf("updating ConfigMap %s: %w", name, err)
		}
		changed = true
		return nil
	})
	if err != nil {
		return false, err
	}
	return changed, nil
}
