package auth

import (
	"context"
	cryptoRand "crypto/rand"
	"crypto/subtle"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"golang.org/x/crypto/bcrypt"
	"gopkg.in/yaml.v3"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/util/retry"
)

// Aliases to keep the bootstrap-secret helpers readable while letting
// the import list stay narrow. corev1Secret is the K8s Secret type; the
// Type field uses corev1.SecretTypeOpaque (label-free standard type).
type (
	corev1Secret = corev1.Secret
)

const corev1SecretTypeOpaque = corev1.SecretTypeOpaque

// apierrorsIsNotFound and apierrorsIsAlreadyExists wrap the apierrors
// helpers so call sites in this file don't need to import the package
// directly. Tests in bootstrap_test.go also use these.
func apierrorsIsNotFound(err error) bool      { return apierrors.IsNotFound(err) }
func apierrorsIsAlreadyExists(err error) bool { return apierrors.IsAlreadyExists(err) }

// EnvBootstrapAdminPassword is the environment variable that, when set,
// supplies the bootstrap admin password from an operator (Helm value or an
// existing Secret). When this variable is non-empty, Sharko adopts that
// password as the bcrypt-hashed `admin.password` and MUST NOT log it
// anywhere — operator-supplied secrets are never logged. This contract is
// enforced by MaybeLogBootstrapCredential / SeedBootstrapAdminFromEnv.
const EnvBootstrapAdminPassword = "SHARKO_BOOTSTRAP_ADMIN_PASSWORD"

// EnvWriteInitialAdminSecret toggles whether Sharko writes a dedicated
// `sharko-initial-admin-secret` Secret on the auto-generated bootstrap path.
// Mirrors the ArgoCD `argocd-initial-admin-secret` pattern so operators can
// retrieve the bootstrap password via kubectl after the log line scrolls
// off — see docs/site/operator/installation.md.
//
// Values:
//
//	""        — default, write the secret (recommended)
//	"true"    — explicit opt-in, write the secret
//	"false"   — explicit opt-out, do NOT write the secret. Operators who
//	            want the plaintext to live ONLY in transient pod logs
//	            should set this in Helm via
//	            `bootstrapAdmin.writeInitialSecret: false`.
//
// The toggle has NO effect on the operator-supplied paths (Helm value
// `password` set, or `existingSecret.name` set) — Sharko NEVER writes the
// initial-admin-secret in those cases.
const EnvWriteInitialAdminSecret = "SHARKO_WRITE_INITIAL_ADMIN_SECRET"

// InitialAdminSecretName is the canonical name of the dedicated
// initial-admin-secret. Mirrors ArgoCD's naming.
const InitialAdminSecretName = "sharko-initial-admin-secret"

// Mode represents the auth backend mode.
type Mode string

const (
	ModeK8s   Mode = "k8s"
	ModeLocal Mode = "local"
)

