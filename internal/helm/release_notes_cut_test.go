package helm

// PRE-UP-7: release notes longer than maxReleaseNoteBody bytes are cut, and
// the cut used to be at the byte count alone. A character that takes more
// than one byte ("€" takes three) sitting across that byte was split in
// half, so the notes ended in a broken character.

import (
	"context"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestCutReleaseNoteBody_NeverSplitsACharacter(t *testing.T) {
	for _, tc := range []struct {
		name string
		text string
		want string
	}{
		{"short text is kept", "What changed.", "What changed."},
		{"exactly at the limit is kept", strings.Repeat("a", maxReleaseNoteBody), strings.Repeat("a", maxReleaseNoteBody)},
		{"plain letters cut at the limit", strings.Repeat("a", maxReleaseNoteBody+5), strings.Repeat("a", maxReleaseNoteBody) + "\n... (truncated)"},
		// "€" is bytes 2999-3001: the old cut kept its first two bytes.
		{"three-byte character across the limit", strings.Repeat("a", maxReleaseNoteBody-1) + "€€", strings.Repeat("a", maxReleaseNoteBody-1) + "\n... (truncated)"},
		// "é" is bytes 2999-3000: the old cut kept its first byte.
		{"two-byte character across the limit", strings.Repeat("a", maxReleaseNoteBody-1) + "éé", strings.Repeat("a", maxReleaseNoteBody-1) + "\n... (truncated)"},
		// "é" ends exactly at the limit: it is kept whole.
		{"character that ends at the limit is kept", strings.Repeat("a", maxReleaseNoteBody-2) + "éz", strings.Repeat("a", maxReleaseNoteBody-2) + "é\n... (truncated)"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := cutReleaseNoteBody(tc.text)
			if !utf8.ValidString(got) {
				t.Fatalf("the cut split a character: ends with %q", got[max(0, len(got)-20):])
			}
			if got != tc.want {
				t.Errorf("got %d bytes ending %q, want %d bytes ending %q",
					len(got), got[max(0, len(got)-20):], len(tc.want), tc.want[max(0, len(tc.want)-20):])
			}
		})
	}
}

// The two places that cut notes both go through the safe cut: one release
// (FetchReleaseNotes) and a jump over many versions (FetchReleaseNotesBetween).
func TestReleaseNotes_LongNotesWithWideCharacters_StayValid(t *testing.T) {
	// One release: the notes are "Release: 6.8.0 (6.8.0)\n\n" + body, and the
	// cut counts from the start of the notes. The body puts a "€" across the
	// byte where the cut falls.
	const oneHeader = "Release: 6.8.0 (6.8.0)\n\n"
	oneBody := strings.Repeat("a", maxReleaseNoteBody-len(oneHeader)-1) + strings.Repeat("€", 10)
	f, repo := startNotesRepo(t, []string{"6.7.1", "6.8.0"}, []githubRelease{{TagName: "6.8.0", Name: "6.8.0", Body: oneBody}})
	notes, err := f.FetchReleaseNotes(context.Background(), repo.chartURL, notesChart, "6.8.0")
	if err != nil {
		t.Fatal(err)
	}
	if !utf8.ValidString(notes) {
		t.Errorf("one release: the cut split a character: ends with %q", notes[max(0, len(notes)-30):])
	}
	if want := oneHeader + strings.Repeat("a", maxReleaseNoteBody-len(oneHeader)-1) + "\n... (truncated)"; notes != want {
		t.Errorf("one release: got %d bytes ending %q, want %d bytes", len(notes), notes[max(0, len(notes)-30):], len(want))
	}

	// Many versions: each body is cut on its own.
	manyBody := strings.Repeat("a", maxReleaseNoteBody-1) + strings.Repeat("€", 10)
	f, repo = startNotesRepo(t, []string{"3.0.0", "3.1.0", "3.2.0"}, []githubRelease{
		{TagName: "3.2.0", Name: "3.2.0", Body: manyBody},
		{TagName: "3.1.0", Name: "3.1.0", Body: manyBody},
	})
	notes, err = f.FetchReleaseNotesBetween(context.Background(), repo.chartURL, notesChart, "3.0.0", "3.2.0")
	if err != nil {
		t.Fatal(err)
	}
	if !utf8.ValidString(notes) {
		t.Errorf("many versions: the cut split a character")
	}
	if got := strings.Count(notes, strings.Repeat("a", maxReleaseNoteBody-1)+"\n... (truncated)"); got != 2 {
		t.Errorf("many versions: want both bodies cut before the \"€\", got %d", got)
	}
}
