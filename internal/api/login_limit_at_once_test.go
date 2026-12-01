package api

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"
)

// AUTH-1: wrong passwords sent at the same moment from one address must not
// get past the 5-a-minute login limit. The limit used to be checked first and
// counted only after the password check, so every guess that arrived while
// the first ones were still being checked saw "not at the limit yet".
//
// The stored password is a real bcrypt hash, so each check takes real time,
// the way it does in a real install.
func TestLogin_GuessesAtTheSameMomentStillStopAtFive(t *testing.T) {
	srv := newTestServer()
	hash, err := bcrypt.GenerateFromPassword([]byte("correct-horse-battery-staple"), bcrypt.DefaultCost)
	if err != nil {
		t.Fatalf("bcrypt: %v", err)
	}
	if err := srv.authStore.AddUser("alice", string(hash), "admin"); err != nil {
		t.Fatalf("AddUser: %v", err)
	}
	h := NewRouter(srv, nil)

	const guesses = 50
	start := make(chan struct{})
	codes := make([]int, guesses)
	var wg sync.WaitGroup
	for i := 0; i < guesses; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login",
				strings.NewReader(fmt.Sprintf(`{"username":"alice","password":"guess-%d"}`, i)))
			req.Header.Set("Content-Type", "application/json")
			req.RemoteAddr = "198.51.100.78:4000"
			rr := httptest.NewRecorder()
			<-start
			h.ServeHTTP(rr, req)
			codes[i] = rr.Code
		}(i)
	}
	close(start)
	wg.Wait()

	checked, refused := 0, 0
	for i, c := range codes {
		switch c {
		case http.StatusUnauthorized:
			checked++
		case http.StatusTooManyRequests:
			refused++
		default:
			t.Fatalf("guess %d: got %d, want 401 or 429", i, c)
		}
	}
	if checked != 5 || refused != guesses-5 {
		t.Fatalf("%d guesses at once: %d had their password checked and %d were refused; want exactly 5 checked and %d refused",
			guesses, checked, refused, guesses-5)
	}
}

// AUTH-1, the other half: a good login still gives its place back, so the
// fix above does not make good logins count.
func TestLogin_GoodLoginsGiveTheirPlaceBack(t *testing.T) {
	rl := newLoginRateLimiter(2, time.Minute)
	for i := 0; i < 10; i++ {
		slot, ok := rl.Reserve("198.51.100.79")
		if !ok {
			t.Fatalf("reserve %d refused; a released place must come back", i)
		}
		rl.Release("198.51.100.79", slot)
	}
	if n := rl.keyCount(); n != 0 {
		t.Fatalf("after only given-back places the limiter remembers %d addresses, want 0", n)
	}
}

// AUTH-2: the login limiter forgets an address once its failed logins are
// older than the window. It used to keep every address it ever saw, for the
// life of the process.
func TestLogin_LimiterForgetsOldAddresses(t *testing.T) {
	srv := newTestServer()
	if err := srv.authStore.AddUser("alice", "correct-horse-battery-staple", "admin"); err != nil {
		t.Fatalf("AddUser: %v", err)
	}
	h := NewRouter(srv, nil)
	const window = 50 * time.Millisecond
	srv.loginRL = newLoginRateLimiter(5, window)

	fail := func(addr string) {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login",
			strings.NewReader(`{"username":"alice","password":"wrong"}`))
		req.Header.Set("Content-Type", "application/json")
		req.RemoteAddr = addr + ":4000"
		rr := httptest.NewRecorder()
		h.ServeHTTP(rr, req)
		if rr.Code != http.StatusUnauthorized {
			t.Fatalf("failed login from %s: got %d, want 401", addr, rr.Code)
		}
	}
	for i := 0; i < 20; i++ {
		addr := fmt.Sprintf("198.51.100.%d", 100+i)
		fail(addr)
		fail(addr)
	}
	if n := srv.loginRL.keyCount(); n != 20 {
		t.Fatalf("right after 20 addresses failed, the limiter remembers %d, want 20", n)
	}
	time.Sleep(3 * window)
	fail("203.0.113.9")
	if n := srv.loginRL.keyCount(); n != 1 {
		t.Fatalf("after the window passed the limiter still remembers %d addresses, want only the 1 that just failed", n)
	}
	if got := len(srv.loginRL.attempts["203.0.113.9"]); got != 1 {
		t.Fatalf("the new address has %d failed logins counted, want 1", got)
	}
}
