package clipboard

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestDirectoryClipboard(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "资料")
	if err := os.MkdirAll(filepath.Join(dir, "空文件夹"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("文档"), 0600); err != nil {
		t.Fatal(err)
	}
	paths := []string{dir}
	data := PackBatch(paths, Limit, true)
	if !ValidFiles(data) || PackBatch(paths, Limit, false) != nil || PackBatch(paths, len(data)-1, true) != nil {
		t.Fatal("folder consent or limit")
	}
	out, e := StageFiles(t.TempDir(), data)
	if e != nil || len(out) != 1 {
		t.Fatal(e)
	}
	if b, e := os.ReadFile(filepath.Join(out[0], "notes.txt")); e != nil || string(b) != "文档" {
		t.Fatal("nested file", e)
	}
	if st, e := os.Stat(filepath.Join(out[0], "空文件夹")); e != nil || !st.IsDir() {
		t.Fatal("empty folder")
	}
	for _, bad := range []string{"../escape", "..\\escape", "CON      ", "a/b/c.txt"} {
		if ValidFiles(bytes.Replace(data, []byte("notes.txt"), []byte(bad), 1)) {
			t.Fatal("invalid path", bad)
		}
	}
	if err := os.Symlink(dir, filepath.Join(dir, "loop")); err != nil {
		t.Fatal(err)
	}
	if PackBatch(paths, Limit, true) != nil {
		t.Fatal("link in tree")
	}
}
