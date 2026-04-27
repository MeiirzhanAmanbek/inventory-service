package main

import (
	"sync"
	"sync/atomic"
	"testing"
)

func TestGetStock_Basic(t *testing.T) {
	svc := NewSafeInventoryService(map[string]*Product{
		"p1": {ID: "p1", Name: "Widget", Stock: 50},
	})

	if got := svc.GetStock("p1"); got != 50 {
		t.Errorf("GetStock = %d, want 50", got)
	}
	if got := svc.GetStock("missing"); got != 0 {
		t.Errorf("GetStock(missing) = %d, want 0", got)
	}
}

func TestReserve_Basic(t *testing.T) {
	svc := NewSafeInventoryService(map[string]*Product{
		"p1": {ID: "p1", Name: "Widget", Stock: 10},
	})

	if err := svc.Reserve("p1", 5); err != nil {
		t.Fatalf("Reserve failed: %v", err)
	}
	if got := svc.GetStock("p1"); got != 5 {
		t.Errorf("stock after reserve = %d, want 5", got)
	}

	if err := svc.Reserve("p1", 10); err != ErrInsufficientStock {
		t.Errorf("expected ErrInsufficientStock, got %v", err)
	}
	if err := svc.Reserve("nope", 1); err != ErrProductNotFound {
		t.Errorf("expected ErrProductNotFound, got %v", err)
	}
}

// TestReserve_ConcurrentOversell verifies that exactly 100 goroutines succeed
// when 200 goroutines race to reserve 1 unit from a stock of 100.
func TestReserve_ConcurrentOversell(t *testing.T) {
	svc := NewSafeInventoryService(map[string]*Product{
		"p1": {ID: "p1", Name: "Widget", Stock: 100},
	})

	const goroutines = 200
	var wg sync.WaitGroup
	var successCount int64

	wg.Add(goroutines)
	for i := 0; i < goroutines; i++ {
		go func() {
			defer wg.Done()
			if svc.Reserve("p1", 1) == nil {
				atomic.AddInt64(&successCount, 1)
			}
		}()
	}
	wg.Wait()

	if successCount != 100 {
		t.Errorf("exactly 100 reservations should succeed, got %d", successCount)
	}
	if got := svc.GetStock("p1"); got != 0 {
		t.Errorf("remaining stock = %d, want 0", got)
	}
}

// TestReserveMultiple_Atomicity verifies that a failing multi-item reservation
// leaves every product's stock completely unchanged.
func TestReserveMultiple_Atomicity(t *testing.T) {
	svc := NewSafeInventoryService(map[string]*Product{
		"A": {ID: "A", Name: "Product A", Stock: 10},
		"B": {ID: "B", Name: "Product B", Stock: 5},
	})

	items := []ReserveItem{
		{ProductID: "A", Quantity: 8},
		{ProductID: "B", Quantity: 8}, // B only has 5 — must fail
	}

	err := svc.ReserveMultiple(items)
	if err != ErrInsufficientStock {
		t.Fatalf("expected ErrInsufficientStock, got %v", err)
	}

	if got := svc.GetStock("A"); got != 10 {
		t.Errorf("Product A stock = %d, want 10 (should be unchanged)", got)
	}
	if got := svc.GetStock("B"); got != 5 {
		t.Errorf("Product B stock = %d, want 5 (should be unchanged)", got)
	}
}

// TestReserveMultiple_ConcurrentAtomicity hammers ReserveMultiple concurrently
// to confirm no partial deductions slip through under contention.
func TestReserveMultiple_ConcurrentAtomicity(t *testing.T) {
	svc := NewSafeInventoryService(map[string]*Product{
		"A": {ID: "A", Name: "Product A", Stock: 100},
		"B": {ID: "B", Name: "Product B", Stock: 100},
	})

	const goroutines = 50
	var wg sync.WaitGroup
	var successCount int64

	wg.Add(goroutines)
	for i := 0; i < goroutines; i++ {
		go func() {
			defer wg.Done()
			items := []ReserveItem{
				{ProductID: "A", Quantity: 3},
				{ProductID: "B", Quantity: 3},
			}
			if svc.ReserveMultiple(items) == nil {
				atomic.AddInt64(&successCount, 1)
			}
		}()
	}
	wg.Wait()

	// Each successful reservation deducts 3 from A and 3 from B.
	// Both caps are 100, so at most 33 goroutines can succeed.
	gotA := svc.GetStock("A")
	gotB := svc.GetStock("B")

	expectedDeductionA := int(successCount) * 3
	expectedDeductionB := int(successCount) * 3

	if 100-gotA != expectedDeductionA {
		t.Errorf("Product A deduction mismatch: deducted %d, expected %d", 100-gotA, expectedDeductionA)
	}
	if 100-gotB != expectedDeductionB {
		t.Errorf("Product B deduction mismatch: deducted %d, expected %d", 100-gotB, expectedDeductionB)
	}
}
