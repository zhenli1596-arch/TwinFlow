package clipboard

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"
)

const MaxFiles = 32
const Limit = 16 << 20

var le = binary.LittleEndian

func ValidFiles(data []byte) bool { return len(unpackFiles(data)) != 0 }

// Only leaf names travel over the wire. Reject special paths on either OS
// before creating a staging directory, including NT devices and data streams.
func safeLeaf(s string) bool {
	if s == "" || len(s) > 255 || !utf8.ValidString(s) || strings.TrimRight(s, ". ") != s || strings.ContainsAny(s, "/\\:*?\"<>|") || strings.IndexFunc(s, unicode.IsControl) >= 0 {
		return false
	}
	stem, _, _ := strings.Cut(s, ".")
	stem = strings.ToUpper(strings.TrimRight(stem, " "))
	switch stem {
	case "AUX", "CON", "NUL", "PRN", "CONIN$", "CONOUT$":
		return false
	}
	if strings.HasPrefix(stem, "COM") || strings.HasPrefix(stem, "LPT") {
		if strings.Contains("0123456789¹²³", stem[3:]) && utf8.RuneCountInString(stem[3:]) == 1 {
			return false
		}
	}
	return filepath.IsLocal(s) && filepath.Base(s) == s
}

// One count, then one byte of name length, four bytes of size, name and
// uncompressed contents per file. Never follow a directory or symlink.
func PackFiles(paths []string) []byte {
	if len(paths) < 1 || len(paths) > MaxFiles {
		return nil
	}
	out := []byte{byte(len(paths))}
	seen := map[string]bool{}
	for _, path := range paths {
		name := filepath.Base(path)
		if !filepath.IsAbs(path) || !safeLeaf(name) || seen[strings.ToUpper(name)] || strings.HasPrefix(path, "\\\\") || strings.HasPrefix(path, "//") {
			return nil
		}
		seen[strings.ToUpper(name)] = true
		info, e := os.Lstat(path)
		if e != nil || !info.Mode().IsRegular() || info.Size() > int64(Limit-len(out)-5-len(name)) {
			return nil
		}
		f, e := os.Open(path)
		if e != nil {
			return nil
		}
		meta, e := f.Stat()
		if e != nil || !meta.Mode().IsRegular() || !os.SameFile(info, meta) || meta.Size() != info.Size() {
			f.Close()
			return nil
		}
		out = append(out, byte(len(name)))
		out = le.AppendUint32(out, uint32(info.Size()))
		out = append(out, name...)
		i := len(out)
		out = append(out, make([]byte, int(info.Size()))...)
		_, e = io.ReadFull(f, out[i:])
		f.Close()
		if e != nil {
			return nil
		}
	}
	return out
}

type sharedFile struct {
	name string
	data []byte
	dir  bool
}

func unpackFiles(b []byte) []sharedFile {
	if len(b) > 0 && b[0] == 0 {
		return unpackTree(b)
	}
	if len(b) < 1 || len(b) > Limit || b[0] < 1 || b[0] > MaxFiles {
		return nil
	}
	files := make([]sharedFile, 0, b[0])
	seen := map[string]bool{}
	b = b[1:]
	for len(files) < cap(files) {
		if len(b) < 5 {
			return nil
		}
		n, size := int(b[0]), int(le.Uint32(b[1:]))
		b = b[5:]
		if n > len(b) || size > len(b)-n {
			return nil
		}
		name := string(b[:n])
		folded := strings.ToUpper(name)
		if !safeLeaf(name) || seen[folded] {
			return nil
		}
		seen[folded] = true
		files = append(files, sharedFile{name: name, data: b[n : n+size]})
		b = b[n+size:]
	}
	if len(b) != 0 {
		return nil
	}
	return files
}

func FileCache() (string, error) {
	dir, e := os.UserCacheDir()
	if e != nil {
		return "", e
	}
	return filepath.Join(dir, "TwinFlow", "Clipboard"), nil
}

// Keep at most eight recent batches, including the incoming one.
// Pasted copies live outside this cache.
func CleanBatches(dir string, now time.Time, keep int) {
	entries, _ := os.ReadDir(dir)
	var recent []os.FileInfo
	for _, ent := range entries {
		if !ent.IsDir() || !strings.HasPrefix(ent.Name(), "batch-") {
			continue
		}
		if st, e := ent.Info(); e == nil {
			if now.Sub(st.ModTime()) >= 24*time.Hour {
				os.RemoveAll(filepath.Join(dir, ent.Name()))
			} else {
				recent = append(recent, st)
			}
		}
	}
	sort.Slice(recent, func(i, j int) bool { return recent[i].ModTime().After(recent[j].ModTime()) })
	for _, old := range recent[min(keep, len(recent)):] {
		os.RemoveAll(filepath.Join(dir, old.Name()))
	}
}

func StageFiles(dir string, b []byte) ([]string, error) {
	files := unpackFiles(b)
	if len(files) == 0 {
		return nil, errors.New("无效文件")
	}
	if e := os.MkdirAll(dir, 0700); e != nil {
		return nil, e
	}
	CleanBatches(dir, time.Now(), 7)
	batch, e := os.MkdirTemp(dir, "batch-")
	if e != nil {
		return nil, e
	}
	var paths []string
	for _, item := range files {
		path := filepath.Join(batch, item.name)
		if filepath.Dir(item.name) == "." {
			paths = append(paths, path)
		}
		if item.dir {
			if err := os.Mkdir(path, 0700); err != nil {
				os.RemoveAll(batch)
				return nil, err
			}
			continue
		}
		f, e := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if e == nil {
			_, e = io.Copy(f, bytes.NewReader(item.data))
			if err := f.Close(); e == nil {
				e = err
			}
		}
		if e != nil {
			os.RemoveAll(batch)
			return nil, e
		}
	}
	return paths, nil
}

// Windows DROPFILES header followed by a double-NUL-terminated UTF-16 list.
func EncodeDrop(paths []string) []byte {
	b := make([]byte, 20)
	le.PutUint32(b, 20)
	le.PutUint32(b[16:], 1)
	for _, path := range paths {
		for _, ch := range utf16.Encode([]rune(path)) {
			b = le.AppendUint16(b, ch)
		}
		b = le.AppendUint16(b, 0)
	}
	return le.AppendUint16(b, 0)
}
