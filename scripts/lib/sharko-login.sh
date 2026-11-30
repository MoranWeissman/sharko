# shellcheck shell=bash
# The SHARKO_LOGIN_* results are read by the scripts that source this file.
# shellcheck disable=SC2034
#
# scripts/lib/sharko-login.sh — log in to Sharko as admin, and pick a new
# password when Sharko asks for one
#
# WHY THIS EXISTS (leftover LO-24)
#   The first admin from an install, and the admin after `sharko reset-admin`,
#   must pick a new password before Sharko does anything else for them. The
#   login answers `"must_change_password": true`, and every other call answers
#   403 `must_change_password` until the password is changed. The dev scripts
#   do what the e2e harness does (tests/e2e/harness/sharko_helm_auth.go): log
#   in, and when Sharko asks, POST /api/v1/auth/update-password with a new
#   random password. The login token goes on working after the change.
#
#   After the change Sharko deletes sharko-initial-admin-secret, because the
#   password in it no longer works. So the new password is saved in a file
#   (mode 0600) that the scripts read FIRST. For the kind dev loop that file
#   is ~/.sharko-dev-pw (override with SHARKO_DEV_PW_CACHE).
#
# WHAT IT PROVIDES
#   sharko_admin_login <base-url> <password> [<password-file>]
#       Logs in as admin. When Sharko asks for a new password, picks one,
#       changes it, and saves it in <password-file> (when given). The new
#       password is written to <password-file>.new before the change. When
#       the change gets no answer, or an error answer that is not a refusal,
#       that file stays, and the next login tries it when the password it
#       was given is refused (leftover BLIND-4).
#       On success: returns 0 and sets
#         SHARKO_LOGIN_TOKEN     the bearer token
#         SHARKO_LOGIN_PASSWORD  the password that works now
#         SHARKO_LOGIN_CHANGED   1 when this call picked a new password, else 0
#       On failure: returns 1, says why on stderr, and sets
#         SHARKO_LOGIN_RESPONSE  the first 200 characters of Sharko's answer
#         SHARKO_LOGIN_STATUS    the HTTP status of the login call (401 means
#                                the password is wrong; 000 means no answer)
#   sharko_new_password
#       Prints a new random password (32 hex characters).
#   sharko_save_password <file> <password>
#       Writes the password to the file with mode 0600.
#   sharko_password_from_log
#       Reads Sharko's pod log on stdin and prints the first admin password
#       from the start-up block, or nothing when the log does not have it.
#   sharko_curl <token> <curl arguments...>
#       Runs curl with "Authorization: Bearer <token>", read by curl from a
#       pipe, so the token is not on curl's command line.
#
# Passwords and tokens never go on a command line here: passwords travel in
# environment variables to python3 and on stdin to curl, and the token goes
# to curl through a pipe (-H @/dev/fd/N), so `ps` does not show them
# (leftover PRE-BL-2).
#
# SOURCING MODEL
#   . "${SCRIPT_DIR}/lib/sharko-login.sh"
#   Functions only, nothing runs on source, safe to source more than once and
#   safe to source into an interactive shell (no set -e, no traps). Needs curl
#   and python3 at call time.

# ---- double-source guard ----
[ -n "${_SHARKO_LOGIN_LIB_LOADED:-}" ] && return 0
_SHARKO_LOGIN_LIB_LOADED=1

# sharko_new_password: print a new random password. 32 hex characters is well
# over Sharko's 12-character minimum and has no character a shell or JSON
# could trip on.
sharko_new_password() {
    python3 -c 'import secrets; print(secrets.token_hex(16))'
}

# sharko_save_password <file> <password>: write the password to the file with
# mode 0600. The umask makes a new file private from the first byte; chmod
# fixes an older file that was made with looser rights.
sharko_save_password() {
    local file="$1"
    local pw="$2"
    if [ -z "$file" ] || [ -z "$pw" ]; then
        return 1
    fi
    if ! (umask 077 && printf '%s' "$pw" > "$file") 2>/dev/null; then
        return 1
    fi
    chmod 600 "$file" 2>/dev/null || true
    return 0
}

