//go:build !flow

package main

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"os/exec"
	"testing"
)

// Test subprocess never loads a driver, elevates privileges or opens a socket.
func TestPipePeer(t *testing.T) {
	switch os.Getenv("TWIN_TEST_PEER") {
	case "offline":
		fmt.Println("READY")
		p, err := io.ReadAll(os.Stdin)
		want := []byte{3, 17, 0xfe, 0xff, 3, 0, 1, 0, 0, 4, 8, 0, 6, 0, 0, 0, 0, 0}
		want = append(want, 4, 0, 0, 0, 0, 0, 0, 0, 0, 3, 0, 0, 0, 0, 0, 0, 0, 0)
		if err != nil || !bytes.Equal(p, want) {
			t.Fatalf("unexpected packets %x", p)
		}
	case "no-device":
		fmt.Println("FAILED")
	}
}
func TestBridgePackets(t *testing.T) {
	peer := func(mode string) *exec.Cmd {
		c := exec.Command(os.Args[0], "-test.run=^TestPipePeer$")
		c.Env = append(os.Environ(), "TWIN_TEST_PEER="+mode)
		return c
	}
	if _, err := startBridge(peer("no-device")); err == nil {
		t.Fatal("failed peer accepted")
	}
	b, err := startBridge(peer("offline"))
	if err != nil {
		t.Fatal(err)
	}
	if b.report(true, []byte{1}) == nil {
		t.Fatal("bad length")
	}
	var i inputs
	m := i.move(-2, 3, 0x501, 120)
	i.key(91, 2)
	k, _ := i.key(46, 0)
	if err = b.report(false, m[1:8]); err != nil {
		t.Fatal(err)
	}
	if err = b.report(true, k[1:]); err != nil {
		t.Fatal(err)
	}
	if err = release(b); err != nil {
		t.Fatal(err)
	}
	if err = b.close(); err != nil {
		t.Fatal(err)
	}
}