// usernamePattern defines valid characters for usernames. Must start with
// alphanumeric, then 0-62 more chars from [A-Za-z0-9._-]. No spaces allowed.
// This ensures compatibility with Kubernetes Secret keys (username.password).
var usernamePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,62}$`)

// InvalidUsernameSentence is the exact sentence shown when a user name
// breaks the rule in usernamePattern. The API sends it as the 400 message.
// The UI helper text (ui/src/views/UserManagement.tsx) and the CLI help
// (cmd/sharko/user.go) carry the same words; tests tie both to this const.
const InvalidUsernameSentence = "A user name can use letters, numbers, dots, dashes and underscores, with no spaces, up to 63 characters."

// UsernameTooLongSentence is the exact sentence shown when a user name is
// longer than usernamePattern allows. It used to get the general sentence
// above, which says nothing about the length (leftover LO-27).
const UsernameTooLongSentence = "This user name is too long. A user name can be at most 63 characters."

// maxUsernameLength is the longest user name usernamePattern allows.
const maxUsernameLength = 63

// maxPasswordBytes is the longest password bcrypt can hash.
const maxPasswordBytes = 72

// mustChangePasswordSuffix ends the auth Secret key that marks a user who
// must pick a new password before Sharko does anything else for them
// (leftover LO-24). The key is `<username>.mustChangePassword` and its
// value is "true". A new user, a password an admin reset and the first
// admin from the install get the mark. The user's own password change takes
// it away.
const mustChangePasswordSuffix = ".mustChangePassword"

// chartFirstPasswordKey is the auth Secret key that holds the first admin
// password the Helm chart made. Sharko prints it once at the first start and
// then takes it out of the Secret (MaybeLogBootstrapCredential).
const chartFirstPasswordKey = "admin.initialPassword"

// MustChangePasswordKey is the auth Secret key that holds the "must pick a
// new password" mark for username. `sharko reset-admin` writes it straight
// into the Secret, so it needs the exact key.
func MustChangePasswordKey(username string) string {
	return username + mustChangePasswordSuffix
}

// Sentences UpdatePassword answers a bad new password with.
const (
	PasswordTooLongSentence   = "The new password is too long. Use at most 72 characters."
	PasswordSameAsOldSentence = "The new password is the same as the current one. Pick a different password."
)

// ErrInvalidUsername is returned by CreateUser when the user name breaks the
// rule. Callers spot it with errors.Is, never by reading the error text.
var ErrInvalidUsername error = &InputError{msg: InvalidUsernameSentence}

// ErrUsernameTooLong is returned by CreateUser when the user name is longer
// than maxUsernameLength. Callers spot it with errors.Is.
var ErrUsernameTooLong error = &InputError{msg: UsernameTooLongSentence}

// reservedNames are the names Sharko writes into the audit log for work
// nobody logged in for: its own background work ("sharko", "system"), rows
// with no caller ("anonymous"), a failed login with no name ("unknown"), and
// the names its own helpers act under. A user or an API key with one of these
// names would be written down, and shown on the audit page, as Sharko itself.
var reservedNames = map[string]bool{
	"sharko":     true,
	"sharko-bot": true,
	"system":     true,
	"anonymous":  true,
	"unknown":    true,
	"ai-agent":   true,
	"webhook":    true,
}

// ReservedNameSentence is the exact sentence shown when a new user or a new
// API key asks for one of the reserved names. %q is the name.
const ReservedNameSentence = "The name %q is kept for Sharko's own work. Pick another name."

// IsReservedName reports whether name is one Sharko keeps for itself. Capital
// letters make no difference: "Sharko" reads the same on the audit page.
func IsReservedName(name string) bool {
	return reservedNames[strings.ToLower(name)]
}

// InputError is an error caused by what the caller asked for: a bad user
// name or role, a user that already exists, or a user that does not exist.
// CreateUser, UpdateUser, DeleteUser, ResetPassword and UpdatePassword return
// it as is, never wrapped, so the API can tell it apart from a storage failure (see
// IsInputError).
type InputError struct {
	msg string
	// notFound marks "the user asked for does not exist", so the API can
	// answer 404 instead of 400 (leftover LO-28).
	notFound bool
	// lastAdmin marks a change refused because it would leave no enabled
	// admin, so the API can answer 409 (see IsLastAdminError).
	lastAdmin bool
}

func (e *InputError) Error() string { return e.msg }

func inputErrorf(format string, args ...any) error {
	return &InputError{msg: fmt.Sprintf(format, args...)}
}

// errUserNotFound is the input error for a user that does not exist.
func errUserNotFound(username string) error {
	return &InputError{msg: fmt.Sprintf("user %q not found", username), notFound: true}
}

// The sentences Sharko answers when a change would leave no enabled admin,
// so nobody could log in to manage Sharko any more. %q is the user name.
const (
	LastAdminDeleteSentence  = "Sharko did not delete %q: it is the only admin who can log in. Make another user an admin first, then try again."
	LastAdminDisableSentence = "Sharko did not switch off %q: it is the only admin who can log in. Make another user an admin first, then try again."
	LastAdminRoleSentence    = "Sharko did not change the role of %q: it is the only admin who can log in. Make another user an admin first, then try again."
)

// IsLastAdminError reports whether err is the refusal of a change that would
// leave no enabled admin.
func IsLastAdminError(err error) bool {
	var ie *InputError
	return errors.As(err, &ie) && ie != nil && ie.lastAdmin
}

func lastAdminErrorf(sentence, username string) error {
	return &InputError{msg: fmt.Sprintf(sentence, username), lastAdmin: true}
}

// isEnabledAdmin reports whether an account counts as an admin who can log
// in: switched on, with the admin role. A switched-off admin does not count.
func isEnabledAdmin(enabled bool, role string) bool {
	return enabled && role == "admin"
}

// otherEnabledAdmins counts the enabled admins in accounts other than
// username.
func otherEnabledAdmins(accounts map[string]usersAccount, username string) int {
	n := 0
	for name, a := range accounts {
		if name != username && isEnabledAdmin(a.Enabled, a.Role) {
			n++
		}
	}
	return n
}

// lastAdminUpdateError refuses a change of username from current to
// (enabled, role) when username is an enabled admin, the change makes it
// not one, and no other enabled admin is left. A switch-off is named before
// a role change when a request does both.
func lastAdminUpdateError(accounts map[string]usersAccount, username string, current usersAccount, enabled bool, role string) error {
	if !isEnabledAdmin(current.Enabled, current.Role) || isEnabledAdmin(enabled, role) {
		return nil
	}
	if otherEnabledAdmins(accounts, username) > 0 {
		return nil
	}
	if !enabled {
		return lastAdminErrorf(LastAdminDisableSentence, username)
	}
	return lastAdminErrorf(LastAdminRoleSentence, username)
}

// lastAdminDeleteError refuses the delete of username when it is an enabled
// admin and no other enabled admin is left.
func lastAdminDeleteError(accounts map[string]usersAccount, username string) error {
	current, ok := accounts[username]
	if !ok || !isEnabledAdmin(current.Enabled, current.Role) {
		return nil
	}
	if otherEnabledAdmins(accounts, username) > 0 {
		return nil
	}
	return lastAdminErrorf(LastAdminDeleteSentence, username)
}

// memoryAccounts is the users held in memory, in the shape of the users
// ConfigMap's entries. The caller holds no lock.
func (s *Store) memoryAccounts() map[string]usersAccount {
	s.mu.RLock()
	defer s.mu.RUnlock()
	accounts := make(map[string]usersAccount, len(s.users))
	for name, u := range s.users {
		accounts[name] = usersAccount{Enabled: u.Enabled, Role: u.Role}
	}
	return accounts
}

// CheckNotLastAdmin returns the refusal (see IsLastAdminError) when deleting
// username would leave no enabled admin, and nil when the delete may go on.
//
// The API calls it before it revokes the user's API keys, so a refused
// delete keeps them. DeleteUser checks again on the user list it reads for
// the write: that is the check that holds when two changes race. In
// Kubernetes mode the user list is read fresh; an error reading it is
// returned as is.
func (s *Store) CheckNotLastAdmin(username string) error {
	if s.mode != ModeK8s {
		return lastAdminDeleteError(s.memoryAccounts(), username)
	}
	cm, err := s.clientset.CoreV1().ConfigMaps(s.namespace).Get(context.Background(), s.secretName+"-users", metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("reading ConfigMap: %w", err)
	}
	accounts := make(map[string]usersAccount)
	if existing := cm.Data["accounts"]; existing != "" {
		if err := yaml.Unmarshal([]byte(existing), &accounts); err != nil {
			return fmt.Errorf("reading the user list in the ConfigMap: %w", err)
		}
	}
	return lastAdminDeleteError(accounts, username)
}

// UserMaybeSavedError is what CreateUser returns when the write of the user
// list reported an error and the read that should have told whether it
// landed failed too. The user may or may not be saved, so the temporary
// password CreateUser made is not handed back, and the API must not call
// the create a plain failure (MF review 2, finding 7). Error() is the
// storage errors' own text, for the log only.
type UserMaybeSavedError struct {
	Username string
	err      error
}

func (e *UserMaybeSavedError) Error() string { return e.err.Error() }
func (e *UserMaybeSavedError) Unwrap() error { return e.err }

// IsNotFoundError reports whether err says the user asked for does not
// exist. Such an error is an input error too (see IsInputError).
func IsNotFoundError(err error) bool {
	ie, ok := err.(*InputError)
	return ok && ie != nil && ie.notFound
}

// IsInputError reports whether err is ONLY an input error. An input error
// joined with a storage failure (for example an undo that failed) is not,
// because then something went wrong on the server side too.
func IsInputError(err error) bool {
	ie, ok := err.(*InputError)
	return ok && ie != nil
}

// UserNameTakenByKeySentence is what CreateUser answers when an API key
// already has the name asked for. The %q is the name.
const UserNameTakenByKeySentence = "an API key is already named %q. Pick another user name, or revoke that key first."

// UserNameTakenByUserSentence is what CreateUser answers when a user with
// the same name in other capitals already exists (PRE-BL-4).
const UserNameTakenByUserSentence = "a user is already named %q, and capital letters do not make a different name. Pick another user name."

// UserAccount represents a user account from the ConfigMap.
type UserAccount struct {
	Username string `json:"username"`
	Enabled  bool   `json:"enabled" yaml:"enabled"`
	Role     string `json:"role" yaml:"role"`
}

// Store manages user authentication backed by K8s resources or env vars.
type Store struct {
	mode       Mode
	namespace  string
	secretName string
	clientset  kubernetes.Interface

	// Local mode fallback
	localUser string
	localPass string

	mu sync.RWMutex
	// createMu is held across the whole of CreateUser, from the "already
	// exists" check to the in-memory update. Sharko runs as one instance, so
	// this is what stops two creates of the same name from running at the
	// same time: the second one waits, then sees the user and stops. Without
	// it both could pass the check, and a lost answer on one of them could
	// make it report a user the other one made (LO-7 R1). It is a separate
	// lock from mu, because CreateUser takes mu for short reads and writes.
	//
	// UpdateUserFields and DeleteUser hold it too, from the read of the saved
	// user to the last write. Two changes to one user at the same instant (a
	// disable and a role change) used to each read the old user, and the
	// one that wrote last undid the other (leftover LO-19).
	createMu sync.Mutex
	// afterUserFieldsRead is a test seam: when set, UpdateUserFields calls it
	// between reading the saved user and writing the change, so a test can
	// force two changes into the worst order.
	afterUserFieldsRead func()
	// Cached data from K8s
	users    map[string]*UserAccount
	passHash map[string]string // username -> bcrypt hash
	// mustChange holds the users who must pick a new password before
	// anything else (see mustChangePasswordSuffix). In Kubernetes mode it
	// mirrors the `<username>.mustChangePassword` keys in the auth Secret.
	mustChange map[string]bool
	// heldMarks keeps a "must pick a new password" mark that could not be
	// saved, for as long as the user's password hash stays the one named
	// here. reload reads the Secret back and would drop such a mark at the
	// next login; with this it holds until the password really changes.
	heldMarks map[string]string
	// ownHashes is the last password hash this server wrote for each user.
	// reload uses it to tell a change made here from a change made outside
	// the server, such as `sharko reset-admin` (PRE-AUTH-1). It is set
	// before the write, so a reload that runs between the write and the
	// update of passHash does not take the server's own change for an
	// outside one.
	ownHashes map[string]string
	// onOutsidePasswordChange is called for each user whose password hash
	// changed outside this server. reload calls it after it lets go of mu.
	onOutsidePasswordChange func(username string)

	// Per-user GitHub PATs, encrypted at rest. See user_tokens.go.
	// In K8s mode this mirrors the `<username>.github_token` keys in the auth Secret;
	// in local mode it is in-memory only.
	userTokens map[string]string // username -> AES-256-GCM ciphertext (base64)

	// API tokens. Held in memory for authentication speed; persisted
	// across restarts once InitTokenPersistence installs a persister
	// (K8s: the sharko-api-tokens Secret; local: a 0600 file). A nil
	// persister means pure in-memory — demo mode and unit tests.
	// See token_persistence.go.
	tokens         map[string]*APIToken // name -> token
	tokenPersister tokenPersister       // nil until InitTokenPersistence
}

// NewStore creates an auth store with auto-detection of the backend mode.
// It tries K8s in-cluster config first, then falls back to env vars.
func NewStore() *Store {
	s := &Store{
		users:      make(map[string]*UserAccount),
		passHash:   make(map[string]string),
		mustChange: make(map[string]bool),
		userTokens: make(map[string]string),
		tokens:     make(map[string]*APIToken),
	}

	// Try K8s mode first
	config, err := rest.InClusterConfig()
	if err == nil {
		clientset, err := kubernetes.NewForConfig(config)
		if err == nil {
			s.mode = ModeK8s
			s.clientset = clientset
			s.namespace = detectNamespace()
			// V411 Story U: users and hashes live in objects Sharko owns
			// (SHARKO_AUTH_SECRET_NAME, default "<chart Secret>-auth"), not
			// in the chart's Secret. The chart's Secret is only read once,
			// to copy an existing install's users over.
			legacySecretName := getEnvDefault("SHARKO_SECRET_NAME", "sharko")
			s.secretName = getEnvDefault("SHARKO_AUTH_SECRET_NAME", legacySecretName+"-auth")
			slog.Info("auth store initialized in K8s mode", "namespace", s.namespace, "secret", s.secretName)
			if err := s.ensureOwnedStoreWithRetry(legacySecretName, 5, 2*time.Second); err != nil {
				slog.Error("auth store: the users store could not be made or copied; logins will fail until Sharko restarts", "error", err)
			}
			// Load initial data
			if err := s.reload(); err != nil {
				slog.Warn("failed to load auth data from K8s, will retry on requests", "error", err)
			}
			return s
		}
	}

	// Fall back to local mode (env vars)
	s.mode = ModeLocal
	s.localUser = os.Getenv("SHARKO_AUTH_USER")
	s.localPass = os.Getenv("SHARKO_AUTH_PASSWORD")

	if s.localUser != "" {
		s.users[s.localUser] = &UserAccount{
			Username: s.localUser,
			Enabled:  true,
			Role:     "admin",
		}
		s.passHash[s.localUser] = s.localPass
	}

	if s.localUser != "" {
		slog.Info("auth store initialized in local mode", "user", s.localUser)
	} else {
		slog.Info("auth store initialized in local mode (no credentials configured, auth disabled)")
	}

	return s
}

// Mode returns the current auth backend mode.
func (s *Store) Mode() Mode {
	return s.mode
}

// HasUsers returns true if any user accounts are configured.
func (s *Store) HasUsers() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return len(s.users) > 0
}

// ValidateCredentials checks if the given username/password combination is valid.
func (s *Store) ValidateCredentials(username, password string) bool {
	// Reload from K8s on each validation to pick up changes
	if s.mode == ModeK8s {
		if err := s.reload(); err != nil {
			slog.Error("failed to reload auth data", "error", err)
		}
	}

	s.mu.RLock()
	defer s.mu.RUnlock()

	user, ok := s.users[username]
	if !ok || !user.Enabled {
		return false
	}

	hash, ok := s.passHash[username]
	if !ok || hash == "" {
		return false
	}

	// Check bcrypt hash first.
	if strings.HasPrefix(hash, "$2") {
		return bcrypt.CompareHashAndPassword([]byte(hash), []byte(password)) == nil
	}
	// Plaintext fallback only in local dev mode. In K8s mode, passwords must be bcrypt-hashed.
	if s.mode == ModeLocal {
		return hash == password
	}
	slog.Warn("password for user is not bcrypt-hashed — rejecting in K8s mode", "username", username)
	return false
}

// MustChangePassword reports whether username must pick a new password
// before Sharko does anything else for them (leftover LO-24).
func (s *Store) MustChangePassword(username string) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.mustChange[username]
}

// holdMarkLocked keeps username's mark through a reload while their saved
// password hash is still hash (see heldMarks). The caller holds s.mu.
func (s *Store) holdMarkLocked(username, hash string) {
	if s.heldMarks == nil {
		s.heldMarks = make(map[string]string)
	}
	s.heldMarks[username] = hash
}

// noteOwnHash records hash as the password hash this server is about to
// write for username (see ownHashes).
func (s *Store) noteOwnHash(username, hash string) {
	s.mu.Lock()
	if s.ownHashes == nil {
		s.ownHashes = make(map[string]string)
	}
	s.ownHashes[username] = hash
	s.mu.Unlock()
}

// SetOutsidePasswordChangeHook sets what happens when reload finds that a
// user's password was changed outside this server, for example by
// `sharko reset-admin`. The server uses it to log that user out everywhere,
// because whoever changed the password did not want the old logins to go on.
func (s *Store) SetOutsidePasswordChangeHook(fn func(username string)) {
	s.mu.Lock()
	s.onOutsidePasswordChange = fn
	s.mu.Unlock()
}

// WatchOutsideChanges reads the auth Secret again every `every` until ctx
// ends, so a password changed outside the server is seen soon even when
// nobody logs in. Kubernetes mode only; elsewhere it does nothing. A read
// that fails is tried again at the next tick, the same as at a login.
func (s *Store) WatchOutsideChanges(ctx context.Context, every time.Duration) {
	if s.mode != ModeK8s || every <= 0 {
		return
	}
	go func() {
		ticker := time.NewTicker(every)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				_ = s.reload()
			}
		}
	}()
}

// setMustChangeLocked puts the "must pick a new password" mark on username,
// or takes it off. The caller holds s.mu.
func (s *Store) setMustChangeLocked(username string, on bool) {
	if !on {
		delete(s.mustChange, username)
		return
	}
	if s.mustChange == nil {
		s.mustChange = make(map[string]bool)
	}
	s.mustChange[username] = true
}

// ErrCurrentPasswordIncorrect is returned by UpdatePassword when the current
// password the caller typed is wrong. The API answers 401 for it. Callers spot
// it with errors.Is, never by reading the error text.
var ErrCurrentPasswordIncorrect = errors.New("current password is incorrect")

// UpdatePassword changes a user's own password. Verifies the current password
// first.
//
// A wrong current password is ErrCurrentPasswordIncorrect. A new password
// that is too short is an input error (see IsInputError). Anything else is a
// storage failure. In Kubernetes mode the Secret is read fresh and the write
// retries on a conflict (retry.RetryOnConflict), the same way ResetPassword
// does, so a change another writer made at the same time is kept. No error
// holds the password or its hash.
func (s *Store) UpdatePassword(username, currentPassword, newPassword string) error {
	if !s.ValidateCredentials(username, currentPassword) {
		return ErrCurrentPasswordIncorrect
	}

	if len(newPassword) < 12 {
		return inputErrorf("new password must be at least 12 characters")
	}
	// Over 72 bytes the hashing library refuses, and that came back as an
	// HTTP 500 with the library's own words.
	if len(newPassword) > maxPasswordBytes {
		return inputErrorf(PasswordTooLongSentence)
	}
	if newPassword == currentPassword {
		return inputErrorf(PasswordSameAsOldSentence)
	}

	hash, err := bcrypt.GenerateFromPassword([]byte(newPassword), bcrypt.DefaultCost)
	if err != nil {
		return fmt.Errorf("hashing password: %w", err)
	}

	hashStr := string(hash)

	if s.mode == ModeK8s {
		s.noteOwnHash(username, hashStr)
		ctx := context.Background()
		secrets := s.clientset.CoreV1().Secrets(s.namespace)
		err := retry.RetryOnConflict(retry.DefaultRetry, func() error {
			secret, err := secrets.Get(ctx, s.secretName, metav1.GetOptions{})
			if err != nil {
				return fmt.Errorf("reading Secret: %w", err)
			}
			if secret.Data == nil {
				secret.Data = make(map[string][]byte)
			}
			secret.Data[username+".password"] = hash
			// Remove initial password key if it exists (already changed)
			delete(secret.Data, username+".initialPassword")
			// The user picked their own password, so the mark goes.
			delete(secret.Data, MustChangePasswordKey(username))
			if _, err := secrets.Update(ctx, secret, metav1.UpdateOptions{}); err != nil {
				// Wrapped with %w so RetryOnConflict still sees a conflict.
				return fmt.Errorf("updating Secret: %w", err)
			}
			return nil
		})
		if err != nil {
			return err
		}
	} else {
		// Local mode: update env var and in-memory
		os.Setenv("SHARKO_AUTH_PASSWORD", hashStr)
		s.localPass = hashStr
	}

	s.mu.Lock()
	s.passHash[username] = hashStr
	s.setMustChangeLocked(username, false)
	s.mu.Unlock()

	slog.Info("password updated", "username", username)
	return nil
}

// GetUser returns a user account by username, or nil if not found.
func (s *Store) GetUser(username string) *UserAccount {
	s.mu.RLock()
	defer s.mu.RUnlock()
	u, ok := s.users[username]
	if !ok {
		return nil
	}
	// Return a copy
	copy := *u
	return &copy
}

// ListUsers returns all configured user accounts.
func (s *Store) ListUsers() []UserAccount {
	s.mu.RLock()
	defer s.mu.RUnlock()
	result := make([]UserAccount, 0, len(s.users))
	for _, u := range s.users {
		result = append(result, *u)
	}
	// By name, so the list is in the same order on every load.
	sort.Slice(result, func(i, j int) bool { return result[i].Username < result[j].Username })
	return result
}

// CreateUser adds a new user account with a temporary password.
// Returns the generated password so the admin can share it.
func (s *Store) CreateUser(username, role string) (string, error) {
	if username == "" {
		return "", inputErrorf("username is required")
	}
	// Count characters, not bytes: a 32-character name with an accent in it
	// is more than 63 bytes, and used to be called too long when the real
	// problem is the letter (BLIND-6).
	if utf8.RuneCountInString(username) > maxUsernameLength {
		return "", ErrUsernameTooLong
	}
	if !usernamePattern.MatchString(username) {
		return "", ErrInvalidUsername
	}
	if IsReservedName(username) {
		return "", inputErrorf(ReservedNameSentence, username)
	}
	if role == "" {
		role = "viewer"
	}
	if role != "admin" && role != "operator" && role != "viewer" {
		return "", inputErrorf("role must be admin, operator, or viewer")
	}

	// One create at a time, from the check below to the in-memory update.
	s.createMu.Lock()
	defer s.createMu.Unlock()

	// Check if user already exists
	s.mu.RLock()
	if _, exists := s.users[username]; exists {
		s.mu.RUnlock()
		return "", inputErrorf("user %q already exists", username)
	}
	// Capitals do not make a different user either: the audit log and the
	// pull requests Sharko opens name the user, and `Bob` next to `bob`
	// cannot be told apart there (PRE-BL-4). Users that already differ only
	// in capitals stay as they are.
	for existing := range s.users {
		if strings.EqualFold(existing, username) {
			s.mu.RUnlock()
			return "", inputErrorf(UserNameTakenByUserSentence, existing)
		}
	}
	// A user and an API key must never share a name: everything Sharko
	// writes down about a call (the audit log, who made a pull request)
	// names the caller, and two callers with one name cannot be told apart.
	// Capitals do not count (leftover LO-26).
	if key, taken := s.tokenNamedLikeLocked(username); taken {
		s.mu.RUnlock()
		return "", inputErrorf(UserNameTakenByKeySentence, key)
	}
	s.mu.RUnlock()

	// Generate a temporary password
	tempPass := generateTempPassword()
	hash, err := bcrypt.GenerateFromPassword([]byte(tempPass), bcrypt.DefaultCost)
	if err != nil {
		return "", fmt.Errorf("hashing password: %w", err)
	}

	if s.mode == ModeK8s {
		s.noteOwnHash(username, string(hash))
		if err := s.createUserK8s(username, role, hash); err != nil {
			return "", err
		}
	}

	// Update in-memory
	s.mu.Lock()
	s.users[username] = &UserAccount{Username: username, Enabled: true, Role: role}
	s.passHash[username] = string(hash)
	delete(s.userTokens, username)
	// The admin knows this password, so the user must pick their own.
	s.setMustChangeLocked(username, true)
	s.mu.Unlock()

	slog.Info("user created", "username", username, "role", role)
	return tempPass, nil
}

// usersAccount is the shape of one entry in the users ConfigMap.
type usersAccount struct {
	Enabled bool   `yaml:"enabled"`
	Role    string `yaml:"role"`
}

// createUserK8s saves a new user in Kubernetes in two writes.
//
// The order matters. The password goes into the auth Secret FIRST. A password
// entry with no matching user entry is harmless: nobody can log in with it,
// because a login needs the user entry too (see ValidateCredentials). Only
// then is the user entry added to the users ConfigMap. So if the first write
// fails, nothing was saved at all. If the second write fails, the password
// entry is taken back out again.
//
// Every write reads the object fresh and retries on a conflict
// (retry.RetryOnConflict). A real API server refuses an update that carries
// an old resourceVersion, so an undo that re-sends an object read earlier
// would be refused and leave the half-made user behind.
//
// No error returned from here holds the password or its hash.
func (s *Store) createUserK8s(username, role string, hash []byte) error {
	ctx := context.Background()
	cmName := s.secretName + "-users"
	cms := s.clientset.CoreV1().ConfigMaps(s.namespace)
	secrets := s.clientset.CoreV1().Secrets(s.namespace)
	passKey := username + ".password"
	markKey := MustChangePasswordKey(username)

	// Look before writing anything: if the user is already in the ConfigMap
	// (for example our in-memory copy is behind), stop before the password
	// write could replace that user's real password.
	cm, err := cms.Get(ctx, cmName, metav1.GetOptions{})
	if err != nil {
		return fmt.Errorf("reading ConfigMap: %w", err)
	}
	if accountsHasUser(cm.Data["accounts"], username) {
		return inputErrorf("user %q already exists", username)
	}
	if existing, ok := accountsNamedLike(cm.Data["accounts"], username); ok {
		return inputErrorf(UserNameTakenByUserSentence, existing)
	}

	// Write 1: the password, and the mark that says the user must pick a
	// new one, into the Secret.
	var (
		hadOldPass bool
		oldPass    []byte
		hadOldMark bool
		oldMark    []byte
		stage      string
	)
	err = retry.RetryOnConflict(retry.DefaultRetry, func() error {
		stage = "reading Secret"
		secret, err := secrets.Get(ctx, s.secretName, metav1.GetOptions{})
		if err != nil {
			return err
		}
		if secret.Data == nil {
			secret.Data = make(map[string][]byte)
		}
		oldPass, hadOldPass = secret.Data[passKey]
		oldMark, hadOldMark = secret.Data[markKey]
		secret.Data[passKey] = hash
		secret.Data[markKey] = []byte("true")
		// A GitHub token saved under this name belongs to an earlier user
		// whose delete could not clear it (AUTH-11). The new user must not
		// get it, so it goes now, and is not put back on an undo.
		delete(secret.Data, username+userTokenSuffix)
		stage = "updating Secret"
		_, err = secrets.Update(ctx, secret, metav1.UpdateOptions{})
		return err
	})
	if err != nil {
		return fmt.Errorf("%s: %w", stage, err)
	}

	// Write 2: the user entry, into the ConfigMap.
	var errExists = inputErrorf("user %q already exists", username)
	err = retry.RetryOnConflict(retry.DefaultRetry, func() error {
		stage = "reading ConfigMap"
		cm, err := cms.Get(ctx, cmName, metav1.GetOptions{})
		if err != nil {
			return err
		}
		if cm.Data == nil {
			cm.Data = make(map[string]string)
		}
		accounts := make(map[string]usersAccount)
		if existing := cm.Data["accounts"]; existing != "" {
			if err := yaml.Unmarshal([]byte(existing), &accounts); err != nil {
				stage = "reading the user list in the ConfigMap"
				return err
			}
		}
		if _, ok := accounts[username]; ok {
			stage = ""
			return errExists
		}
		accounts[username] = usersAccount{Enabled: true, Role: role}
		data, err := yaml.Marshal(accounts)
		if err != nil {
			stage = "writing the user list"
			return err
		}
		cm.Data["accounts"] = string(data)
		stage = "updating ConfigMap"
		_, err = cms.Update(ctx, cm, metav1.UpdateOptions{})
		return err
	})
	if err != nil {
		firstErr := err
		if stage != "" {
			firstErr = fmt.Errorf("%s: %w", stage, err)
		}
		// The ConfigMap write may have landed even though we got an error
		// back (for example the answer was lost to a timeout). Then the
		// user is already made, and taking the password back out would
		// leave a user who has no password. So read the user list again
		// before any undo.
		if stage == "updating ConfigMap" {
			made, checkErr := s.userWasSaved(ctx, cmName, username, role, passKey, hash)
			if checkErr != nil {
				// We cannot tell. Leave the password where it is: a
				// password with no user entry cannot be used to log in,
				// but a user entry with no password locks that user out.
				return &UserMaybeSavedError{Username: username, err: errors.Join(firstErr, fmt.Errorf(
					"could not check whether user %q was saved, so the password entry was left in the Secret: %w",
					username, checkErr))}
			}
			if made {
				slog.Warn("the user list write reported an error but the user was saved",
					"username", username, "error", err)
				return nil
			}
		}
		if undoErr := s.undoPasswordSave(ctx, passKey, hash, hadOldPass, oldPass, markKey, hadOldMark, oldMark); undoErr != nil {
			return errors.Join(firstErr, fmt.Errorf(
				"could not take the password entry for user %q back out of the Secret, so it is still there with no user to go with it: %w",
				username, undoErr))
		}
		return firstErr
	}
	return nil
}

// userWasSaved reads the users ConfigMap and the Secret fresh, and reports
// whether the user entry we wrote is there AND the Secret still holds the
// password hash we wrote. All of it must be true: then the user can log in
// with the password CreateUser hands back, with the role that was asked for,
// so the create counts as done.
//
// "The entry we wrote" means: enabled, and the role we asked for. An entry
// with any other role, or a disabled one, was written by someone else (for
// example another create of the same name), so it does not count (LO-7 R1).
// A user list that cannot be read does not count either.
func (s *Store) userWasSaved(ctx context.Context, cmName, username, role, passKey string, ours []byte) (bool, error) {
	cm, err := s.clientset.CoreV1().ConfigMaps(s.namespace).Get(ctx, cmName, metav1.GetOptions{})
	if err != nil {
		return false, fmt.Errorf("reading ConfigMap: %w", err)
	}
	entry, ok := accountsEntry(cm.Data["accounts"], username)
	if !ok || !entry.Enabled || entry.Role != role {
		return false, nil
	}
	secret, err := s.clientset.CoreV1().Secrets(s.namespace).Get(ctx, s.secretName, metav1.GetOptions{})
	if err != nil {
		return false, fmt.Errorf("reading Secret: %w", err)
	}
	return string(secret.Data[passKey]) == string(ours), nil
}

// undoPasswordSave takes back the password entry createUserK8s wrote, and
// the "must pick a new password" mark that went with it. It reads the Secret
// fresh on every try. If the entry no longer holds the hash we wrote,
// someone else changed it since, and both are left alone.
func (s *Store) undoPasswordSave(ctx context.Context, passKey string, ours []byte, hadOld bool, old []byte, markKey string, hadOldMark bool, oldMark []byte) error {
	secrets := s.clientset.CoreV1().Secrets(s.namespace)
	return retry.RetryOnConflict(retry.DefaultRetry, func() error {
		secret, err := secrets.Get(ctx, s.secretName, metav1.GetOptions{})
		if apierrors.IsNotFound(err) {
			return nil
		}
		if err != nil {
			return err
		}
		current, ok := secret.Data[passKey]
		if !ok || string(current) != string(ours) {
			return nil
		}
		if hadOld {
			secret.Data[passKey] = old
		} else {
			delete(secret.Data, passKey)
		}
		if hadOldMark {
			secret.Data[markKey] = oldMark
		} else {
			delete(secret.Data, markKey)
		}
		_, err = secrets.Update(ctx, secret, metav1.UpdateOptions{})
		return err
	})
}

// accountsHasUser reports whether the accounts YAML from the users ConfigMap
// has an entry for username.
func accountsHasUser(accountsYAML, username string) bool {
	_, ok := accountsEntry(accountsYAML, username)
	return ok
}

// accountsNamedLike returns the user in the users ConfigMap's accounts YAML
// whose name is username in other capitals. It reports false when there is
// none, or when the YAML cannot be read.
func accountsNamedLike(accountsYAML, username string) (string, bool) {
	if accountsYAML == "" {
		return "", false
	}
	accounts := make(map[string]usersAccount)
	if err := yaml.Unmarshal([]byte(accountsYAML), &accounts); err != nil {
		return "", false
	}
	for name := range accounts {
		if name != username && strings.EqualFold(name, username) {
			return name, true
		}
	}
	return "", false
}

// accountsEntry returns the entry for username in the users ConfigMap's
// accounts YAML. It reports false when there is none, or when the YAML
// cannot be read.
func accountsEntry(accountsYAML, username string) (usersAccount, bool) {
	if accountsYAML == "" {
		return usersAccount{}, false
	}
	accounts := make(map[string]usersAccount)
	if err := yaml.Unmarshal([]byte(accountsYAML), &accounts); err != nil {
		return usersAccount{}, false
	}
	entry, ok := accounts[username]
	return entry, ok
}

// UpdateUser updates a user's role and enabled status.
//
// A user that does not exist or a role that is not known is an input error
// (see IsInputError). In Kubernetes mode the users ConfigMap is read fresh
// and the write retries on a conflict (retry.RetryOnConflict), the same way
// createUserK8s does. A user list that cannot be read is never written back:
// that would throw away every other user. Every storage error is returned.
func (s *Store) UpdateUser(username string, enabled bool, role string) error {
	return s.UpdateUserFields(username, &enabled, role)
}

// UpdateUserFields is UpdateUser where each part is optional: a nil enabled
// keeps the saved on/off state, and an empty role keeps the saved role.
//
// This is what the API uses. A request that only changes the role must not
// touch the on/off state: it used to turn a disabled account back on, because
// a missing "enabled" was read as true.
func (s *Store) UpdateUserFields(username string, enabledPtr *bool, role string) error {
	if role != "" && role != "admin" && role != "operator" && role != "viewer" {
		return inputErrorf("role must be admin, operator, or viewer")
	}

	// One change to the users at a time, from the read below to the last
	// write, so a second change starts from the first one's result.
	s.createMu.Lock()
	defer s.createMu.Unlock()

	s.mu.RLock()
	user, exists := s.users[username]
	var saved UserAccount
	if exists {
		saved = *user
	}
	s.mu.RUnlock()
	if !exists {
		return errUserNotFound(username)
	}
	if s.afterUserFieldsRead != nil {
		s.afterUserFieldsRead()
	}
	enabled := saved.Enabled
	if enabledPtr != nil {
		enabled = *enabledPtr
	}
	requestedRole := role
	if role == "" {
		role = saved.Role
	}

	if s.mode != ModeK8s {
		current := usersAccount{Enabled: saved.Enabled, Role: saved.Role}
		if err := lastAdminUpdateError(s.memoryAccounts(), username, current, enabled, role); err != nil {
			return err
		}
	}

	if s.mode == ModeK8s {
		// The left-out parts come from the saved entry read inside the
		// write, not from our copy in memory, which can be behind.
		var err error
		enabled, role, err = s.updateUserEntryK8s(context.Background(), username, enabledPtr, requestedRole, saved.Role)
		if err != nil {
			return err
		}
	}

	s.mu.Lock()
	s.users[username] = &UserAccount{Username: username, Enabled: enabled, Role: role}
	s.mu.Unlock()

	slog.Info("user updated", "username", username, "role", role, "enabled", enabled)
	return nil
}

// updateUserEntryK8s writes the new role and enabled status for username
// into the users ConfigMap, and returns what it wrote.
//
// A nil enabledPtr keeps the enabled status saved in the ConfigMap, and an
// empty role keeps the saved role (memoryRole, our copy in memory, is used
// only when the saved entry has no role). Both are read fresh inside every
// retry, so a change saved a moment earlier is never undone with an old
// value. A user that is no longer in the ConfigMap is not written back.
func (s *Store) updateUserEntryK8s(ctx context.Context, username string, enabledPtr *bool, role, memoryRole string) (bool, string, error) {
	cms := s.clientset.CoreV1().ConfigMaps(s.namespace)
	cmName := s.secretName + "-users"
	var wroteEnabled bool
	var wroteRole string
	err := retry.RetryOnConflict(retry.DefaultRetry, func() error {
		cm, err := cms.Get(ctx, cmName, metav1.GetOptions{})
		if err != nil {
			return fmt.Errorf("reading ConfigMap: %w", err)
		}
		if cm.Data == nil {
			cm.Data = make(map[string]string)
		}
		accounts := make(map[string]usersAccount)
		if existing := cm.Data["accounts"]; existing != "" {
			if err := yaml.Unmarshal([]byte(existing), &accounts); err != nil {
				return fmt.Errorf("reading the user list in the ConfigMap: %w", err)
			}
		}
		current, ok := accounts[username]
		if !ok {
			return errUserNotFound(username)
		}
		enabled := current.Enabled
		if enabledPtr != nil {
			enabled = *enabledPtr
		}
		newRole := role
		if newRole == "" {
			newRole = current.Role
		}
		if newRole == "" {
			newRole = memoryRole
		}
		// Checked on the list read for this write, so two changes at
		// the same time cannot both take away the last admin.
		if err := lastAdminUpdateError(accounts, username, current, enabled, newRole); err != nil {
			return err
		}
		wroteEnabled, wroteRole = enabled, newRole
		accounts[username] = usersAccount{Enabled: enabled, Role: newRole}
		data, err := yaml.Marshal(accounts)
		if err != nil {
			return fmt.Errorf("writing the user list: %w", err)
		}
		cm.Data["accounts"] = string(data)
		if _, err := cms.Update(ctx, cm, metav1.UpdateOptions{}); err != nil {
			// Wrapped with %w so RetryOnConflict still sees a conflict.
			return fmt.Errorf("updating ConfigMap: %w", err)
		}
		return nil
	})
	if err != nil {
		return false, "", err
	}
	return wroteEnabled, wroteRole, nil
}

// DeleteUser removes a user account.
//
// In Kubernetes mode it takes the user entry out of the users ConfigMap
// first, then the user's keys out of the Secret: the password, the first
// password, and the saved GitHub token. Once the user entry is gone nobody
// can log in as that user, so that write goes first. Each write reads the
// object fresh and retries on a conflict (retry.RetryOnConflict), the same
// way createUserK8s does, and every error is returned. No error holds a
// password, its hash, or a token.
func (s *Store) DeleteUser(username string) error {
	// Not at the same time as a create or a change of this user (see
	// createMu): a change that read the user before the delete would write
	// it back.
	s.createMu.Lock()
	defer s.createMu.Unlock()

	s.mu.RLock()
	_, exists := s.users[username]
	s.mu.RUnlock()
	if !exists {
		return errUserNotFound(username)
	}

	if s.mode != ModeK8s {
		if err := lastAdminDeleteError(s.memoryAccounts(), username); err != nil {
			return err
		}
	}

	if s.mode == ModeK8s {
		ctx := context.Background()
		if err := s.removeUserEntryK8s(ctx, username); err != nil {
			if IsLastAdminError(err) {
				// Returned as is, so the API can tell it apart.
				return err
			}
			return fmt.Errorf("removing user %q from the user list: %w", username, err)
		}
		if err := s.removeUserKeysK8s(ctx, username); err != nil {
			// The user entry is already gone, so this user cannot log in.
			// Drop it from memory too, and say what is left behind.
			s.forgetUser(username)
			return fmt.Errorf("user %q was removed from the user list, but the password and GitHub token entries could not be taken out of the Secret: %w", username, err)
		}
	}

	s.forgetUser(username)

	slog.Info("user deleted", "username", username)
	return nil
}

// forgetUser drops everything held in memory for username: the account, the
// password hash, the "must pick a new password" mark and the saved GitHub
// token.
func (s *Store) forgetUser(username string) {
	s.mu.Lock()
	delete(s.users, username)
	delete(s.passHash, username)
	delete(s.mustChange, username)
	delete(s.userTokens, username)
	s.mu.Unlock()
}

// removeUserEntryK8s takes username out of the users ConfigMap. A missing
// ConfigMap or a missing entry means there is nothing to remove. A user list
// that cannot be read is an error: writing it back would throw away every
// other user.
func (s *Store) removeUserEntryK8s(ctx context.Context, username string) error {
	cms := s.clientset.CoreV1().ConfigMaps(s.namespace)
	cmName := s.secretName + "-users"
	return retry.RetryOnConflict(retry.DefaultRetry, func() error {
		cm, err := cms.Get(ctx, cmName, metav1.GetOptions{})
		if apierrors.IsNotFound(err) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("reading ConfigMap: %w", err)
		}
		accounts := make(map[string]interface{})
		if existing := cm.Data["accounts"]; existing != "" {
			if err := yaml.Unmarshal([]byte(existing), &accounts); err != nil {
				return fmt.Errorf("reading the user list in the ConfigMap: %w", err)
			}
		}
		if _, ok := accounts[username]; !ok {
			return nil
		}
		// Checked on the list read for this write, so two changes at the
		// same time cannot both take away the last admin.
		typed := make(map[string]usersAccount)
		if err := yaml.Unmarshal([]byte(cm.Data["accounts"]), &typed); err != nil {
			return fmt.Errorf("reading the user list in the ConfigMap: %w", err)
		}
		if err := lastAdminDeleteError(typed, username); err != nil {
			return err
		}
		delete(accounts, username)
		data, err := yaml.Marshal(accounts)
		if err != nil {
			return fmt.Errorf("writing the user list: %w", err)
		}
		cm.Data["accounts"] = string(data)
		if _, err := cms.Update(ctx, cm, metav1.UpdateOptions{}); err != nil {
			// Wrapped with %w so RetryOnConflict still sees a conflict.
			return fmt.Errorf("updating ConfigMap: %w", err)
		}
		return nil
	})
}

// removeUserKeysK8s takes the keys for username out of the auth Secret:
// the password, the first password, the "must pick a new password" mark and
// the saved GitHub token (`<username>.github_token`, see user_tokens.go). A
// missing Secret or missing keys mean there is nothing to do.
func (s *Store) removeUserKeysK8s(ctx context.Context, username string) error {
	secrets := s.clientset.CoreV1().Secrets(s.namespace)
	keys := []string{username + ".password", username + ".initialPassword", MustChangePasswordKey(username), username + userTokenSuffix}
	return retry.RetryOnConflict(retry.DefaultRetry, func() error {
		secret, err := secrets.Get(ctx, s.secretName, metav1.GetOptions{})
		if apierrors.IsNotFound(err) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("reading Secret: %w", err)
		}
		changed := false
		for _, k := range keys {
			if _, ok := secret.Data[k]; ok {
				delete(secret.Data, k)
				changed = true
			}
		}
		if !changed {
			return nil
		}
		if _, err := secrets.Update(ctx, secret, metav1.UpdateOptions{}); err != nil {
			return fmt.Errorf("updating Secret: %w", err)
		}
		return nil
	})
}

// ResetPassword generates a new temporary password for a user. The user
// must pick a new password when they next log in (leftover LO-24): the
// admin who reset it knows this one.
//
// A user that does not exist is an input error (see IsInputError). In
// Kubernetes mode the Secret is read fresh and the write retries on a
// conflict (retry.RetryOnConflict). No error holds the password or its hash.
func (s *Store) ResetPassword(username string) (string, error) {
	s.mu.RLock()
	_, exists := s.users[username]
	s.mu.RUnlock()
	if !exists {
		return "", errUserNotFound(username)
	}

	tempPass := generateTempPassword()
	hash, err := bcrypt.GenerateFromPassword([]byte(tempPass), bcrypt.DefaultCost)
	if err != nil {
		return "", fmt.Errorf("hashing password: %w", err)
	}

	if s.mode == ModeK8s {
		s.noteOwnHash(username, string(hash))
		ctx := context.Background()
		secrets := s.clientset.CoreV1().Secrets(s.namespace)
		err := retry.RetryOnConflict(retry.DefaultRetry, func() error {
			secret, err := secrets.Get(ctx, s.secretName, metav1.GetOptions{})
			if err != nil {
				return fmt.Errorf("reading Secret: %w", err)
			}
			if secret.Data == nil {
				secret.Data = make(map[string][]byte)
			}
			secret.Data[username+".password"] = hash
			secret.Data[MustChangePasswordKey(username)] = []byte("true")
			if _, err := secrets.Update(ctx, secret, metav1.UpdateOptions{}); err != nil {
				// Wrapped with %w so RetryOnConflict still sees a conflict.
				return fmt.Errorf("updating Secret: %w", err)
			}
			return nil
		})
		if err != nil {
			return "", err
		}
	}

	s.mu.Lock()
	s.passHash[username] = string(hash)
	s.setMustChangeLocked(username, true)
	s.mu.Unlock()

	slog.Info("password reset", "username", username)
	return tempPass, nil
}

func generateTempPassword() string {
	const chars = "abcdefghijkmnpqrstuvwxyzABCDEFGHJKLMNPQRSTUVWXYZ23456789"
	b := make([]byte, 12)
	randBytes := make([]byte, 12)
	cryptoRand.Read(randBytes)
	for i := range b {
		b[i] = chars[int(randBytes[i])%len(chars)]
	}
	return string(b)
}

// reload reads user accounts from ConfigMap and password hashes from Secret.
func (s *Store) reload() error {
	if s.mode != ModeK8s {
		return nil
	}

	ctx := context.Background()
	users := make(map[string]*UserAccount)
	passHash := make(map[string]string)
	mustChange := make(map[string]bool)

	// Read ConfigMap for user accounts
	cmName := s.secretName + "-users"
	cm, err := s.clientset.CoreV1().ConfigMaps(s.namespace).Get(ctx, cmName, metav1.GetOptions{})
	if err != nil {
		return fmt.Errorf("failed to read ConfigMap %s: %w", cmName, err)
	}

	accountsYAML, ok := cm.Data["accounts"]
	if ok {
		var accounts map[string]struct {
			Enabled bool   `yaml:"enabled"`
			Role    string `yaml:"role"`
		}
		if err := yaml.Unmarshal([]byte(accountsYAML), &accounts); err != nil {
			return fmt.Errorf("failed to parse accounts YAML: %w", err)
		}
		for name, acct := range accounts {
			users[name] = &UserAccount{
				Username: name,
				Enabled:  acct.Enabled,
				Role:     acct.Role,
			}
		}
	}

	// Read Secret for password hashes
	secret, err := s.clientset.CoreV1().Secrets(s.namespace).Get(ctx, s.secretName, metav1.GetOptions{})
	if err != nil {
		return fmt.Errorf("failed to read Secret %s: %w", s.secretName, err)
	}

	for key, val := range secret.Data {
		if strings.HasSuffix(key, ".password") {
			username := strings.TrimSuffix(key, ".password")
			passHash[username] = string(val)
		}
		if strings.HasSuffix(key, mustChangePasswordSuffix) && string(val) == "true" {
			mustChange[strings.TrimSuffix(key, mustChangePasswordSuffix)] = true
		}
		// The first password the chart made is still in the Secret: it was
		// printed, and the admin has not picked their own yet (their own
		// change takes this key out in the same write that saves the new
		// password). That counts as the mark too, so a mark write that
		// failed at the first start is not lost at the first login (AUTH-7).
		if key == chartFirstPasswordKey && len(val) > 0 {
			mustChange["admin"] = true
		}
	}

	s.mu.Lock()
	for user, hash := range s.heldMarks {
		if passHash[user] == hash {
			mustChange[user] = true
		} else {
			delete(s.heldMarks, user)
		}
	}
	// A password that changed since the last read, to a hash this server
	// did not write, was changed outside it (PRE-AUTH-1). A new user, or a
	// user whose password was taken out, does not count.
	var changedOutside []string
	for user, newHash := range passHash {
		oldHash := s.passHash[user]
		if oldHash == "" || newHash == "" || newHash == oldHash || newHash == s.ownHashes[user] {
			continue
		}
		changedOutside = append(changedOutside, user)
	}
	hook := s.onOutsidePasswordChange
	s.users = users
	s.passHash = passHash
	s.mustChange = mustChange
	s.hydrateTokensFromSecretData(secret.Data)
	s.mu.Unlock()

	if hook != nil {
		for _, user := range changedOutside {
			hook(user)
		}
	}
	return nil
}

// detectNamespace returns the Kubernetes namespace the pod is running in.
func detectNamespace() string {
	// Try service account namespace file first
	data, err := os.ReadFile("/var/run/secrets/kubernetes.io/serviceaccount/namespace")
	if err == nil && len(data) > 0 {
		return strings.TrimSpace(string(data))
	}

	// Fall back to env var
	if ns := os.Getenv("SHARKO_NAMESPACE"); ns != "" {
		return ns
	}

	return "sharko"
}

func getEnvDefault(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

// MaybeLogBootstrapCredential displays the auto-generated bootstrap admin
// credential ONCE on stdout at first start, and mirrors it to the
// `sharko-initial-admin-secret` Kubernetes Secret for later retrieval.
//
// It runs only when all of the following hold:
//
//   - The store is running in K8s mode.
//   - The bootstrap admin password was NOT supplied by the operator
//     (the SHARKO_BOOTSTRAP_ADMIN_PASSWORD env var is empty).
//   - The Sharko Secret carries an `admin.initialPassword` key, which the
//     Helm chart writes only on first install when no operator-supplied
//     password is configured.
//
// The credential is INTENTIONALLY OMITTED from structured (slog) output to
// prevent exfiltration via log scrapers. The banner is written to os.Stdout
// via fmt.Fprintln, OUT of the structured-log shape, so a human watching
// `kubectl logs` at first start still sees it. A separate audit event
// ("bootstrap admin generated", username only) IS emitted via slog so log
// scrapers can grep for the event timestamp without the password.
//
// Operators who miss the stdout window retrieve the credential from the
// dedicated `sharko-initial-admin-secret` Secret (mirrors ArgoCD's
// `argocd-initial-admin-secret` pattern):
//
//	kubectl -n <namespace> get secret sharko-initial-admin-secret \
//	    -o jsonpath='{.data.password}' | base64 -d
//
// After display, the `admin.initialPassword` key is removed from the source
// Secret so subsequent restarts do not re-emit the credential.
//
// SECURITY: this function MUST NOT emit anything (banner or audit event)
// when the operator supplied a password (env var path). Operator-supplied
// passwords are never logged anywhere — see SeedBootstrapAdminFromEnv.
// This invariant is exercised by
// TestMaybeLogBootstrapCredential_OperatorSuppliedNotLogged. The defense-
// in-depth invariant that the password never appears in structured slog
// output is exercised by
// TestMaybeLogBootstrapCredential_PasswordNotInStructuredLog.
func (s *Store) MaybeLogBootstrapCredential() {
	if s.mode != ModeK8s || s.clientset == nil {
		return
	}
	// CRITICAL: never log when operator supplied a password.
	if os.Getenv(EnvBootstrapAdminPassword) != "" {
		return
	}

	ctx := context.Background()
	secret, err := s.clientset.CoreV1().Secrets(s.namespace).Get(ctx, s.secretName, metav1.GetOptions{})
	if err != nil {
		slog.Debug("bootstrap credential check skipped: cannot read secret", "error", err)
		return
	}

	pwBytes, ok := secret.Data["admin.initialPassword"]
	if !ok || len(pwBytes) == 0 {
		return
	}
	password := string(pwBytes)

	// Banner goes to stdout, NOT through slog. Operators watching
	// `kubectl logs` at first start see the credential here; log scrapers
	// (which key off structured slog lines) do not. The audit event below
	// records that the bootstrap fired, without leaking the value.
	fmt.Fprintln(os.Stdout, "=== BOOTSTRAP ADMIN CREDENTIAL ===")
	fmt.Fprintln(os.Stdout, "username: admin")
	fmt.Fprintln(os.Stdout, "password:", password)
	fmt.Fprintln(os.Stdout, "This is the only time this credential will be shown. Store it securely.")
	for _, line := range firstPasswordWhereLines(s.namespace, writeInitialAdminSecretEnabled()) {
		fmt.Fprintln(os.Stdout, line)
	}
	fmt.Fprintln(os.Stdout, "=== END BOOTSTRAP ADMIN CREDENTIAL ===")

	// Audit event: username only. NEVER include the password attr here —
	// the V2-2.4 RedactHandler wrapper would catch it, but defense-in-depth
	// requires the credential never enter the structured-log shape at all.
	slog.Info("bootstrap admin generated", "username", "admin")

	// Also write a dedicated `sharko-initial-admin-secret` for operator
	// retrieval (mirrors ArgoCD's argocd-initial-admin-secret pattern).
	// The log path remains the source of truth — the dedicated secret
	// is convenience for operators who missed the log window.
	//
	// Skipped when SHARKO_WRITE_INITIAL_ADMIN_SECRET=false (Helm
	// `bootstrapAdmin.writeInitialSecret: false`). NEVER written on the
	// operator-supplied path (we already returned earlier in that case).
	if writeInitialAdminSecretEnabled() {
		if err := s.writeInitialAdminSecret(ctx, password); err != nil {
			// Non-fatal: log path already emitted the credential. Operators
			// without secret-create RBAC fall back to log scraping.
			slog.Warn("could not write sharko-initial-admin-secret; fall back to logs",
				"name", InitialAdminSecretName,
				"namespace", s.namespace,
				"error", err)
		}
	} else {
		slog.Info("skipping sharko-initial-admin-secret write per SHARKO_WRITE_INITIAL_ADMIN_SECRET=false")
	}

	// The password was printed and saved where others can read it, so the
	// admin must pick their own at the first login (leftover LO-24). The
	// mark goes into the same write that takes the first password out.
	s.mu.Lock()
	s.setMustChangeLocked("admin", true)
	s.mu.Unlock()

	// Take the first password out and save the mark, in one write, so the
	// credential is not printed on every restart. The Secret is read fresh
	// and the write retries on a conflict (another writer moved the Secret
	// on), the way UpdatePassword does: a single try lost the mark to a
	// conflict, and the first login then read the Secret back without it
	// (AUTH-7). If the write still fails, the first password stays in the
	// Secret, reload counts it as the mark, and the next restart prints it
	// and tries again.
	secrets := s.clientset.CoreV1().Secrets(s.namespace)
	updateErr := retry.RetryOnConflict(retry.DefaultRetry, func() error {
		fresh, err := secrets.Get(ctx, s.secretName, metav1.GetOptions{})
		if err != nil {
			return err
		}
		if fresh.Data == nil {
			fresh.Data = make(map[string][]byte)
		}
		delete(fresh.Data, "admin.initialPassword")
		fresh.Data[MustChangePasswordKey("admin")] = []byte("true")
		_, err = secrets.Update(ctx, fresh, metav1.UpdateOptions{})
		return err
	})
	if updateErr != nil {
		slog.Warn("failed to remove admin.initialPassword from secret after bootstrap log", "error", updateErr)
	}
}

// firstPasswordWhereLines are the start-up block lines that say what happens
// to the first admin password. Sharko asks for a new one at the first login,
// and deletes sharko-initial-admin-secret after the change (LO-24), so that
// Secret holds the password only until then. secretKept is false when the
// install turned the Secret off (bootstrapAdmin.writeInitialSecret: false).
func firstPasswordWhereLines(namespace string, secretKept bool) []string {
	lines := []string{"Sharko asks for a new password at the first login."}
	if secretKept {
		lines = append(lines, "Until then, the password is also in the Secret "+InitialAdminSecretName+": kubectl -n "+namespace+" get secret "+InitialAdminSecretName+" -o jsonpath='{.data.password}' | base64 -d")
	}
	return lines
}

// writeInitialAdminSecretEnabled reads SHARKO_WRITE_INITIAL_ADMIN_SECRET and
// returns whether the dedicated initial-admin-secret should be written.
// Default (env unset or empty) is TRUE — the secret IS written, mirroring
// ArgoCD's behavior. Only an explicit "false" value opts out.
func writeInitialAdminSecretEnabled() bool {
	v := strings.ToLower(strings.TrimSpace(os.Getenv(EnvWriteInitialAdminSecret)))
	if v == "false" || v == "0" || v == "no" {
		return false
	}
	return true
}

// writeInitialAdminSecret creates (or updates idempotently) the
// `sharko-initial-admin-secret` Secret in the release namespace, carrying the
// admin username and the auto-generated plaintext password. Used by the
// bootstrap-credential flow to give operators a kubectl-friendly retrieval
// path equivalent to ArgoCD's `argocd-initial-admin-secret`.
//
// SECURITY: this function is ONLY called from MaybeLogBootstrapCredential's
// auto-generated path, AFTER the early-return for the operator-supplied case.
// Operator-supplied passwords MUST NEVER reach this function. The
// `secrets["admin.initialPassword"]` key — present only on auto-gen — is the
// signal we use.
//
// The created Secret carries:
//
//	metadata.labels:
//	  app.kubernetes.io/managed-by: sharko
//	  app.kubernetes.io/component:  bootstrap
//	metadata.annotations:
//	  sharko.dev/initial-secret: "rotated-on-reset-admin"
//	data:
//	  username: <base64('admin')>
//	  password: <base64(plaintext)>
//
// The annotation value "rotated-on-reset-admin" says that each `sharko
// reset-admin` writes this Secret again with the new password. The Secret
// lasts only until the admin picks their own password: then Sharko deletes
// it (DeleteGeneratedInitialAdminSecretFor), because the password in it no
// longer works (LO-24). Nobody has to delete it by hand.
func (s *Store) writeInitialAdminSecret(ctx context.Context, password string) error {
	secret := &corev1Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      InitialAdminSecretName,
			Namespace: s.namespace,
			Labels: map[string]string{
				"app.kubernetes.io/managed-by": "sharko",
				"app.kubernetes.io/component":  "bootstrap",
			},
			Annotations: map[string]string{
				"sharko.dev/initial-secret": "rotated-on-reset-admin",
			},
		},
		Type: corev1SecretTypeOpaque,
		Data: map[string][]byte{
			"username": []byte("admin"),
			"password": []byte(password),
		},
	}

	// Idempotent: try create, fall back to update on AlreadyExists.
	if _, err := s.clientset.CoreV1().Secrets(s.namespace).Create(ctx, secret, metav1.CreateOptions{}); err != nil {
		if !apierrorsIsAlreadyExists(err) {
			return fmt.Errorf("create %s/%s: %w", s.namespace, InitialAdminSecretName, err)
		}
		// AlreadyExists — update to refresh password (e.g. after re-bootstrap).
		existing, getErr := s.clientset.CoreV1().Secrets(s.namespace).Get(ctx, InitialAdminSecretName, metav1.GetOptions{})
		if getErr != nil {
			return fmt.Errorf("get existing %s/%s for update: %w", s.namespace, InitialAdminSecretName, getErr)
		}
		if existing.Data == nil {
			existing.Data = make(map[string][]byte)
		}
		existing.Data["username"] = []byte("admin")
		existing.Data["password"] = []byte(password)
		if existing.Labels == nil {
			existing.Labels = make(map[string]string)
		}
		existing.Labels["app.kubernetes.io/managed-by"] = "sharko"
		existing.Labels["app.kubernetes.io/component"] = "bootstrap"
		if existing.Annotations == nil {
			existing.Annotations = make(map[string]string)
		}
		existing.Annotations["sharko.dev/initial-secret"] = "rotated-on-reset-admin"
		// Pre-rename secrets carry the old sharko.io key — drop it while we
		// are updating anyway so exactly one marker remains (V2-cleanup-59).
		delete(existing.Annotations, "sharko.io/initial-secret")
		if _, err := s.clientset.CoreV1().Secrets(s.namespace).Update(ctx, existing, metav1.UpdateOptions{}); err != nil {
			return fmt.Errorf("update %s/%s: %w", s.namespace, InitialAdminSecretName, err)
		}
	}

	slog.Info("wrote sharko-initial-admin-secret for operator retrieval",
		"name", InitialAdminSecretName,
		"namespace", s.namespace,
		"hint", "kubectl get secret "+InitialAdminSecretName+" -n "+s.namespace+" -o jsonpath='{.data.password}' | base64 -d")
	return nil
}

