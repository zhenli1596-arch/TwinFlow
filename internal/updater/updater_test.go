package updater

import (
	"archive/zip"
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestVerify(t *testing.T) {
	pub, key, _ := ed25519.GenerateKey(rand.Reader)
	r := Release{"0.10.0", Digest([]byte("mac")), Digest([]byte("win"))}
	signed := Sign(r, key)
	for cur, want := range map[string]bool{"0.9.9": true, "0.10.0": false, "0.11.0": false} {
		v, b, e := Verify(signed, pub, cur)
		if e != nil || b != want || v != r {
			t.Fatal(cur, v, b, e)
		}
	}
	signed[24] ^= 1
	if _, _, e := Verify(signed, pub, Version); e == nil {
		t.Fatal("tamper accepted")
	}
	r.Version = "0.10.x"
	if _, _, e := Verify(Sign(r, key), pub, Version); e == nil {
		t.Fatal("invalid version")
	}
}
func TestStage(t *testing.T) {
	root := t.TempDir()
	for _, name := range []string{"../TwinFlow.exe", "TwinFlow.exe", "other.exe"} {
		var buf bytes.Buffer
		w := zip.NewWriter(&buf)
		f, _ := w.Create(name)
		f.Write([]byte("new"))
		w.Close()
		data := buf.Bytes()
		if _, e := Stage(data, "bad", root, false); e == nil {
			t.Fatal("bad digest")
		}
		path, e := Stage(data, Digest(data), root, false)
		if name != "TwinFlow.exe" {
			if e == nil {
				t.Fatal("invalid entry")
			}
			continue
		}
		if e != nil {
			t.Fatal(e)
		}
		app := filepath.Join(root, name)
		os.WriteFile(app, []byte("old"), 0700)
		if Replace(app, path+"x") == nil {
			t.Fatal("unexpected target")
		}
		if e = Replace(app, path); e != nil {
			t.Fatal(e)
		}
		if b, _ := os.ReadFile(app); string(b) != "new" {
			t.Fatal("install")
		}
		if Replace(app, path) == nil {
			t.Fatal("missing stage")
		}
		if b, _ := os.ReadFile(app); string(b) != "new" {
			t.Fatal("rollback")
		}
	}
}
func TestPackages(t *testing.T) {
	dir := os.Getenv("TWINFLOW_RELEASE_DIR")
	if dir == "" {
		t.Skip("set TWINFLOW_RELEASE_DIR to verify packaged binaries")
	}
	read := func(name string) []byte {
		b, e := os.ReadFile(filepath.Join(dir, name))
		if e != nil {
			t.Fatal(e)
		}
		return b
	}
	key, _ := hex.DecodeString(strings.TrimSpace(PublicHex))
	release, newer, e := Verify(read("latest.json"), key, "0.5.4")
	if e != nil || !newer || release.Version != Version {
		t.Fatal(e, release)
	}
	for name, hash := range map[string]string{"mac.zip": release.Mac, "windows.zip": release.Windows} {
		mac := name == "mac.zip"
		root := t.TempDir()
		next, e := Stage(read(name), hash, root, mac)
		if e != nil {
			t.Fatal(e)
		}
		app := filepath.Join(root, filepath.Base(next))
		if mac {
			os.Mkdir(app, 0700)
		} else {
			os.WriteFile(app, []byte("old"), 0700)
		}
		if e = Replace(app, next); e != nil {
			t.Fatal(e)
		}
		if mac && runtime.GOOS == "darwin" {
			if out, e := exec.Command("/usr/bin/codesign", "--verify", "--strict", app).CombinedOutput(); e != nil {
				t.Fatalf("%v: %s", e, out)
			}
		}
	}
}
