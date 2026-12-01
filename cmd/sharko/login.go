package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"strings"
	"syscall"

	"github.com/spf13/cobra"
	"golang.org/x/term"

	"github.com/MoranWeissman/sharko/internal/credsafe"
)

func init() {
	// --server lives on rootCmd as a persistent flag and is inherited here;
	// we only define the login-specific flags below.
	loginCmd.Flags().String("username", "", "Username (skips interactive prompt)")
	loginCmd.Flags().String("password", "", "Password (skips interactive prompt, use with --username)")
	rootCmd.AddCommand(loginCmd)
}

var loginCmd = &cobra.Command{
	Use:   "login",
	Short: "Authenticate with a Sharko server",
	RunE: func(cmd *cobra.Command, args []string) error {
		// `sharko login` must specify --server; there is no saved config to
		// fall back to (this command is what creates it). The check lives
		// here rather than via cobra.MarkPersistentFlagRequired on rootCmd
		// to avoid forcing --server on commands that have a saved-config
		// fallback (list-clusters, status, version, etc.).
		//
		// Refuse an unusable address before anything else happens (BF10):
		// before the password prompt, before the dial, and before it can
		// be saved. `sharko login` is where a server address enters the
		// config file in the first place, so this is the cheapest possible
		// moment to stop one that carries a credential.
		resolved, err := effectiveServer("")
		if err != nil {
			return err
		}
		server := strings.TrimRight(resolved, "/")
		if server == "" {
			return fmt.Errorf("required flag(s) \"server\" not set")
		}

		flagUsername, _ := cmd.Flags().GetString("username")
		flagPassword, _ := cmd.Flags().GetString("password")

		var username, password string

		switch {
		case flagUsername != "" && flagPassword != "":
			// Both provided — fully non-interactive
			username = flagUsername
			password = flagPassword
		case flagUsername != "":
			// Username provided — only prompt for password
			username = flagUsername
			pw, err := readPasswordSafe("Password: ")
			if err != nil {
				return fmt.Errorf("failed to read password: %w", err)
			}
			password = pw
		default:
			// Neither provided — prompt for both (original behavior).
			// Build ONE bufio.Reader against os.Stdin and thread it through
			// both the username read AND the (non-terminal) password read.
			// For piped logins like `printf "user\npass\n" | sharko login`,
			// the first ReadString may pull more than one line into the
			// buffer; constructing a fresh reader for the password call
			// would discard the buffered tail and fail (review L8).
			fmt.Print("Username: ")
			reader := bufio.NewReader(os.Stdin)
			line, err := reader.ReadString('\n')
			if err != nil {
				return fmt.Errorf("failed to read username: %w", err)
			}
			username = strings.TrimSpace(line)

			pw, err := readPasswordSafeWithReader(reader, "Password: ")
			if err != nil {
				return fmt.Errorf("failed to read password: %w", err)
			}
			password = pw
		}

		// POST directly to the server — no config saved yet.
		payload, err := json.Marshal(map[string]string{
			"username": username,
			"password": password,
		})
		if err != nil {
			return fmt.Errorf("cannot marshal login request: %w", err)
		}

		insecure, _ := rootCmd.PersistentFlags().GetBool("insecure")
		httpClient := buildHTTPClient(insecure)
		resp, err := httpClient.Post(server+"/api/v1/auth/login", "application/json", bytes.NewReader(payload))
		if err != nil {
			return formatConnectionError(server, err)
		}
		defer resp.Body.Close()

		respBody, err := io.ReadAll(resp.Body)
		if err != nil {
			return fmt.Errorf("failed to read response: %w", err)
		}

		if resp.StatusCode != 200 {
			var errResp map[string]string
			_ = json.Unmarshal(respBody, &errResp)
			msg := errResp["error"]
			if msg == "" {
				msg = string(respBody)
			}
			return fmt.Errorf("login failed (HTTP %d): %s", resp.StatusCode, msg)
		}

		// A struct, not a map of strings: the answer also carries
		// must_change_password, which is true or false (leftover LO-24).
		var loginResp struct {
			Token              string `json:"token"`
			MustChangePassword bool   `json:"must_change_password"`
		}
		if err := json.Unmarshal(respBody, &loginResp); err != nil {
			return fmt.Errorf("invalid login response: %w", err)
		}

		token := loginResp.Token
		if token == "" {
			return fmt.Errorf("login response missing token")
		}

		// Only save config AFTER successful auth.
		cfg := &SharkoConfig{
			Server: server,
			Token:  token,
		}
		if err := saveConfig(cfg); err != nil {
			return fmt.Errorf("failed to save config: %w", err)
		}

		fmt.Printf("Logged in as %s. Token saved to %s\n", username, configPath())
		if loginResp.MustChangePassword {
			fmt.Println(loginMustChangeLine)
		}
		return nil
	},
}