# sharko_password_from_log: read Sharko's pod log on stdin and print the first
# admin password. Sharko prints it once, on its own lines, outside the
# structured log, in one of two blocks:
#     === BOOTSTRAP ADMIN CREDENTIAL ===             (the chart made the password)
#     === INITIAL ADMIN CREDENTIAL (GENERATED) ===   (no users were set up)
#     username: admin
#     password: <the password>
# The structured log lines carry only the user name. Older builds put the
# password in the "bootstrap admin generated" line ("password":"..." or
# password=...), so those forms are still read. Prints nothing when the log has
# no password (for example after a restart, when Sharko does not print it again).
sharko_password_from_log() {
    awk '
        /=== END (BOOTSTRAP|INITIAL) ADMIN CREDENTIAL/ { inblock = 0; next }
        /=== (BOOTSTRAP|INITIAL) ADMIN CREDENTIAL/ { inblock = 1; next }
        inblock && /^password: / { s = $0; sub(/^password: /, "", s); if (s != "") { print s; exit } }
        /bootstrap admin generated/ && /"password":"/ { s = $0; sub(/.*"password":"/, "", s); sub(/".*/, "", s); if (s != "") { print s; exit } }
        /bootstrap admin generated/ && /password=/ { s = $0; sub(/.*password=/, "", s); sub(/ .*/, "", s); if (s != "") { print s; exit } }
    '
}

# sharko_curl <token> <curl arguments...>: run curl with the bearer token in
# the Authorization header. curl reads the header from a pipe
# (-H @/dev/fd/N), so the token is never on curl's command line, where `ps`
# shows it. printf is built into the shell, so it does not show either.
# With no token, curl runs without the header.
sharko_curl() {
    local token="$1"
    shift
    if [ -z "$token" ]; then
        curl "$@"
        return
    fi
    curl -H @<(printf 'Authorization: Bearer %s\n' "$token") "$@"
}

# _sharko_login_post <url> <body> [<token>]: POST a JSON body read from stdin
# by curl. Prints the answer, then a last line holding only the HTTP status.
_sharko_login_post() {
    local url="$1"
    local body="$2"
    local token="${3:-}"
    local -a args=(-sS --max-time 10 -X POST -H "Content-Type: application/json"
        --data-binary @- -w '\n%{http_code}')
    local out
    out=$(printf '%s' "$body" | sharko_curl "$token" "${args[@]}" "$url" 2>/dev/null || true)
    # curl that could not connect still writes "000"; curl that is missing
    # writes nothing.
    case "$out" in
        *$'\n'*) printf '%s' "$out" ;;
        *) printf '%s\n000' "$out" ;;
    esac
}

