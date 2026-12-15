// Generate the private signing key once. Package only the approved binaries.
package main

import (
	"archive/zip"
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"twinhi.d/local/internal/updater"
)

const secret = ".twinflow-signing/seed"
const public = "internal/updater/public.hex"

func must(e error) {
	if e != nil {
		fmt.Fprintln(os.Stderr, e)
		os.Exit(1)
	}
}
func read(p string) []byte { b, e := os.ReadFile(p); must(e); return b }
func archive(base string, files []string) []byte {
	var buf bytes.Buffer
	z := zip.NewWriter(&buf)
	for _, f := range files {
		h := &zip.FileHeader{Name: f, Method: zip.Deflate}
		h.SetMode(0644)
		if f == "TwinFlow.app/Contents/MacOS/TwinFlow" || f == "TwinFlow.exe" {
			h.SetMode(0755)
		}
		w, e := z.CreateHeader(h)
		must(e)
		_, e = w.Write(read(filepath.Join(base, f)))
		must(e)
	}
	must(z.Close())
	return buf.Bytes()
}
func main() {
	if len(os.Args) == 2 && os.Args[1] == "init" {
		if _, e := os.Stat(public); !os.IsNotExist(e) {
			must(fmt.Errorf("public key already exists"))
		}
		pub, key, e := ed25519.GenerateKey(rand.Reader)
		must(e)
		must(os.MkdirAll(filepath.Dir(secret), 0700))
		f, e := os.OpenFile(secret, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		must(e)
		_, e = f.Write(key.Seed())
		must(e)
		must(f.Close())
		must(os.WriteFile(public, []byte(hex.EncodeToString(pub)+"\n"), 0644))
		return
	}
	if len(os.Args) != 3 {
		must(fmt.Errorf("usage: twinrelease init | BUILD_DIR OUTPUT_DIR"))
	}
	src, dst := os.Args[1], os.Args[2]
	seed := read(secret)
	if len(seed) != ed25519.SeedSize {
		must(fmt.Errorf("invalid key"))
	}
	key := ed25519.NewKeyFromSeed(seed)
	if hex.EncodeToString(key.Public().(ed25519.PublicKey)) != strings.TrimSpace(string(read(public))) {
		must(fmt.Errorf("signing key mismatch"))
	}
	plist := read(filepath.Join(src, "TwinFlow.app/Contents/Info.plist"))
	if !bytes.Contains(plist, []byte("<key>CFBundleShortVersionString</key><string>"+updater.Version+"</string>")) {
		must(fmt.Errorf("version mismatch"))
	}
	var files []string
	for _, p := range updater.MacFiles {
		files = append(files, "TwinFlow.app/"+p)
	}
	mac := archive(src, files)
	win := archive(src, []string{"TwinFlow.exe"})
	r := updater.Release{Version: updater.Version, Mac: updater.Digest(mac), Windows: updater.Digest(win)}
	must(os.MkdirAll(dst, 0700))
	for name, data := range map[string][]byte{"mac.zip": mac, "windows.zip": win, "latest.json": updater.Sign(r, key)} {
		if len(data) > updater.MaxArchive {
			must(fmt.Errorf("package too large"))
		}
		must(os.WriteFile(filepath.Join(dst, name), data, 0644))
	}
}