// loginMustChangeLine is printed after a login whose user must pick a new
// password first. Until then Sharko refuses every other call.
const loginMustChangeLine = "You must pick a new password before Sharko does anything else for you. Run: sharko user passwd"

// terminalIO abstracts the subset of golang.org/x/term that
// readPasswordSafeWith depends on. The interface exists so tests can inject a
// recording double — without it, the GetState/Restore/ReadPassword sequence
// can only be exercised against a real PTY, which CI and unit tests don't
// have. Production callers go through readPasswordSafe which passes
// realTerminalIO{}.
type terminalIO interface {
	GetState(fd int) (*term.State, error)
	Restore(fd int, state *term.State) error
	ReadPassword(fd int) ([]byte, error)
	IsTerminal(fd int) bool
}

// realTerminalIO is the production impl: a thin pass-through to
// golang.org/x/term. It carries no state — every call delegates to the
// package-level term.* function with the same signature.
type realTerminalIO struct{}

func (realTerminalIO) GetState(fd int) (*term.State, error)    { return term.GetState(fd) }
func (realTerminalIO) Restore(fd int, state *term.State) error { return term.Restore(fd, state) }
func (realTerminalIO) ReadPassword(fd int) ([]byte, error)     { return term.ReadPassword(fd) }
func (realTerminalIO) IsTerminal(fd int) bool                  { return term.IsTerminal(fd) }

// readPasswordSafe is the production entry point — wraps
// readPasswordSafeWith with the real golang.org/x/term implementation.
//
// Use readPasswordSafeWithReader instead when you have already created a
// bufio.Reader against os.Stdin upstream (e.g. to read a username) — sharing
// the reader prevents losing buffered bytes for piped logins where the
// username and password arrive in a single read of stdin (review L8).
func readPasswordSafe(prompt string) (string, error) {
	return readPasswordSafeWith(realTerminalIO{}, prompt)
}

// readPasswordSafeWithReader is the variant that accepts an upstream
// bufio.Reader for the non-terminal branch. When stdin is piped (e.g.
// `printf "user\npass\n" | sharko login`) the username path can buffer
// bytes past the first newline; constructing a fresh bufio.Reader for the
// password read would discard them. By threading the same reader through
// both reads we keep the buffered tail intact.
//
// reader may be nil; in that case we behave exactly like readPasswordSafe.
func readPasswordSafeWithReader(reader *bufio.Reader, prompt string) (string, error) {
	return readPasswordSafeWithAndReader(realTerminalIO{}, reader, prompt)
}

// readPasswordSafeWith prompts the user for a password and returns the
// entered value. It explicitly snapshots and restores the terminal state
// around the read, defending against the well-known footgun where a panic,
// signal, or bug inside golang.org/x/term leaves the parent shell in raw
// mode (visible as stair-stepped output requiring `stty sane`).
//
// The double-restore is intentional: term.ReadPassword internally restores
// the saved state, but our outer defer guarantees restoration even if
// ReadPassword's defer is skipped (e.g. if the goroutine is interrupted by a
// signal that bypasses normal defer semantics, or if a future refactor
// replaces ReadPassword with a non-restoring primitive).
//
// If GetState fails this returns an error immediately rather than
// continuing — without a snapshot we have no safety net should
// ReadPassword leave the TTY in raw mode, so it's better to fail loudly
// than leave the shell broken.
func readPasswordSafeWith(tio terminalIO, prompt string) (string, error) {
	return readPasswordSafeWithAndReader(tio, nil, prompt)
}

// readPasswordSafeWithAndReader is the unified implementation behind
// readPasswordSafe / readPasswordSafeWith / readPasswordSafeWithReader.
// It accepts an optional bufio.Reader that, when non-nil, is used for the
// non-terminal branch instead of constructing a fresh one (review L8 — a
// fresh reader after an upstream username read would discard buffered
// bytes).
func readPasswordSafeWithAndReader(tio terminalIO, reader *bufio.Reader, prompt string) (string, error) {
	fd := int(syscall.Stdin)

	// If stdin is not a terminal (e.g. piped input), fall back to a plain
	// line read. This keeps non-interactive callers working without trying
	// to set a terminal mode that does not exist. When a reader is supplied
	// we re-use it so any bytes the upstream username read buffered (but
	// did not consume) remain available — without this the password line
	// from `printf "user\npass\n" | sharko login` would be silently
	// dropped on the second NewReader's first ReadString call.
	if !tio.IsTerminal(fd) {
		fmt.Print(prompt)
		r := reader
		if r == nil {
			r = bufio.NewReader(os.Stdin)
		}
		line, err := r.ReadString('\n')
		if err != nil && err != io.EOF {
			return "", err
		}
		return strings.TrimRight(line, "\r\n"), nil
	}

	// Snapshot current TTY state. If we can't snapshot, bail out — there
	// is no safety net for a subsequent ReadPassword failure (M3).
	state, stateErr := tio.GetState(fd)
	if stateErr != nil {
		return "", fmt.Errorf("cannot snapshot terminal state for password prompt: %w", stateErr)
	}
	// state may legitimately be nil on some platforms even with stateErr
	// nil (e.g. a future term backend). Only defer Restore if we actually
	// got a state to restore to.
	if state != nil {
		defer func() {
			_ = tio.Restore(fd, state)
		}()
	}

	fmt.Print(prompt)
	pwBytes, err := tio.ReadPassword(fd)
	// Always emit the trailing newline (ReadPassword swallows the user's
	// CR), even on the error path, so the next line of output is not glued
	// to the prompt.
	fmt.Println()
	if err != nil {
		return "", err
	}
	return string(pwBytes), nil
}

