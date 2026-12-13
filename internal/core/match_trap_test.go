package core_test

import (
	"errors"
	"testing"
)

const reentranceTrapText = "cannot enter component instance"

func TestMatchesTrapRejectsClosedInstanceForReentranceTrap(t *testing.T) {
	err := errors.New("component instance unusable: component instance closed")
	if matchesTrap(err, reentranceTrapText) {
		t.Fatalf("%q accepted for %q", err, reentranceTrapText)
	}
}

func TestMatchesTrapRejectsUnrelatedPoisonForReentranceTrap(t *testing.T) {
	for _, msg := range []string{
		"component instance unusable: wasm error: integer divide by zero",
		"component instance unusable: wasm error: out of bounds memory access",
		"component instance unusable: realloc return: beyond end of memory",
	} {
		if err := errors.New(msg); matchesTrap(err, reentranceTrapText) {
			t.Errorf("%q accepted for %q", msg, reentranceTrapText)
		}
	}
}

func TestMatchesTrapAcceptsReentranceTrap(t *testing.T) {
	err := errors.New("cannot enter component instance (reentrance trap)")
	if !matchesTrap(err, reentranceTrapText) {
		t.Fatalf("%q rejected for %q", err, reentranceTrapText)
	}
}

func TestMatchesTrapRejectsUnrelatedTrapForUnreachable(t *testing.T) {
	const want = "wasm trap: wasm `unreachable` instruction executed"
	if !matchesTrap(errors.New("wasm error: unreachable\nwasm stack trace:\n\tm.f()"), want) {
		t.Fatal("wazero unreachable trap rejected")
	}
	if matchesTrap(errors.New("wasm error: integer divide by zero"), want) {
		t.Fatal("divide-by-zero trap accepted for unreachable")
	}
	if matchesTrap(errors.New("component instance unusable: wasm error: unreachable"), want) {
		t.Fatal("poisoned-instance error accepted for a fresh unreachable trap")
	}
}
