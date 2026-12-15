//go:build flow

package main

import (
	"context"
	"crypto/ed25519"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"time"
	"twinhi.d/local/internal/updater"
)

const updatesURL = "https://github.com/zhenli1596-arch/TwinFlow/releases/latest/download/"

var checking atomic.Bool
var updateHTTP = &http.Client{Timeout: 90 * time.Second, CheckRedirect: func(r *http.Request, via []*http.Request) error {
	host := r.URL.Hostname()
	if len(via) > 5 || r.URL.Scheme != "https" || (host != "github.com" && host != "release-assets.githubusercontent.com" && host != "objects.githubusercontent.com") {
		return http.ErrUseLastResponse
	}
	return nil
}}

func downloadUpdate(ctx context.Context, name string, limit int64) ([]byte, error) {
	req, e := http.NewRequestWithContext(ctx, "GET", updatesURL+name, nil)
	if e != nil {
		return nil, e
	}
	req.Header.Set("User-Agent", "TwinFlow/"+updater.Version)
	req.Header.Set("Cache-Control", "no-cache")
	resp, e := updateHTTP.Do(req)
	if e != nil {
		return nil, errors.New("无法连接 GitHub，请检查网络后重试。")
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case 200:
	case 404:
		return nil, errors.New("更新包还未发布，请稍后重试。")
	default:
		return nil, fmt.Errorf("GitHub 暂不可用（HTTP %d）", resp.StatusCode)
	}
	b, e := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if e != nil || int64(len(b)) > limit {
		return nil, errors.New("下载中断或更新包过大。")
	}
	return b, nil
}

func installUpdate(data []byte, release updater.Release) error {
	app, e := os.Executable()
	if e != nil {
		return e
	}
	app, e = filepath.EvalSymlinks(app)
	if e != nil {
		return e
	}
	mac := runtime.GOOS == "darwin"
	hash := release.Windows
	if mac {
		hash = release.Mac
		if !strings.HasSuffix(app, "/TwinFlow.app/Contents/MacOS/TwinFlow") {
			return errors.New("请从 TwinFlow.app 启动。")
		}
		app = strings.TrimSuffix(app, "/Contents/MacOS/TwinFlow")
	} else if filepath.Base(app) != "TwinFlow.exe" {
		return errors.New("请保留文件名 TwinFlow.exe。")
	}
	next, e := updater.Stage(data, hash, filepath.Dir(app), mac)
	if e != nil {
		return e
	}
	defer os.RemoveAll(filepath.Dir(next))
	if mac {
		if exec.Command("/usr/bin/codesign", "--verify", "--strict", next).Run() != nil {
			return errors.New("Mac 应用签名校验失败。")
		}
		v, e := exec.Command("/usr/bin/plutil", "-extract", "CFBundleShortVersionString", "raw", filepath.Join(next, "Contents", "Info.plist")).Output()
		if e != nil || strings.TrimSpace(string(v)) != release.Version {
			return errors.New("更新包版本不符。")
		}
	}
	return updater.Replace(app, next)
}

func checkUpdates(manual bool) {
	go func() {
		if !manual {
			time.Sleep(8 * time.Second)
		}
		if !checking.CompareAndSwap(false, true) {
			if manual {
				updateAlert("正在检查或下载更新，请稍候。", false)
			}
			return
		}
		defer checking.Store(false)
		err, show := runUpdate(manual)
		if err != nil && (manual || show) {
			updateAlert(err.Error(), false)
		}
	}()
}
func runUpdate(manual bool) (error, bool) {
	key, _ := hex.DecodeString(strings.TrimSpace(updater.PublicHex))
	ctx, cancel := context.WithTimeout(context.Background(), 18*time.Second)
	body, e := downloadUpdate(ctx, "latest.json", 8192)
	cancel()
	if e != nil {
		return e, false
	}
	r, newer, e := updater.Verify(body, ed25519.PublicKey(key), updater.Version)
	if e != nil {
		return e, false
	}
	if !newer {
		if manual {
			updateAlert("当前已是最新版本 "+updater.Version+"。", false)
		}
		return nil, false
	}
	if !updateAlert("发现 TwinFlow "+r.Version+"（当前 "+updater.Version+"）。下载并安装后将退出应用，请重新打开。现在更新吗？", true) {
		return nil, false
	}
	file := "windows.zip"
	if runtime.GOOS == "darwin" {
		file = "mac.zip"
	}
	data, e := downloadUpdate(context.Background(), file, updater.MaxArchive)
	if e != nil {
		return e, true
	}
	if e = installUpdate(data, r); e != nil {
		return fmt.Errorf("更新未完成。%w", e), true
	}
	updateInstalled()
	return nil, false
}
