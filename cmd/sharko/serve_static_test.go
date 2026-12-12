package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// `sharko serve --static <dir>` used to start with no UI when the folder was
// missing: the front door answered "404 page not found". It now stops, with a
// sentence that says what to do. The sentences are pinned word for word, and
// the old silent start is pinned out.

func TestServe_StaticFolderMissingStopsWithASentence(t *testing.T) {
	serveEnv(t, "")
	dir := filepath.Join(t.TempDir(), "nope")
	t.Setenv("SHARKO_STATIC_DIR", dir)

	err := serveCmd.RunE(serveCmd, nil)
	if err == nil {
		t.Fatal("serve started with a UI folder that does not exist")
	}
	want := `The folder "` + dir + `" given for the UI files does not exist. Build the UI first (cd ui && npm ci && npm run build), or leave --static out to run without the UI.`
	if err.Error() != want {
		t.Fatalf("got %q\nwant %q", err.Error(), want)
	}
	if strings.Contains(err.Error(), encryptionKeyFailure) {
		t.Fatalf("startup went on to real work before checking the UI folder: %v", err)
	}
}

func TestServe_StaticFolderWithoutIndexStopsWithASentence(t *testing.T) {
	serveEnv(t, "")
	dir := t.TempDir() // exists, but empty
	t.Setenv("SHARKO_STATIC_DIR", dir)

	err := serveCmd.RunE(serveCmd, nil)
	if err == nil {
		t.Fatal("serve started with a UI folder that has no index.html")
	}
	want := `The folder "` + dir + `" given for the UI files has no index.html in it. Build the UI first (cd ui && npm ci && npm run build), or leave --static out to run without the UI.`
	if err.Error() != want {
		t.Fatalf("got %q\nwant %q", err.Error(), want)
	}
}

func TestServe_StaticFolderWithIndexGetsPastTheCheck(t *testing.T) {
	serveEnv(t, "")
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte("<html></html>"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SHARKO_STATIC_DIR", dir)

	err := serveCmd.RunE(serveCmd, nil)
	if err == nil || !strings.Contains(err.Error(), encryptionKeyFailure) {
		t.Fatalf("a good UI folder must get past the check (then fail on the missing key): %v", err)
	}
}

func TestCheckStaticDir_EmptyMeansNoUiWanted(t *testing.T) {
	if err := checkStaticDir(""); err != nil {
		t.Fatalf("no --static must stay allowed: %v", err)
	}
	f := filepath.Join(t.TempDir(), "afile")
	if err := os.WriteFile(f, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := checkStaticDir(f); err == nil {
		t.Fatal("a file is not a UI folder")
	}
}
