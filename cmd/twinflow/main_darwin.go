//go:build !flow

package main

import (
	"flag"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
)

func main() {
	probe := flag.Bool("probe", false, "仅验证键鼠设备就绪")
	link := flag.Bool("check-link", false, "仅测试加密连接")
	test := flag.Bool("self-test", false, "离线测试 Karabiner 报告转换")
	native := flag.Bool("apple-hid", false, "使用自行获得 Apple 授权的 IOHIDUserDevice")
	flag.Parse()
	if os.Geteuid() == 0 {
		log.Fatal("请以普通用户运行接收端")
	}
	if flag.NArg() != 0 || (*link && (*test || *native || *probe)) || (*test && (*native || *probe)) {
		flag.Usage()
		os.Exit(2)
	}
	if *link {
		listen(nil)
		return
	}
	if *test {
		exe, e := os.Executable()
		if e != nil {
			log.Fatal(e)
		}
		cmd := exec.Command(filepath.Join(filepath.Dir(exe), "TwinHID-Bridge"), "--self-test")
		cmd.Stdout = os.Stdout
		cmd.Stderr = os.Stderr
		if e = cmd.Run(); e != nil {
			log.Fatal(e)
		}
		return
	}
	if *native {
		s, e := openHID()
		if e != nil {
			log.Fatal(e)
		}
		defer s.close()
		if *probe {
			fmt.Println("HID OK")
			return
		}
		listen(s)
		return
	}
	b, e := openBridge()
	if e != nil {
		log.Fatal(e)
	}
	if *probe {
		if err := b.close(); err != nil {
			log.Fatal(err)
		}
		fmt.Println("Karabiner HID OK")
		return
	}
	finished := make(chan struct{})
	go func() { listen(b); close(finished) }()
	select {
	case <-b.done:
		log.Fatal("Karabiner 连接已关闭，停止接收")
	case <-finished:
		if err := b.close(); err != nil {
			log.Fatal(err)
		}
	}
}