// DeleteInitialAdminSecret removes the `sharko-initial-admin-secret` if it
// exists, whatever it holds. The server does not call it: after a password
// change it calls DeleteGeneratedInitialAdminSecretFor, which deletes only a
// Secret Sharko made. `sharko reset-admin` has its own copy in cmd/sharko.
//
// Idempotent: returns nil if the secret does not exist (no error to log,
// no error to return). If the secret exists but deletion fails for an
// unexpected reason (RBAC, transient API error), returns the wrapped
// error so the caller can decide whether to surface it.
func (s *Store) DeleteInitialAdminSecret(ctx context.Context) error {
	if s.mode != ModeK8s || s.clientset == nil {
		return nil
	}
	err := s.clientset.CoreV1().Secrets(s.namespace).Delete(ctx, InitialAdminSecretName, metav1.DeleteOptions{})
	if err == nil {
		slog.Info("deleted sharko-initial-admin-secret after password rotation",
			"name", InitialAdminSecretName,
			"namespace", s.namespace)
		return nil
	}
	if apierrorsIsNotFound(err) {
		// Idempotent — no-op when the secret was never written or has
		// already been deleted by the operator.
		return nil
	}
	return fmt.Errorf("delete %s/%s: %w", s.namespace, InitialAdminSecretName, err)
}

