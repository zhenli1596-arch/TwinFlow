//go:build flow

package main

import (
	"bytes"
	"context"
	"os"
	"testing"
)

func TestPrivateStorage(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	ctx := context.Background()
	rec := bond{Name: "Windows", Address: "192.168.0.10", Key: bytes.Repeat([]byte{1}, 32)}
	if e := storeBond(ctx, rec); e != nil {
		t.Fatal(e)
	}
	path, _ := bondPath()
	f, e := os.Stat(path)
	if e != nil || f.Mode().Perm() != 0600 {
		t.Fatal("file permission", e)
	}
	other, e := loadBond()
	if e != nil || other.Address != rec.Address || other.Name != rec.Name || !bytes.Equal(other.Key, rec.Key) {
		t.Fatal("trust not restored")
	}
	if other.Clip != clipNew {
		t.Fatal("old pair silently enabled sharing")
	}
	enable := func(b *bond) { b.Clip = clipOn; b.Sizes = calibration{270, 238} }
	if e = changeBond(ctx, rec.Key, enable); e != nil {
		t.Fatal(e)
	}
	if other, e = loadBond(); e != nil || other.Clip != clipOn || other.Sizes != (calibration{270, 238}) {
		t.Fatal("consent not persisted")
	}
	if e = changeBond(ctx, bytes.Repeat([]byte{9}, 32), enable); e == nil {
		t.Fatal("stale peer could update consent")
	}
	if os.WriteFile(path, []byte("bad record"), 0600) != nil {
		t.Fatal("write failed")
	}
	if _, e = loadBond(); e == nil {
		t.Fatal("trusted corrupt key")
	}
	if e = storeBond(ctx, bond{}); e != nil {
		t.Fatal(e)
	}
	if r, e := loadBond(); e != nil || len(r.Key) != 0 {
		t.Fatal("device not forgotten")
	}
	if e = changeBond(ctx, rec.Key, enable); e == nil {
		t.Fatal("forgotten pairing restored")
	}
	rec.Key = bytes.Repeat([]byte{2}, 32)
	if e = storeBond(ctx, rec); e != nil {
		t.Fatal(e)
	}
	if other, e = loadBond(); e != nil || other.Clip != clipNew || other.Sizes != (calibration{}) {
		t.Fatal("new device inherited old permission")
	}
}
