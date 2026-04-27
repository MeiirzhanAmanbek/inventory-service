# Answers

## Q1: Why is the local mutex in `SafeReserve` completely useless?

A `sync.Mutex` is just a struct — a value in memory. For a mutex to enforce mutual exclusion, **every goroutine that wants to enter the critical section must lock the exact same mutex instance** (i.e., the same address in memory).

When `var mu sync.Mutex` is declared inside the function body, Go allocates a fresh zero-value `Mutex` on the stack of each call. Goroutine 1 gets its own private `mu₁`; Goroutine 2 gets its own private `mu₂`. Each goroutine locks and unlocks its own mutex without any knowledge of the other. There is zero contention between them, so they all run the check-and-deduct block simultaneously — identical to having no lock at all.

For the mutex to work, it must live in a place shared by all callers: a struct field (`s.mu sync.Mutex`), a package-level variable, or a pointer passed into the function. A local variable can never satisfy this requirement.

---

## Q2: Per-product locks and deadlock in `ReserveMultiple`

If each `Product` carries its own `sync.Mutex` and `ReserveMultiple` locks products one at a time, two goroutines can **deadlock**:

| Time | Goroutine 1 | Goroutine 2 |
|------|-------------|-------------|
| t1   | Lock(A) ✓   |             |
| t2   |             | Lock(B) ✓   |
| t3   | Try Lock(B) — **blocks** | |
| t4   |             | Try Lock(A) — **blocks** |

Both goroutines wait for each other forever — a classic **circular wait** deadlock.

**Prevention strategies:**

1. **Global single lock (chosen in this implementation):** Use one `sync.RWMutex` on the service. `ReserveMultiple` takes a single write lock that covers all products. No ordering is needed, deadlock is impossible.

2. **Consistent lock ordering:** If per-product locks are required for throughput, always acquire them in a deterministic order (e.g., sorted by `ProductID`). Both goroutines will try to lock A before B, so one blocks early and the other completes, eliminating the cycle.

3. **Try-lock with backoff:** Attempt to acquire each lock without blocking (`TryLock`); if any lock fails, release all already-held locks and retry after a random back-off. This avoids deadlock at the cost of complexity.

---

## Q3: Why is the "early-unlock" fix worse than no locks?

```go
s.mu.Lock()
product := s.products[productID]
s.mu.Unlock()          // lock released here

if product.Stock < quantity {   // check happens OUTSIDE the lock
    return ErrInsufficientStock
}

s.mu.Lock()
product.Stock -= quantity       // deduct happens under a NEW lock
s.mu.Unlock()
```

**Why this is worse than no locks at all:**

1. **It creates a false sense of safety.** A reviewer sees `Lock`/`Unlock` pairs and assumes correctness. The bug is subtle and easy to miss.

2. **The TOCTOU race is still fully present.** The check (`product.Stock < quantity`) and the deduction (`product.Stock -= quantity`) are in two separate critical sections separated by an unprotected gap. Another goroutine can deduct stock between them, making the check stale — the exact same oversell race as the original code.

3. **`product` is a stale pointer.** After releasing the first lock, the pointer `product` still points to the struct in the map. Another goroutine can legally delete or replace the entry under `productID` while this goroutine holds no lock. The subsequent `product.Stock -= quantity` then writes to memory that may no longer be referenced by the map — a use-after-logical-free.

4. **The lock buys nothing but overhead.** The only protected operation is reading the pointer from the map. The data race on `product.Stock` is completely unaddressed. In other words, the code pays the synchronization cost without gaining any correctness benefit.

The correct fix is a single, unbroken critical section that covers both the check and the deduction.

---

## Q4: Does a clean `-race` run guarantee race-freedom?

**No.** The Go race detector is a dynamic analysis tool: it instruments memory accesses at runtime and reports races that **actually happen during that specific execution**. It can only flag races on code paths that are exercised by the test.

Limitations:

- **Coverage-dependent:** If a test never triggers the specific goroutine interleaving that causes a race, the race detector will not fire. Races in rarely-taken branches, timing-sensitive paths, or code not covered by tests are invisible to it.
- **Not exhaustive:** The detector observes one execution trace. The enormous space of possible thread schedules is not explored — only what the OS scheduler happened to produce during the run.
- **False negatives under low concurrency:** If tests use too few goroutines or too-predictable timing (e.g., sequential `go` + immediate `Wait()`), the window for interleaving may never open.

A clean `-race` result means "no race was observed in these tests under this schedule." It is necessary but not sufficient evidence of correctness. Static analysis tools (e.g., `go vet`, thread-safety linters) and formal reasoning about the locking protocol are needed to provide stronger guarantees.
