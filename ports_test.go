package main

import (
	"testing"
)

func TestAllocPort_FirstFree(t *testing.T) {
	used := map[int]bool{7681: true}
	port, err := allocPort(used, 7681, 7683)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if port != 7682 {
		t.Errorf("expected 7682, got %d", port)
	}
}

func TestAllocPort_SkipsUsed(t *testing.T) {
	used := map[int]bool{7681: true, 7682: true}
	port, err := allocPort(used, 7681, 7683)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if port != 7683 {
		t.Errorf("expected 7683, got %d", port)
	}
}

func TestAllocPort_Exhausted(t *testing.T) {
	used := map[int]bool{7681: true, 7682: true, 7683: true}
	_, err := allocPort(used, 7681, 7683)
	if err == nil {
		t.Fatal("expected error for exhausted range, got nil")
	}
}
