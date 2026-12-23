package updater

import (
	"os"
	"path/filepath"
	"testing"
)

func TestCleanup(t *testing.T) {
	for _, name := range []string{"TwinFlow.exe", "TwinFlow.app"} {
		root := t.TempDir()
		app := func(dir, content string) string {
			path := filepath.Join(root, dir, name)
			files := []string{path}
			if name == "TwinFlow.app" {
				files = nil
				for _, file := range MacFiles {
					files = append(files, filepath.Join(path, file))
				}
			}
			for _, f := range files {
				if os.MkdirAll(filepath.Dir(f), 0700) != nil || os.WriteFile(f, []byte(content), 0600) != nil {
					t.Fatal(f)
				}
			}
			return path
		}
		current := app("", "new")
		good := app(backupPrefix+"1", "old")
		modified := app(backupPrefix+"2", "old2")
		other := app(backupPrefix+"3", "personal")
		extra := app(backupPrefix+"4", "old4")
		for _, p := range []string{good, modified, extra} {
			recordInstall(p, current)
		}
		app(backupPrefix+"2", "edited")
		if e := os.WriteFile(filepath.Join(filepath.Dir(extra), "document"), []byte("keep"), 0600); e != nil {
			t.Fatal(e)
		}
		Cleanup(current)
		if _, e := os.Stat(filepath.Dir(good)); !os.IsNotExist(e) {
			t.Fatal("backup retained", name)
		}
		for _, p := range []string{current, modified, other, extra} {
			if fingerprint(p) == "" {
				t.Fatal("removed unrelated content", p)
			}
		}
	}
}
