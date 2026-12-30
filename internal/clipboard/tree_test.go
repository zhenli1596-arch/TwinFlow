package clipboard

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestPlannedSourceReplaced(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "file")
	if err := os.WriteFile(path, []byte("old"), 0600); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	info, err := root.Lstat("file")
	if err != nil {
		t.Fatal(err)
	}
	e := batchEntry{root, "file", "file", info}
	reject := func() {
		t.Helper()
		if f := e.open(); f != nil {
			f.Close()
			t.Fatal("accepted changed source")
		}
	}
	if err := os.Truncate(path, 9); err != nil {
		t.Fatal(err)
	}
	reject()
	if err := os.Truncate(path, 3); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(path, path+".save"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("new"), 0600); err != nil {
		t.Fatal(err)
	}
	reject()
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("file.save", path); err != nil {
		t.Skip("cannot create symlink")
	}
	reject()
}

func TestPlannedSizeAndContent(t *testing.T) {
	dir := t.TempDir()
	var paths []string
	want := 3
	for j := range MaxFiles {
		name := string(rune('一'+j)) + ".dat"
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, bytes.Repeat([]byte{byte(j)}, j*4097), 0600); err != nil {
			t.Fatal(err)
		}
		paths = append(paths, path)
		want += 6 + len(name) + j*4097
	}
	if PackBatch(paths, want-1, true) != nil {
		t.Fatal("exceeded byte limit")
	}
	blob := PackBatch(paths, want, true)
	files := unpackTree(blob)
	if len(blob) != want || cap(blob) != want || len(files) != len(paths) {
		t.Fatal(len(blob), cap(blob), len(files))
	}
	for j, v := range files {
		if v.name != filepath.Base(paths[j]) || !bytes.Equal(v.data, bytes.Repeat([]byte{byte(j)}, j*4097)) {
			t.Fatal("unexpected bytes", j)
		}
	}
}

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
