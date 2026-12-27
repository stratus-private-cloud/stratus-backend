package dbtest

import (
	"slices"
	"testing"
	"time"

	"github.com/stratus-private-cloud/stratus-backend/internal/db"
)

// RunHostileNames takes one tree through everything that selects rows by the
// folder they are under, once per name an engine is likely to read as
// something else (#672).
//
// The adapters are written three times on purpose, so this suite is the only
// thing that makes one fix reach all of them -- and every tree in it used to
// be `inbox`, `album`, `Album`. A move that lost what was under an accent, a
// sibling in another case that went along on SQLite and a cover never found
// under `Música/` all passed it, each in the one place somebody had thought
// to look. Here the name is the axis and the operations are the same for all
// of them: beside each folder is the one a wrong comparison would take for
// it, and it has to come through untouched.
func RunHostileNames(t *testing.T, newRepo func(t *testing.T) db.Repo) {
	t.Helper()

	cases := []struct {
		name string
		dir  string
		// near is what dir is not: equal to it under a case-insensitive or
		// accent-insensitive comparison, or matched by it as a LIKE pattern.
		near string
	}{
		{"an accent", "Música", "Musica"},
		{"an accent in another case", "Édith Piaf", "édith piaf"},
		{"another case", "Photos", "photos"},
		{"a percent sign", "100%", "100 and more"},
		{"an underscore", "a_b", "axb"},
		{"a backslash", `back\slash`, "backslash"},
		{"inside a folder with an accent", "Música/Édith Piaf", "Música/édith piaf"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			hostileName(t, newRepo(t), tc.dir, tc.near)
		})
	}
}

func hostileName(t *testing.T, s db.Repo, dir, near string) {
	if parent := db.ParentOf(dir); parent != "" {
		if _, err := s.CreateDir(t.Context(), owner, parent); err != nil {
			t.Fatal(err)
		}
	}
	tree := func(root string) []string {
		return []string{root, root + "/Cover.JPG", root + "/sub", root + "/sub/sunset.jpg", root + "/sunset.jpg"}
	}
	for _, root := range []string{dir, near} {
		for _, p := range tree(root) {
			if p == root || p == root+"/sub" {
				if _, err := s.CreateDir(t.Context(), owner, p); err != nil {
					t.Fatalf("CreateDir(%q): %v", p, err)
				}
				continue
			}
			f := deleted(p)
			f.Size = 100
			if root == near {
				f.Size = 4000
			}
			put(t, s, f)
		}
	}

	// under is every row at or below root, which is what each step compares.
	under := func(root string) []string {
		t.Helper()
		out := []string{}
		if _, err := s.FileByPath(t.Context(), owner, root); err == nil {
			out = append(out, root)
		}
		for _, p := range paths(t, s, root) {
			out = append(out, p)
			if p == root+"/sub" {
				out = append(out, paths(t, s, p)...)
			}
		}
		slices.Sort(out)
		return out
	}
	untouched := func(after string) {
		t.Helper()
		want := tree(near)
		slices.Sort(want)
		if got := under(near); !slices.Equal(got, want) {
			t.Errorf("after %s, %q holds %q, want %q", after, near, got, want)
		}
	}

	if got, err := s.SubtreeSize(t.Context(), owner, dir); err != nil || got != 300 {
		t.Errorf("SubtreeSize(%q) = %d, %v, want 300", dir, got, err)
	}

	found := foundIn(t, s, db.FindFilter{Text: "sunset", Under: dir, Files: db.Window{Limit: 50}})
	if want := []string{dir + "/sub/sunset.jpg", dir + "/sunset.jpg"}; !slices.Equal(found, want) {
		t.Errorf("found under %q = %q, want %q", dir, found, want)
	}

	named, err := s.FilesNamed(t.Context(), owner, dir, []string{"cover.jpg", "folder.jpg"})
	if err != nil || len(named) != 1 || named[0].Path != dir+"/Cover.JPG" {
		t.Errorf("FilesNamed(%q) = %+v, %v, want its Cover.JPG", dir, named, err)
	}

	elsewhere := "moved"
	if merr := s.MoveFile(t.Context(), owner, dir, elsewhere); merr != nil {
		t.Fatalf("MoveFile(%q): %v", dir, merr)
	}
	want := tree(elsewhere)
	slices.Sort(want)
	if got := under(elsewhere); !slices.Equal(got, want) {
		t.Errorf("moved %q, and it holds %q, want %q", dir, got, want)
	}
	untouched("the move")
	if merr := s.MoveFile(t.Context(), owner, elsewhere, dir); merr != nil {
		t.Fatalf("MoveFile back to %q: %v", dir, merr)
	}

	at := time.Now().UTC().Truncate(db.TimePrecision)
	if terr := s.TrashTree(t.Context(), "hostile", owner, dir, at); terr != nil {
		t.Fatalf("TrashTree(%q): %v", dir, terr)
	}
	rows, err := s.TrashedIn(t.Context(), owner, "hostile")
	if err != nil {
		t.Fatal(err)
	}
	gone := make([]string, 0, len(rows))
	for _, r := range rows {
		gone = append(gone, r.Path)
	}
	// In this order and not merely this set: Restore reads the first row as
	// the root of what was deleted.
	if left := tree(dir); !slices.Equal(gone, left) {
		t.Errorf("trashed %q, want %q", gone, left)
	}
	if got := under(dir); len(got) != 0 {
		t.Errorf("%q was deleted and still holds %q", dir, got)
	}
	untouched("the deletion")

	// Put back the way files.Service.Restore does: the rows as they left.
	for _, r := range rows {
		row := r.File
		row.ID = 0
		if row.IsDir {
			if _, err := s.CreateDir(t.Context(), owner, row.Path); err != nil {
				t.Fatalf("restoring %q: %v", row.Path, err)
			}
			continue
		}
		put(t, s, row)
	}
	if err := s.DeleteTrash(t.Context(), owner, "hostile"); err != nil {
		t.Fatalf("DeleteTrash: %v", err)
	}
	want = tree(dir)
	slices.Sort(want)
	if got := under(dir); !slices.Equal(got, want) {
		t.Errorf("restored %q, and it holds %q, want %q", dir, got, want)
	}
	untouched("the restore")
}