// isSharkoMadeInitialAdminSecret reports whether secret is the
// sharko-initial-admin-secret that Sharko itself wrote: the generated first
// password, or the one `sharko reset-admin` wrote. Both writers put the same
// two labels on it (writeInitialAdminSecret here, writeInitialAdminSecretCLI
// in cmd/sharko). A Secret with this name that someone made by hand, for
// example to point bootstrapAdmin.existingSecret at it, does not carry them.
func isSharkoMadeInitialAdminSecret(secret *corev1Secret) bool {
	if secret == nil || secret.Name != InitialAdminSecretName {
		return false
	}
	return secret.Labels["app.kubernetes.io/managed-by"] == "sharko" &&
		secret.Labels["app.kubernetes.io/component"] == "bootstrap"
}

// IsSharkoMadeInitialAdminSecret is isSharkoMadeInitialAdminSecret for
// `sharko reset-admin` in cmd/sharko, so the server and the command tell
// Sharko's own Secret from a hand-made one the same way.
func IsSharkoMadeInitialAdminSecret(secret *corev1.Secret) bool {
	return isSharkoMadeInitialAdminSecret(secret)
}

// DeleteGeneratedInitialAdminSecretFor removes sharko-initial-admin-secret
// once username has picked their own password (leftover LO-24). The password
// in it no longer works, so keeping it only confuses: someone reads it, and
// it is refused.
//
// It deletes only the Secret Sharko made, and only when that Secret is the
// one for username. It leaves the Secret alone, and answers (false, nil), when:
//   - Sharko is not running in Kubernetes;
//   - there is no such Secret;
//   - the Secret does not carry Sharko's labels (someone else made it);
//   - the Secret holds the password of another user;
//   - the installer chose the admin password (SHARKO_BOOTSTRAP_ADMIN_PASSWORD
//     is set) and the Secret holds that same password: Sharko puts it back on
//     every start, so it still works, and the install may read it from this
//     very Secret (bootstrapAdmin.existingSecret).
//
// When the installer chose the password, the server never writes this
// Secret, but `sharko reset-admin` does, with Sharko's labels. Once the admin
// picks their own password after such a reset, the reset password in it no
// longer works, so it goes too (AUTH-8).
//
// The delete names the exact Secret it read (its UID and version), so a
// Secret that was replaced in between is not the one deleted.
//
// It answers (true, nil) when it deleted the Secret, and an error when the
// read or the delete failed. The caller logs that error and goes on: the
// password change has already happened.
func (s *Store) DeleteGeneratedInitialAdminSecretFor(ctx context.Context, username string) (bool, error) {
	if s.mode != ModeK8s || s.clientset == nil {
		return false, nil
	}
	secrets := s.clientset.CoreV1().Secrets(s.namespace)
	secret, err := secrets.Get(ctx, InitialAdminSecretName, metav1.GetOptions{})
	if err != nil {
		if apierrorsIsNotFound(err) {
			return false, nil
		}
		return false, fmt.Errorf("read %s/%s: %w", s.namespace, InitialAdminSecretName, err)
	}
	if !isSharkoMadeInitialAdminSecret(secret) {
		return false, nil
	}
	if string(secret.Data["username"]) != username {
		return false, nil
	}
	if envPassword := os.Getenv(EnvBootstrapAdminPassword); envPassword != "" &&
		subtle.ConstantTimeCompare(secret.Data["password"], []byte(envPassword)) == 1 {
		return false, nil
	}
	uid := secret.UID
	version := secret.ResourceVersion
	opts := metav1.DeleteOptions{Preconditions: &metav1.Preconditions{UID: &uid, ResourceVersion: &version}}
	if err := secrets.Delete(ctx, InitialAdminSecretName, opts); err != nil {
		if apierrorsIsNotFound(err) {
			return false, nil
		}
		return false, fmt.Errorf("delete %s/%s: %w", s.namespace, InitialAdminSecretName, err)
	}
	return true, nil
}

