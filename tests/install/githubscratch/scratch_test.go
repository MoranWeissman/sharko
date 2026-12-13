package githubscratch

import (
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// fakeGitHub is a small pretend GitHub with one repo.
type fakeGitHub struct {
	mu       sync.Mutex
	marker   bool
	prs      []int
	branches []string
	calls    []string
	authSeen string
}

func (f *fakeGitHub) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.authSeen = r.Header.Get("Authorization")
		if strings.Contains(r.URL.String(), "TOKEN-SECRET") {
			http.Error(w, "the token is in the URL", 500)
			return
		}
		f.calls = append(f.calls, r.Method+" "+r.URL.Path)
		p := r.URL.Path
		switch {
		case r.Method == "GET" && p == "/repos/o/r/contents/"+Marker:
			if !f.marker {
				w.WriteHeader(404)
				return
			}
			json.NewEncoder(w).Encode(map[string]string{"content": base64.StdEncoding.EncodeToString([]byte("x")), "encoding": "base64"})
		case r.Method == "GET" && p == "/repos/o/r/contents/dir":
			json.NewEncoder(w).Encode([]map[string]string{{"name": "a.yaml"}, {"name": "b.yaml"}})
		case r.Method == "GET" && p == "/repos/o/r/contents/file.yaml":
			json.NewEncoder(w).Encode(map[string]string{"content": base64.StdEncoding.EncodeToString([]byte("hello: world\n")), "encoding": "base64"})
		case r.Method == "GET" && strings.HasPrefix(p, "/repos/o/r/contents/"):
			w.WriteHeader(404)
		case r.Method == "GET" && p == "/repos/o/r/pulls":
			var l []map[string]int
			for _, n := range f.prs {
				l = append(l, map[string]int{"number": n})
			}
			json.NewEncoder(w).Encode(l)
		case r.Method == "PATCH" && strings.HasPrefix(p, "/repos/o/r/pulls/"):
			f.prs = nil
			w.Write([]byte("{}"))
		case r.Method == "GET" && p == "/repos/o/r/branches":
			var l []map[string]string
			for _, b := range f.branches {
				l = append(l, map[string]string{"name": b})
			}
			json.NewEncoder(w).Encode(l)
		case r.Method == "DELETE" && strings.HasPrefix(p, "/repos/o/r/git/refs/heads/"):
			name := strings.TrimPrefix(p, "/repos/o/r/git/refs/heads/")
			var keep []string
			for _, b := range f.branches {
				if b != name {
					keep = append(keep, b)
				}
			}
			f.branches = keep
			w.WriteHeader(204)
		case r.Method == "POST" && p == "/repos/o/r/git/trees":
			io.Copy(io.Discard, r.Body)
			w.WriteHeader(201)
			w.Write([]byte(`{"sha":"tree1"}`))
		case r.Method == "POST" && p == "/repos/o/r/git/commits":
			var b struct {
				Parents []string `json:"parents"`
			}
			json.NewDecoder(r.Body).Decode(&b)
			if len(b.Parents) != 0 {
				w.WriteHeader(400)
				return
			}
			w.WriteHeader(201)
			w.Write([]byte(`{"sha":"commit1"}`))
		case r.Method == "PATCH" && p == "/repos/o/r/git/refs/heads/main":
			var b struct {
				Sha   string `json:"sha"`
				Force bool   `json:"force"`
			}
			json.NewDecoder(r.Body).Decode(&b)
			if b.Sha != "commit1" || !b.Force {
				w.WriteHeader(400)
				return
			}
			w.Write([]byte("{}"))
		default:
			w.WriteHeader(500)
		}
	})
	return mux
}

func newClient(t *testing.T, f *fakeGitHub) *Client {
	ts := httptest.NewServer(f.handler())
	t.Cleanup(ts.Close)
	return &Client{Base: ts.URL, Repo: "o/r", Token: "TOKEN-SECRET", HTTP: ts.Client()}
}

func TestResetWipesOnlyAMarkedRepo(t *testing.T) {
	f := &fakeGitHub{marker: true, prs: []int{3, 4}, branches: []string{"main", "sharko/x", "sharko/y"}}
	c := newClient(t, f)
	if err := c.Reset("# readme"); err != nil {
		t.Fatal(err)
	}
	if len(f.prs) != 0 || len(f.branches) != 1 || f.branches[0] != "main" {
		t.Fatalf("not reset: prs=%v branches=%v", f.prs, f.branches)
	}
	if f.authSeen != "Bearer TOKEN-SECRET" {
		t.Fatalf("the token must go in the Authorization header, saw %q", f.authSeen)
	}
}

func TestResetRefusesWithoutTheMarkerAndTouchesNothing(t *testing.T) {
	f := &fakeGitHub{marker: false, prs: []int{3}, branches: []string{"main", "feature"}}
	c := newClient(t, f)
	err := c.Reset("# readme")
	if err != ErrNotScratch || err.Error() != "this repo is not marked as a scratch repo; the suite would wipe it" {
		t.Fatalf("got %v", err)
	}
	for _, call := range f.calls {
		if !strings.HasPrefix(call, "GET ") {
			t.Fatalf("a call that changes the repo was made without the marker: %s", call)
		}
	}
	if len(f.prs) != 1 || len(f.branches) != 2 {
		t.Fatalf("the repo changed: prs=%v branches=%v", f.prs, f.branches)
	}
}

func TestGetReadsFilesAndFolders(t *testing.T) {
	c := newClient(t, &fakeGitHub{marker: true})
	ok, dir, names, _, err := c.Get("dir")
	if err != nil || !ok || !dir || len(names) != 2 {
		t.Fatalf("dir: %v %v %v %v", ok, dir, names, err)
	}
	txt, err := c.Text("file.yaml")
	if err != nil || txt != "hello: world\n" {
		t.Fatalf("file: %q %v", txt, err)
	}
	if ok, _, _, _, err := c.Get("nope.yaml"); err != nil || ok {
		t.Fatalf("a missing file must read as not there: %v %v", ok, err)
	}
}

func TestTheTokenNeverReachesAnErrorMessage(t *testing.T) {
	c := &Client{Base: "http://127.0.0.1:1", Repo: "o/r", Token: "TOKEN-SECRET", HTTP: &http.Client{}}
	_, _, _, _, err := c.Get("x")
	if err == nil || strings.Contains(err.Error(), "TOKEN-SECRET") {
		t.Fatalf("error: %v", err)
	}
	if got := c.Scrub("a TOKEN-SECRET b"); strings.Contains(got, "TOKEN-SECRET") {
		t.Fatalf("scrub: %q", got)
	}
}
