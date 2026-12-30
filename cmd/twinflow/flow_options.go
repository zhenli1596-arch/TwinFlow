//go:build flow

package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"twinhi.d/local/internal/clipboard"
)

type localOptions struct {
	Interface      string
	Folders        bool
	MiB            int
	CrossingPaused bool
	GameMode       bool     `json:",omitempty"`
	Games          []string `json:",omitempty"`
}

var optionLock sync.Mutex

func options() localOptions {
	optionLock.Lock()
	defer optionLock.Unlock()
	var opt localOptions
	if p, e := bondPath(); e == nil {
		data, err := os.ReadFile(filepath.Join(filepath.Dir(p), "options.json"))
		if (err != nil && !os.IsNotExist(err)) || (err == nil && json.Unmarshal(data, &opt) != nil) {
			return localOptions{Interface: "?", MiB: 16}
		}
	}
	if opt.MiB != 4 && opt.MiB != 64 {
		opt.MiB = 16
	}
	return opt
}
func saveOptions(opt localOptions) error {
	optionLock.Lock()
	defer optionLock.Unlock()
	p, e := bondPath()
	if e != nil {
		return e
	}
	dir := filepath.Dir(p)
	if e = os.MkdirAll(dir, 0700); e != nil {
		return e
	}
	f, e := os.CreateTemp(dir, ".options-")
	if e != nil {
		return e
	}
	defer os.Remove(f.Name())
	e = json.NewEncoder(f).Encode(opt)
	if err := f.Close(); e == nil {
		e = err
	}
	if e != nil {
		return e
	}
	return os.Rename(f.Name(), filepath.Join(dir, "options.json"))
}

func orderedAdapters(all []lanAdapter, name string) []lanAdapter {
	if name != "" {
		all = slices.DeleteFunc(all, func(n lanAdapter) bool { return n.name != name || n.kind == "" })
		for i := range all {
			all[i].strict = true
		}
	}
	rank := func(kind string) int {
		switch kind {
		case "有线":
			return 0
		case "Wi-Fi":
			return 1
		}
		return 2
	}
	slices.SortStableFunc(all, func(a, b lanAdapter) int { return rank(a.kind) - rank(b.kind) })
	return all
}

type adapterChoice struct{ name, label string }

func adapterChoices(selected string) []adapterChoice {
	result := []adapterChoice{{"", "自动（有线优先）"}}
	seen := map[string]bool{"": true}
	for _, n := range orderedAdapters(adapters(true), "") {
		if !seen[n.name] {
			result = append(result, adapterChoice{n.name, n.label()})
			seen[n.name] = true
		}
	}
	if !seen[selected] {
		result = append(result, adapterChoice{selected, selected + "（不可用）"})
	}
	return result
}
func chooseAdapter(name string) error {
	opt := options()
	if name != "" && !slices.ContainsFunc(adapters(true), func(n lanAdapter) bool { return n.name == name }) {
		return errors.New("网卡不可用")
	}
	opt.Interface = name
	return saveOptions(opt)
}

func packSelection(paths []string, extended bool) []byte {
	opt := options()
	limit := opt.MiB << 20
	if extended {
		return clipboard.PackBatch(paths, limit, opt.Folders)
	}
	data := clipboard.PackFiles(paths)
	if len(data) > limit {
		return nil
	}
	return data
}
