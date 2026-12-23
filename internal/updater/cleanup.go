package updater

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// A receipt binds the backup to both builds. Never delete a renamed
// application on install failure or if anything in the backup changed.
const receipt = ".installed"
const backupPrefix = ".TwinFlow-backup-"

// The preceding updater left no receipts. Recognize only the exact official
// 0.10.1 file sets so the first upgrade can also retire its backup.
const previousMac = "b0eb03c4c9ead699741d4173afc551ae4f9ff74b6923435853bc1284a3aff496"
const previousWindows = "89be5a1538475912b8312c8192c25704681b660757f54ea6e26409be269d6feb"

func fingerprint(path string) string {
	files := []string{path}
	if filepath.Base(path) == "TwinFlow.app" {
		files = nil
		for _, rel := range MacFiles {
			files = append(files, filepath.Join(path, filepath.FromSlash(rel)))
		}
	} else if filepath.Base(path) != "TwinFlow.exe" {
		return ""
	}
	hash := sha256.New()
	for _, file := range files {
		st, err := os.Lstat(file)
		if err != nil || !st.Mode().IsRegular() || st.Size() > 64<<20 {
			return ""
		}
		f, err := os.Open(file)
		if err != nil {
			return ""
		}
		n, err := io.Copy(hash, io.LimitReader(f, 64<<20))
		f.Close()
		if err != nil || n != st.Size() {
			return ""
		}
	}
	return hex.EncodeToString(hash.Sum(nil))
}

func recordInstall(old, current string) {
	before, after := fingerprint(old), fingerprint(current)
	if before != "" && after != "" {
		_ = os.WriteFile(filepath.Join(filepath.Dir(old), receipt), []byte(before+" "+after), 0600)
	}
}

// Run only after the new main window is ready. A backup directory must
// contain just the allowlisted application tree and optional receipt.
func Cleanup(current string) {
	parent, name := filepath.Dir(current), filepath.Base(current)
	dirs, _ := os.ReadDir(parent)
	var installed string
	for _, d := range dirs {
		suffix, ok := strings.CutPrefix(d.Name(), backupPrefix)
		if !ok || !d.IsDir() || suffix == "" || strings.Trim(suffix, "0123456789") != "" {
			continue
		}
		if installed == "" {
			installed = fingerprint(current)
			if installed == "" {
				return
			}
		}
		dir := filepath.Join(parent, d.Name())
		old := filepath.Join(dir, name)
		expected := map[string]bool{receipt: false, name: name == "TwinFlow.app"}
		if name == "TwinFlow.app" {
			for _, file := range MacFiles {
				path := filepath.Join(name, filepath.FromSlash(file))
				expected[path] = false
				for p := filepath.Dir(path); p != "."; p = filepath.Dir(p) {
					expected[p] = true
				}
			}
		}
		var paths []string
		if filepath.WalkDir(dir, func(path string, e os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if path == dir {
				if !e.IsDir() {
					return os.ErrInvalid
				}
				return nil
			}
			rel, err := filepath.Rel(dir, path)
			wantDir, known := expected[rel]
			if err != nil || !known || e.IsDir() != wantDir || (!wantDir && !e.Type().IsRegular()) {
				return os.ErrInvalid
			}
			if rel == receipt {
				meta, e := e.Info()
				if e != nil || meta.Size() != 129 {
					return os.ErrInvalid
				}
			}
			paths = append(paths, path)
			return nil
		}) != nil {
			continue
		}
		before := fingerprint(old)
		if before == "" {
			continue
		}
		marker, err := os.ReadFile(filepath.Join(dir, receipt))
		if os.IsNotExist(err) {
			if before != previousMac && before != previousWindows || before == installed {
				continue
			}
		} else if err != nil || string(marker) != before+" "+installed {
			continue
		}
		for i := len(paths) - 1; i >= 0; i-- {
			if err := os.Remove(paths[i]); err != nil {
				break
			}
		}
		_ = os.Remove(dir)
	}
}
