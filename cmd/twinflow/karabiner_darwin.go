//go:build !flow

package main

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"time"
)

const daemonPath = "/Library/Application Support/org.pqrs/Karabiner-DriverKit-VirtualHIDDevice/Applications/Karabiner-VirtualHIDDevice-Daemon.app/Contents/MacOS/Karabiner-VirtualHIDDevice-Daemon"

type bridgeSink struct {
	macSink
	input io.WriteCloser
	done  chan error
}

func openBridge() (*bridgeSink, error) {
	if _, err := os.Stat(daemonPath); err != nil {
		return nil, fmt.Errorf("未找到 Karabiner 9.0.0 独立驱动服务，未提权、未启动监听。离线测试请使用 --self-test")
	}
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	helper := filepath.Join(filepath.Dir(exe), "TwinHID-Bridge")
	if _, err = os.Stat(helper); err != nil {
		return nil, err
	}
	// Only elevate the fixed local stdio helper. Never pass an address, key
	// or user-supplied command to it. The parent stays unprivileged.
	return startBridge(exec.Command("/usr/bin/sudo", "--", helper))
}
func startBridge(cmd *exec.Cmd) (*bridgeSink, error) {
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		in.Close()
		return nil, err
	}
	cmd.Stderr = os.Stderr
	if err = cmd.Start(); err != nil {
		in.Close()
		out.Close()
		return nil, err
	}
	b := &bridgeSink{input: in, done: make(chan error, 1)}
	readyCh := make(chan bool, 1)
	go func() {
		r := bufio.NewReader(out)
		line, e := r.ReadString('\n')
		readyCh <- e == nil && line == "READY\n"
		io.Copy(io.Discard, r)
		b.done <- cmd.Wait()
	}()
	select {
	case ok := <-readyCh:
		if ok {
			return b, nil
		}
	case <-time.After(90 * time.Second):
	}
	in.Close()
	return nil, fmt.Errorf("Karabiner 未就绪，未开启网络监听")
}
func (b *bridgeSink) report(key bool, data []byte) error {
	p := frame{mouse}
	if key {
		p[0] = keyboard
	}
	if (key && len(data) != 8) || (!key && len(data) != 7) {
		return fmt.Errorf("无效报告长度")
	}
	copy(p[1:], data)
	_, err := b.input.Write(p[:])
	return err
}
func (b *bridgeSink) close() error {
	b.input.Close()
	select {
	case err := <-b.done:
		return err
	case <-time.After(4 * time.Second):
		return fmt.Errorf("无法确认辅助进程已经退出")
	}
}