// SeedBootstrapAdminFromEnv consumes the SHARKO_BOOTSTRAP_ADMIN_PASSWORD
// env var and writes its bcrypt hash into the Sharko Secret as
// `admin.password`. This is the operator-supplied credential path, used
// when the Helm value `bootstrapAdmin.password` is set or when
// `bootstrapAdmin.existingSecret.name` is wired into the deployment as an
// env var via `valueFrom.secretKeyRef`.
//
// On every startup the env var is authoritative — Sharko overwrites
// admin.password with the bcrypt hash of the env value. Operators rotate
// the password by updating the source (Helm value or existing Secret) and
// restarting the pod.
//
// Also clears any stale `admin.initialPassword` key so that
// MaybeLogBootstrapCredential never emits a stale credential.
//
// SECURITY: the plaintext env value is NEVER logged. The function emits a
// single info log noting that an operator-supplied password was applied,
// without the value. This invariant is exercised by
// TestSeedBootstrapAdminFromEnv_DoesNotLogPassword.
func (s *Store) SeedBootstrapAdminFromEnv() error {
	password := os.Getenv(EnvBootstrapAdminPassword)
	if password == "" {
		return nil
	}
	if s.mode != ModeK8s || s.clientset == nil {
		// Local-mode operator-supplied passwords flow through SHARKO_AUTH_*.
		return nil
	}

	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return fmt.Errorf("hash bootstrap admin password: %w", err)
	}

	ctx := context.Background()
	secret, err := s.clientset.CoreV1().Secrets(s.namespace).Get(ctx, s.secretName, metav1.GetOptions{})
	if err != nil {
		return fmt.Errorf("read sharko secret %s/%s: %w", s.namespace, s.secretName, err)
	}
	if secret.Data == nil {
		secret.Data = make(map[string][]byte)
	}
	s.noteOwnHash("admin", string(hash))
	secret.Data["admin.password"] = hash
	// Clear any stale initial-password marker so MaybeLogBootstrapCredential
	// does not log a value that has been superseded by the operator.
	delete(secret.Data, "admin.initialPassword")
	// The operator picked this password, and it is put back on every start,
	// so a change the admin made would not last. No "must pick a new
	// password" mark on this path (leftover LO-24).
	delete(secret.Data, MustChangePasswordKey("admin"))

	if _, err := s.clientset.CoreV1().Secrets(s.namespace).Update(ctx, secret, metav1.UpdateOptions{}); err != nil {
		return fmt.Errorf("update sharko secret with bootstrap password: %w", err)
	}

	// Refresh in-memory state so authentication works without waiting for
	// the next reload tick.
	s.mu.Lock()
	if _, ok := s.users["admin"]; !ok {
		s.users["admin"] = &UserAccount{Username: "admin", Enabled: true, Role: "admin"}
	}
	s.passHash["admin"] = string(hash)
	s.setMustChangeLocked("admin", false)
	s.mu.Unlock()

	// SECURITY: do NOT log the password. Only log that an operator-supplied
	// credential was applied.
	slog.Info("operator-supplied bootstrap admin password applied (not logged)")
	return nil
}

// SetClientForTest installs a fake K8s client for tests. Production code
// must use NewStore(); this exists only so unit tests can exercise the
// bootstrap-credential flows without a real in-cluster config.
func (s *Store) SetClientForTest(clientset kubernetes.Interface, namespace, secretName string) {
	s.mode = ModeK8s
	s.clientset = clientset
	s.namespace = namespace
	s.secretName = secretName
}

// AddUser creates a user with a known plaintext password directly in the
// in-memory store. This is intended for demo and test mode only — it does
// NOT persist to K8s. If the user already exists it is a no-op.
func (s *Store) AddUser(username, password, role string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if _, exists := s.users[username]; exists {
		return nil // already configured
	}

	s.users[username] = &UserAccount{Username: username, Enabled: true, Role: role}
	s.passHash[username] = password // plaintext — validated by ValidateCredentials local fallback
	return nil
}