// formatConnectionError turns a low-level dial error into a friendly,
// actionable message that points the user at their --server flag.
//
// Categories detected:
//   - connection refused (ECONNREFUSED) — server not running on that port
//   - DNS lookup failure (*net.DNSError) — hostname does not resolve
//   - generic *net.OpError — falls back to the catch-all hint
//
// # What changed here, and why (BF10)
//
// This function used to do BOTH of the things that leaked. It printed the
// server address exactly as configured, and it wrapped the transport's own
// error with "%w" — and net/http's *url.Error prints the address it dialled,
// masking the password half of the userinfo and nothing else. So a token
// written in the username position came back out twice on the same screen.
//
// Two things fix it and neither costs the operator anything real:
//
//   - The address is shown through credsafe. By the time login dials, the
//     address has already passed the structural check, so a credential-free
//     address prints exactly as it always did. Going through credsafe anyway
//     means the display cannot become a leak if the check ever moves.
//   - The transport error is described, not quoted.
//     credsafe.PlainFailureReason never reads an error's message; it reports
//     sentinel and interface matches, all written in source. An operator still
//     learns that the dial was refused, or timed out — which is what the
//     "underlying:" line was actually being read for — without the address
//     riding along.
//
// One later change (BF12): this used to call credsafe.LogClass, whose answer
// ends with the Go type names of the error chain. That belongs in a log line,
// not in a sentence a person reads, so the plain-English form is used here and
// LogClass stays where the collector reads it.
//
// The category hints are unchanged, and they are the part that tells someone
// what to do next.
func formatConnectionError(server string, err error) error {
	if err == nil {
		return nil
	}

	shown := credsafe.SafeServerAddressPhrase(server)

	// Parse the SAFE form, never the raw one: pulling the host out of a
	// string Sharko has not vouched for would be the same leak in a
	// smaller shape.
	host := shown
	if u, parseErr := url.Parse(shown); parseErr == nil && u.Host != "" {
		host = u.Host
	}

	facts := credsafe.PlainFailureReason(err)

	if isConnectionRefused(err) {
		return fmt.Errorf(
			"cannot reach Sharko server at %s — connection refused\n"+
				"  → check that the --server URL is correct and the server is running\n"+
				"  → failure: %s",
			shown, facts)
	}

	var dnsErr *net.DNSError
	if errors.As(err, &dnsErr) {
		return fmt.Errorf(
			"cannot reach Sharko server at %s — DNS lookup failed for %s\n"+
				"  → check the --server hostname for typos\n"+
				"  → failure: %s",
			shown, host, facts)
	}

	var opErr *net.OpError
	if errors.As(err, &opErr) {
		return fmt.Errorf(
			"cannot reach Sharko server at %s — network error\n"+
				"  → check that the --server URL is reachable from this host\n"+
				"  → failure: %s",
			shown, facts)
	}

	return fmt.Errorf("login request failed (%s)", facts)
}

// isConnectionRefused reports whether err (or any wrapped error) is a TCP
// connection-refused condition. errors.Is on syscall.ECONNREFUSED works on
// Linux and macOS for the standard net.OpError → os.SyscallError chain.
func isConnectionRefused(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, syscall.ECONNREFUSED) {
		return true
	}
	// Best-effort string match for environments where the syscall errno is
	// wrapped in a non-standard way (rare, but cheaper to check than to
	// unwrap manually). Lowercased to be defensive against locale/casing
	// differences (review L4) — Windows surfaces variants like
	// "No connection could be made because the target machine actively
	// refused it." where the substring may appear in mixed case.
	return strings.Contains(strings.ToLower(err.Error()), "connection refused")
}
