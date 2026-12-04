// Copyright 2026 The Tipsy Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build linux && amd64

package android

import (
	"sync"
	"testing"
)

// TestDLErrorConcurrentNoDoubleFree drives setDLError, the C dlerror shim, and
// the exported Go entry point from several goroutines.
func TestDLErrorConcurrentNoDoubleFree(t *testing.T) {
	testDlErrorC() // drop any pending message
	const workers = 8
	const iters = 500
	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			for i := 0; i < iters; i++ {
				switch w % 3 {
				case 0:
					setDLError("dlopen: concurrent.so: not in Android module registry")
				case 1:
					_ = testDlErrorC()
				default:
					_ = testGoDlErrorAndFree()
				}
			}
		}(w)
	}
	wg.Wait()
	setDLError("")
	if got := testDlErrorC(); got != "" {
		t.Fatalf("dlerror still reports %q after clear", got)
	}
}

func TestClientLibraryOpensOnFirstDlopen(t *testing.T) {
	const good, bad = "libtipsyclienttest.so", "libtipsyclientbad.so"
	opens := 0
	RegisterClientLibrary(good, func() (LookupFunc, error) {
		opens++
		return func(sym string) (uintptr, error) {
			if sym != "tipsy_client_test" {
				return 0, errMissing
			}
			return 42, nil
		}, nil
	})
	RegisterClientLibrary(bad, func() (LookupFunc, error) { return nil, errMissing })
	if opens != 0 {
		t.Fatal("library opened before dlopen")
	}
	first, second := openRegistered(good), openRegistered("/data/app/lib/"+good)
	if first == nil || first != second || opens != 1 {
		t.Fatalf("handles %p %p after %d opens, want one shared handle and one open", first, second, opens)
	}
	if got := lookupHandle(first, "tipsy_client_test"); got != 42 {
		t.Fatalf("lookupHandle = %d, want 42", got)
	}
	if openRegistered(bad) != nil || getDLError() == "" {
		t.Fatal("a library that failed to load must not produce a handle")
	}
}
