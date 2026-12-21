package tests

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// silenced lists the files that may switch off forbidigo or depguard, with
// the reason. Those linters hold the skip, sleep and layering bans. A
// suppression comment anywhere else would switch a ban off.
var silenced = map[string]string{
	"business/sdk/dbtest/dbtest.go": "a laptop without Postgres skips the database tests; CI fails instead",
	"api/frontends/web/embed.go":    "panics only if the embed directive breaks, which the build prevents",
}

var nolintBan = regexp.MustCompile(`//\s*nolint:[^/]*\b(forbidigo|depguard|all)\b`)

func Test_NolintCannotSilenceTheBans(t *testing.T) {
	t.Parallel()
	root := filepath.Join("..", "..", "..", "..")
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && (d.Name() == "node_modules" || d.Name() == ".git" || d.Name() == "testdata") {
			return filepath.SkipDir
		}
		if d.IsDir() || !strings.HasSuffix(path, ".go") {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		data, err := os.ReadFile(path) //nolint:gosec // the path comes from walking this repo
		if err != nil {
			return err
		}
		if _, ok := silenced[filepath.ToSlash(rel)]; !ok && nolintBan.Match(data) {
			t.Errorf("%s: a nolint switches off forbidigo or depguard; fix the code instead, or list the file in silenced with a reason", rel)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
