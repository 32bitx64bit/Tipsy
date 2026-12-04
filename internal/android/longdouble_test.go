// Copyright 2026 The Tipsy Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build linux && amd64

package android

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"unsafe"

	"github.com/tipsy-linux/tipsy/internal/loader"
)

// binary128 holds one Android x86-64 long double as {low, high} words.
type binary128 [2]uint64

// openLongDoubleFixture loads a module that imports roundl and llroundl from
// libm.so@LIBC with the Android long double ABI.
func openLongDoubleFixture(t *testing.T) *loader.Module {
	t.Helper()
	requireCCompiler(t)
	dir := t.TempDir()
	path := func(name string) string { return filepath.Join(dir, name) }

	writeFixtureFile(t, path("libm.c"), `
long double roundl(long double x) { return x; }
long long llroundl(long double x) { (void)x; return 0; }
`)
	writeFixtureFile(t, path("libm.map"), "LIBC { global: roundl; llroundl; local: *; };")
	writeFixtureFile(t, path("module.c"), `
typedef long double value __attribute__((aligned(8)));
extern long double roundl(long double);
extern long long llroundl(long double);
void test_roundl(const value *in, value *out) { *out = roundl(*in); }
long long test_llroundl(const value *in) { return llroundl(*in); }
`)
	flags := []string{"-shared", "-fPIC", "-O1", "-nostdlib", "-fno-builtin", "-mlong-double-128"}
	runFixtureCommand(t, "cc", append(flags, path("libm.c"), "-Wl,-soname,libm.so",
		"-Wl,--version-script,"+path("libm.map"), "-o", path("libm.so"))...)
	runFixtureCommand(t, "cc", append(flags, path("module.c"), "-Wl,--no-as-needed",
		"-L"+dir, "-l:libm.so", "-o", path("module.so"))...)

	module, err := loader.Open(path("module.so"), Provider())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := module.Close(); err != nil {
			t.Error(err)
		}
	})
	return module
}

func TestRoundlUsesAndroidLongDoubleABI(t *testing.T) {
	fn, err := openLongDoubleFixture(t).Lookup("test_roundl")
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name     string
		in, want binary128
	}{
		{"0.5", binary128{0, 0x3ffe000000000000}, binary128{0, 0x3fff000000000000}},
		{"2.25", binary128{0, 0x4000200000000000}, binary128{0, 0x4000000000000000}},
		{"2.5", binary128{0, 0x4000400000000000}, binary128{0, 0x4000800000000000}},
		{"-2.5", binary128{0, 0xc000400000000000}, binary128{0, 0xc000800000000000}},
		{"2^100+0.5", binary128{0x800, 0x4063000000000000}, binary128{0x1000, 0x4063000000000000}},
	} {
		t.Run(test.name, func(t *testing.T) {
			var pin runtime.Pinner
			defer pin.Unpin()
			in, out := &binary128{}, &binary128{}
			pin.Pin(in)
			pin.Pin(out)
			*in = test.in
			loader.CallP3(fn, uintptr(unsafe.Pointer(in)), uintptr(unsafe.Pointer(out)), 0)
			if *out != test.want {
				t.Fatalf("roundl = %#x, want %#x", *out, test.want)
			}
		})
	}
}

func TestLlroundlUsesAndroidLongDoubleABI(t *testing.T) {
	fn, err := openLongDoubleFixture(t).Lookup("test_llroundl")
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name string
		in   binary128
		want int64
	}{
		{"0.5", binary128{0, 0x3ffe000000000000}, 1},
		{"2.25", binary128{0, 0x4000200000000000}, 2},
		{"2.5", binary128{0, 0x4000400000000000}, 3},
		{"-2.5", binary128{0, 0xc000400000000000}, -3},
		{"2^62+0.5", binary128{1 << 49, 0x403d000000000000}, 1<<62 + 1},
	} {
		t.Run(test.name, func(t *testing.T) {
			var pin runtime.Pinner
			defer pin.Unpin()
			in := &binary128{}
			pin.Pin(in)
			*in = test.in
			got := loader.CallP8(fn, uintptr(unsafe.Pointer(in)), 0, 0, 0, 0, 0, 0, 0)
			if got != test.want {
				t.Fatalf("llroundl = %d, want %d", got, test.want)
			}
		})
	}
}

func TestPreadChkReadsAtOffset(t *testing.T) {
	fn, err := Provider().(loader.VersionedResolver).LookupVersion("libc.so", "__pread_chk", "LIBC")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "data")
	if err := os.WriteFile(path, []byte("0123456789"), 0o600); err != nil {
		t.Fatal(err)
	}
	file, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()

	var pin runtime.Pinner
	defer pin.Unpin()
	buf := &[8]byte{}
	pin.Pin(buf)
	n := loader.CallP8(fn, file.Fd(), uintptr(unsafe.Pointer(buf)), 4, 3, uintptr(len(buf)), 0, 0, 0)
	if n != 4 || string(buf[:]) != "3456\x00\x00\x00\x00" {
		t.Fatalf("__pread_chk = %d, buffer %q", n, buf[:])
	}
	if pos, err := file.Seek(0, 1); err != nil || pos != 0 {
		t.Fatalf("file position = %d, %v; want 0", pos, err)
	}
}