# _sharko_login_try <base-url> <password>: one login call. Sets _sl_code,
# _sl_answer, _sl_token and _sl_must, which sharko_admin_login keeps local.
# Returns 1 only when the request could not be built.
_sharko_login_try() {
    local body parsed
    _sl_code=""
    _sl_answer=""
    _sl_token=""
    _sl_must=""
    body=$(SHARKO_LOGIN_PW="$2" python3 -c 'import json, os
print(json.dumps({"username": "admin", "password": os.environ["SHARKO_LOGIN_PW"]}))') || return 1
    _sl_answer=$(_sharko_login_post "$1/api/v1/auth/login" "$body")
    _sl_code="${_sl_answer##*$'\n'}"
    _sl_answer="${_sl_answer%$'\n'*}"
    parsed=$(printf '%s' "$_sl_answer" | python3 -c 'import json, sys
try:
    d = json.load(sys.stdin)
except Exception:
    sys.exit(0)
if isinstance(d, dict):
    print(d.get("token") or "")
    print("true" if d.get("must_change_password") is True else "false")' 2>/dev/null || true)
    _sl_token=$(printf '%s\n' "$parsed" | sed -n 1p)
    _sl_must=$(printf '%s\n' "$parsed" | sed -n 2p)
    return 0
}

sharko_admin_login() {
    local base="${1%/}"
    local pw="$2"
    local pw_file="${3:-}"
    local _sl_code _sl_answer _sl_token _sl_must

    SHARKO_LOGIN_TOKEN=""
    SHARKO_LOGIN_PASSWORD=""
    SHARKO_LOGIN_CHANGED=0
    SHARKO_LOGIN_RESPONSE=""
    SHARKO_LOGIN_STATUS=""

    if [ -z "$pw" ]; then
        echo "no admin password to log in with" >&2
        return 1
    fi

    # ---- 1. log in ----
    if ! _sharko_login_try "$base" "$pw"; then
        echo "could not build the login request (is python3 installed?)" >&2
        return 1
    fi

    # A change in an earlier run that got no answer may have gone through
    # (see step 2). Then the password that works is the one kept in
    # <file>.new: try it once.
    if [ "$_sl_code" = "401" ] && [ -n "$pw_file" ] && [ -s "${pw_file}.new" ]; then
        local kept first_code="$_sl_code" first_answer="$_sl_answer"
        kept=$(cat "${pw_file}.new" 2>/dev/null || true)
        if [ -n "$kept" ] && [ "$kept" != "$pw" ] && _sharko_login_try "$base" "$kept"; then
            if [ "$_sl_code" = "200" ] && [ -n "$_sl_token" ]; then
                pw="$kept"
                if mv -f "${pw_file}.new" "$pw_file" 2>/dev/null; then
                    echo "the new admin password kept in ${pw_file}.new works, so it is now in ${pw_file}" >&2
                else
                    echo "the new admin password kept in ${pw_file}.new works, but it could not be moved into ${pw_file}" >&2
                fi
            else
                # Refused too: it is not the password, so it is not kept.
                [ "$_sl_code" = "401" ] && rm -f "${pw_file}.new"
                _sl_code="$first_code"
                _sl_answer="$first_answer"
                _sl_token=""
            fi
        fi
    fi

    local answer="$_sl_answer" code="$_sl_code" token="$_sl_token" must="$_sl_must" body
    SHARKO_LOGIN_STATUS="$code"

    if [ "$code" != "200" ] || [ -z "$token" ]; then
        SHARKO_LOGIN_RESPONSE=$(printf '%s' "$answer" | head -c 200)
        echo "login failed (HTTP ${code}, no token in the answer)" >&2
        return 1
    fi

    if [ "$must" != "true" ]; then
        SHARKO_LOGIN_TOKEN="$token"
        SHARKO_LOGIN_PASSWORD="$pw"
        return 0
    fi

    # ---- 2. Sharko asks for a new password: pick one, the way an admin
    # ---- does at the first login ----
    local new_pw pending=""
    new_pw=$(sharko_new_password) || new_pw=""
    if [ -z "$new_pw" ]; then
        echo "Sharko asks for a new admin password, but making a random one failed (is python3 installed?)" >&2
        return 1
    fi
    # Keep the new password on disk BEFORE Sharko takes it. If this run is
    # cut off after Sharko said yes, the password is still in <file>.new.
    if [ -n "$pw_file" ]; then
        pending="${pw_file}.new"
        if ! sharko_save_password "$pending" "$new_pw"; then
            echo "Sharko asks for a new admin password, but ${pending} could not be written, so the password was not changed" >&2
            return 1
        fi
    fi

    body=$(SHARKO_LOGIN_PW="$pw" SHARKO_LOGIN_NEW_PW="$new_pw" python3 -c 'import json, os
print(json.dumps({"current_password": os.environ["SHARKO_LOGIN_PW"], "new_password": os.environ["SHARKO_LOGIN_NEW_PW"]}))') || {
        [ -n "$pending" ] && rm -f "$pending"
        echo "could not build the change-password request" >&2
        return 1
    }
    answer=$(_sharko_login_post "${base}/api/v1/auth/update-password" "$body" "$token")
    code="${answer##*$'\n'}"
    answer="${answer%$'\n'*}"
    case "$code" in
        200) ;;
        4??)
            # Sharko said no, so the new password is not in use.
            [ -n "$pending" ] && rm -f "$pending"
            SHARKO_LOGIN_RESPONSE=$(printf '%s' "$answer" | head -c 200)
            echo "Sharko asks for a new admin password, and the change was refused (HTTP ${code})" >&2
            return 1
            ;;
        *)
            # No answer (000), or an error on the way back: Sharko may have
            # taken the new password. It stays in <file>.new, and the next
            # login tries it when the old one is refused (leftover BLIND-4).
            SHARKO_LOGIN_RESPONSE=$(printf '%s' "$answer" | head -c 200)
            if [ -n "$pending" ]; then
                echo "Sharko asks for a new admin password, but it is not known whether the change worked (HTTP ${code}). The new password is kept in ${pending}, and the next login tries it." >&2
            else
                echo "Sharko asks for a new admin password, but it is not known whether the change worked (HTTP ${code})" >&2
            fi
            return 1
            ;;
    esac

    if [ -n "$pending" ]; then
        if ! mv -f "$pending" "$pw_file" 2>/dev/null; then
            echo "the admin password was changed, but it could not be moved into ${pw_file}; it is in ${pending}" >&2
        fi
        echo "first login: Sharko asked for a new admin password, so this script picked one and saved it in ${pw_file}" >&2
    else
        echo "first login: Sharko asked for a new admin password, so this script picked one" >&2
    fi

    SHARKO_LOGIN_TOKEN="$token"
    SHARKO_LOGIN_PASSWORD="$new_pw"
    SHARKO_LOGIN_CHANGED=1
    return 0
}
