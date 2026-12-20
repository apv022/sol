//go:build linux && !android

package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestScopedForwarding(t *testing.T) {
	dir := t.TempDir()
	rec := filepath.Join(dir, "record")
	paths := [2]string{filepath.Join(dir, "one"), filepath.Join(dir, "two")}
	set := func(v string) {
		for i, p := range paths {
			if e := os.WriteFile(p, []byte{v[i]}, 0600); e != nil {
				t.Fatal(e)
			}
		}
	}
	check := func(v string) {
		t.Helper()
		for i, p := range paths {
			b, e := os.ReadFile(p)
			if e != nil || string(b) != string(v[i]) {
				t.Fatalf("flag %d got %q want %s: %v", i, b, v, e)
			}
		}
	}
	set("00")
	deny := func(p string, b []byte, m os.FileMode) error {
		if p == paths[1] {
			return os.ErrPermission
		}
		return os.WriteFile(p, b, m)
	}
	if forwarding(rec, paths, false, deny) == nil {
		t.Fatal("ignored permission failure")
	}
	check("00")
	for _, v := range []string{"00", "01", "10", "11"} {
		set(v)
		if e := forwarding(rec, paths, false, os.WriteFile); e != nil {
			t.Fatal(e)
		}
		check("11")
		if forwarding(rec, paths, false, os.WriteFile) == nil {
			t.Fatal("replaced restore record")
		}
		if e := forwarding(rec, paths, true, os.WriteFile); e != nil {
			t.Fatal(e)
		}
		check(v)
	}
}
