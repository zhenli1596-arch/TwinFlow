package clipboard

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf16"
)

func TestFileCopy(t *testing.T) {
	dir := t.TempDir()
	paths := []string{filepath.Join(dir, "资料 1📎.docx"), filepath.Join(dir, "空文件.txt")}
	for j, p := range paths {
		if e := os.WriteFile(p, bytes.Repeat([]byte{0, 1, 2, 255}, 100*(1-j)), 0600); e != nil {
			t.Fatal(e)
		}
	}
	body := PackFiles(paths)
	if !ValidFiles(body) || bytes.Contains(body, []byte(dir)) {
		t.Fatal("invalid batch or source paths leaked")
	}
	dst := t.TempDir()
	copied, e := StageFiles(dst, body)
	if e != nil || len(copied) != 2 {
		t.Fatal(e, copied)
	}
	for i, p := range copied {
		data, e := os.ReadFile(p)
		want, _ := os.ReadFile(paths[i])
		if e != nil || !bytes.Equal(data, want) || filepath.Base(p) != filepath.Base(paths[i]) {
			t.Fatal("file mismatch")
		}
	}
	more, e := StageFiles(dst, body)
	if e != nil || more[0] == copied[0] {
		t.Fatal("cache path reused")
	}
	drop := EncodeDrop(copied)
	var chars []uint16
	for i := 20; i < len(drop); i += 2 {
		chars = append(chars, le.Uint16(drop[i:]))
	}
	if le.Uint32(drop) != 20 || le.Uint32(drop[16:]) != 1 || string(utf16.Decode(chars)) != strings.Join(copied, "\x00")+"\x00\x00" {
		t.Fatal("DROPFILES")
	}
	CleanBatches(dst, time.Now().Add(25*time.Hour), 8)
	if _, e = os.Stat(more[0]); !os.IsNotExist(e) {
		t.Fatal("cache left behind")
	}
	if _, e = os.Stat(paths[0]); e != nil {
		t.Fatal("source was modified")
	}
	for _, s := range []string{"", "..", ".", "..\\evil", "../x", "C:bad", "/x", "nul.txt", "AUX", "test:stream", "tail.", "a\x00b", "COM1.doc", "LPT².txt", strings.Repeat("a", 256)} {
		if safeLeaf(s) {
			t.Fatalf("unsafe name %q", s)
		}
	}
	for _, bad := range [][]byte{body[:len(body)-1], append(bytes.Clone(body), 0), {1, 2, 0, 0, 0, 0, '.', '.'}, {1, 1, 255, 255, 255, 255, 'x'}} {
		if unpackFiles(bad) != nil {
			t.Fatal("malformed data")
		}
	}
	link := filepath.Join(dir, "shortcut")
	if e = os.Symlink(paths[0], link); e != nil {
		t.Fatal(e)
	}
	if e = os.Truncate(paths[1], Limit+1); e != nil {
		t.Fatal(e)
	}
	for _, ps := range [][]string{{link}, {dir}, paths, {paths[0], paths[0]}, make([]string, MaxFiles+1)} {
		if PackFiles(ps) != nil {
			t.Fatal("unsafe batch accepted")
		}
	}
}
