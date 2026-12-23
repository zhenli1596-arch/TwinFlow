// Package updater verifies TwinFlow releases before touching installed files.
package updater

import (
	"archive/zip"
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

const Version = "0.11.0"
const MaxArchive = 32 << 20

type Release struct {
	Version string
	Mac     string
	Windows string
}
type Envelope struct {
	Payload   []byte
	Signature []byte
}

func Digest(data []byte) string { return fmt.Sprintf("%x", sha256.Sum256(data)) }
func Sign(r Release, k ed25519.PrivateKey) []byte {
	b, _ := json.Marshal(r)
	v, _ := json.Marshal(Envelope{b, ed25519.Sign(k, b)})
	return v
}
func version(v string) (int64, error) {
	pieces := strings.Split(v, ".")
	if len(pieces) != 3 {
		return 0, errors.New("版本号无效")
	}
	var n int64
	for _, part := range pieces {
		x, e := strconv.ParseUint(part, 10, 16)
		if e != nil || strconv.FormatUint(x, 10) != part {
			return 0, errors.New("版本号无效")
		}
		n = n*65536 + int64(x)
	}
	return n, nil
}
func Verify(data []byte, key ed25519.PublicKey, current string) (Release, bool, error) {
	var env Envelope
	var r Release
	if len(key) != ed25519.PublicKeySize || json.Unmarshal(data, &env) != nil || !ed25519.Verify(key, env.Payload, env.Signature) || json.Unmarshal(env.Payload, &r) != nil {
		return r, false, errors.New("更新签名无效")
	}
	for _, hash := range []string{r.Mac, r.Windows} {
		if b, e := hex.DecodeString(hash); e != nil || len(b) != sha256.Size {
			return r, false, errors.New("更新摘要无效")
		}
	}
	latest, e := version(r.Version)
	if e != nil {
		return r, false, e
	}
	local, e := version(current)
	return r, latest > local, e
}

var MacFiles = []string{"Contents/Info.plist", "Contents/MacOS/TwinFlow", "Contents/Resources/TwinFlow.icns", "Contents/_CodeSignature/CodeResources"}

// Extract only the exact files produced by our packager, to a fresh folder
// beside the application. No archive paths, symlinks or tools are executed.
func Stage(data []byte, hash, parent string, mac bool) (path string, err error) {
	if len(data) > MaxArchive || Digest(data) != hash {
		return "", errors.New("安装包校验失败")
	}
	z, e := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if e != nil {
		return "", e
	}
	files := map[string]bool{"TwinFlow.exe": true}
	name := "TwinFlow.exe"
	if mac {
		name = "TwinFlow.app"
		files = map[string]bool{}
		for _, f := range MacFiles {
			files[name+"/"+f] = true
		}
	}
	if len(z.File) != len(files) {
		return "", errors.New("更新包文件数量不符")
	}
	dir, e := os.MkdirTemp(parent, ".TwinFlow-stage-")
	if e != nil {
		return "", e
	}
	defer func() {
		if err != nil {
			os.RemoveAll(dir)
		}
	}()
	remaining := int64(64 << 20)
	for _, f := range z.File {
		if !files[f.Name] || !f.Mode().IsRegular() || f.UncompressedSize64 == 0 || f.UncompressedSize64 > uint64(remaining) {
			return "", errors.New("更新包文件无效")
		}
		delete(files, f.Name)
		out := filepath.Join(dir, filepath.FromSlash(f.Name))
		if e = os.MkdirAll(filepath.Dir(out), 0755); e != nil {
			return "", e
		}
		in, e := f.Open()
		if e != nil {
			return "", e
		}
		b, e := io.ReadAll(io.LimitReader(in, remaining+1))
		in.Close()
		if e != nil || len(b) == 0 || int64(len(b)) > remaining {
			return "", errors.New("安装包损坏")
		}
		remaining -= int64(len(b))
		mode := os.FileMode(0644)
		if f.Name == "TwinFlow.exe" || f.Name == "TwinFlow.app/Contents/MacOS/TwinFlow" {
			mode = 0755
		}
		if e = os.WriteFile(out, b, mode); e != nil {
			return "", e
		}
	}
	return filepath.Join(dir, name), nil
}

// Retain one previous application. Never overwrite an unrelated backup.
func Replace(current, next string) error {
	parent := filepath.Dir(current)
	if filepath.Base(current) != filepath.Base(next) || filepath.Dir(filepath.Dir(next)) != parent {
		return errors.New("安装目录不匹配")
	}
	info, e := os.Lstat(current)
	if e != nil || info.Mode()&os.ModeSymlink != 0 {
		return errors.New("请从原始应用目录更新")
	}
	backup, e := os.MkdirTemp(parent, backupPrefix)
	if e != nil {
		return e
	}
	old := filepath.Join(backup, filepath.Base(current))
	if e = os.Rename(current, old); e != nil {
		os.Remove(backup)
		return e
	}
	if e = os.Rename(next, current); e != nil {
		if restore := os.Rename(old, current); restore != nil {
			return fmt.Errorf("自动恢复失败，原版保存在 %s", old)
		}
		os.Remove(backup)
		return e
	}
	recordInstall(old, current)
	return nil
}
