package main

import "testing"

func TestTruncate(t *testing.T) {
	if got := truncate("short", 10); got != "short" {
		t.Fatalf("truncate(short) = %q", got)
	}
	// Multi-byte runes must not be cut in the middle.
	got := truncate("héllo wörld", 5)
	if got != "héllo…" {
		t.Fatalf("truncate = %q; want héllo…", got)
	}
}
