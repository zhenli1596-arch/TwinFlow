package clipboard

import (
	"io"
	"os"
	"path/filepath"
	"strings"
)

// A zero count introduces the extended format. Paths use slash separators,
// parents precede children, and directories have an explicit marker.
const MaxBatch = 64 << 20
const maxEntries = 1024
const dirMark = 0xffffffff

func PackBatch(paths []string, limit int, folders bool) []byte {
	if len(paths) == 0 || len(paths) > MaxFiles || limit < 3 || limit > MaxBatch {
		return nil
	}
	var out = []byte{0, 0, 0}
	count := 0
	var walk func(*os.Root, string, string) bool
	walk = func(root *os.Root, rel, wire string) bool {
		count++
		if count > maxEntries || len(wire) > 2048 || strings.Count(wire, "/") >= 32 || !safeLeaf(filepath.Base(rel)) {
			return false
		}
		st, err := root.Lstat(rel)
		if err != nil || (!st.Mode().IsRegular() && !(folders && st.IsDir())) {
			return false
		}
		size := st.Size()
		if st.IsDir() {
			size = 0
		}
		if size < 0 || size > int64(limit-len(out)-6-len(wire)) {
			return false
		}
		file, err := root.Open(rel)
		if err != nil {
			return false
		}
		defer file.Close()
		meta, err := file.Stat()
		if err != nil || !os.SameFile(meta, st) || meta.Size() != st.Size() {
			return false
		}
		out = le.AppendUint16(out, uint16(len(wire)))
		if st.IsDir() {
			out = le.AppendUint32(out, dirMark)
			out = append(out, wire...)
			entries, e := file.ReadDir(maxEntries + 1)
			if (e != nil && e != io.EOF) || len(entries) > maxEntries-count {
				return false
			}
			for _, entry := range entries {
				name := entry.Name()
				if name == ".DS_Store" {
					continue
				}
				if !walk(root, filepath.Join(rel, name), wire+"/"+name) {
					return false
				}
			}
			return true
		}
		out = le.AppendUint32(out, uint32(size))
		out = append(out, wire...)
		start := len(out)
		out = append(out, make([]byte, int(size))...)
		_, err = io.ReadFull(file, out[start:])
		return err == nil
	}
	for _, p := range paths {
		if !filepath.IsAbs(p) || strings.HasPrefix(p, "\\\\") || strings.HasPrefix(p, "//") {
			return nil
		}
		p = filepath.Clean(p)
		name := filepath.Base(p)
		if !safeLeaf(name) {
			return nil
		}
		root, e := os.OpenRoot(filepath.Dir(p))
		if e != nil {
			return nil
		}
		ok := walk(root, name, name)
		root.Close()
		if !ok {
			return nil
		}
	}
	le.PutUint16(out[1:], uint16(count))
	if !ValidFiles(out) {
		return nil
	}
	return out
}

func unpackTree(data []byte) []sharedFile {
	if len(data) < 3 || len(data) > MaxBatch {
		return nil
	}
	n := int(le.Uint16(data[1:]))
	if n < 1 || n > maxEntries {
		return nil
	}
	data = data[3:]
	entries := make([]sharedFile, 0, n)
	seen := map[string]bool{}
	dirs := map[string]bool{}
	roots := 0
	for range n {
		if len(data) < 6 {
			return nil
		}
		l, size := int(le.Uint16(data)), le.Uint32(data[2:])
		data = data[6:]
		if l < 1 || l > len(data) || l > 2048 {
			return nil
		}
		name := string(data[:l])
		data = data[l:]
		key := strings.ToUpper(name)
		if seen[key] || strings.Count(name, "/") >= 32 {
			return nil
		}
		seen[key] = true
		leaf := name
		if i := strings.LastIndexByte(name, '/'); i >= 0 {
			if !dirs[name[:i]] {
				return nil
			}
			leaf = name[i+1:]
		} else {
			roots++
			if roots > MaxFiles {
				return nil
			}
		}
		if !safeLeaf(leaf) {
			return nil
		}
		f := sharedFile{name: filepath.FromSlash(name), dir: size == dirMark}
		if f.dir {
			dirs[name] = true
		} else {
			if uint64(size) > uint64(len(data)) {
				return nil
			}
			f.data, data = data[:size], data[size:]
		}
		entries = append(entries, f)
	}
	if len(data) != 0 {
		return nil
	}
	return entries
}
