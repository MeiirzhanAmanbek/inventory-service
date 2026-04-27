# Race Condition Review

## Race Condition 1: Unprotected Map Read in `GetStock`

- **Code:** `product := s.products[productID]` and `return product.Stock`
- **What happens:** Go's built-in map is not safe for concurrent use. A concurrent write (from `Reserve` or `ReserveMultiple`) while this goroutine reads the map can corrupt the map's internal structure and cause a panic or return garbage data. Even if the map survives, reading `product.Stock` concurrently with a write to the same field is a data race.
- **Production scenario:**
  - Goroutine A calls `Reserve("p1", 5)` and is mid-way through writing to `s.products`.
  - Goroutine B calls `GetStock("p1")` at the same moment.
  - Result: Goroutine B may read a partially-updated or zero value for `Stock`, or the runtime detects the concurrent map read/write and panics.
- **Fix approach:** Acquire `s.mu.RLock()` before reading the map and `s.mu.RUnlock()` after. Multiple readers can hold `RLock` simultaneously without blocking each other.

---

## Race Condition 2: TOCTOU (Check-Then-Act) in `Reserve`

- **Code:**
  ```go
  if product.Stock < quantity { return ErrInsufficientStock }
  product.Stock -= quantity
  ```
- **What happens:** The stock check and the stock deduction are two separate, unprotected operations. Another goroutine can modify `product.Stock` between these two lines, making the check stale by the time the deduction runs.
- **Production scenario:**
  - Product A has 1 unit in stock.
  - Goroutine 1 checks `product.Stock < 1` → false (stock is 1), passes the check.
  - Goroutine 2 checks `product.Stock < 1` → false (stock is still 1), passes the check.
  - Goroutine 1 deducts: `stock = 0`.
  - Goroutine 2 deducts: `stock = -1`.
  - Both goroutines get `nil` (success) even though only 1 unit existed — classic oversell.
- **Fix approach:** Hold a write lock (`s.mu.Lock()`) for the entire check-and-update block so no other goroutine can interleave.

---

## Race Condition 3: Non-Atomic Multi-Step in `ReserveMultiple`

- **Code:**
  ```go
  // Check all first
  for _, item := range items { ... check stock ... }
  // Then reserve all
  for _, item := range items { ... deduct stock ... }
  ```
- **What happens:** There is a window between the validation loop and the deduction loop where another goroutine can reduce stock. The pre-deduction check becomes stale, and the function proceeds to deduct even though the invariant no longer holds. Additionally, neither loop holds any lock, so concurrent map writes can corrupt the map.
- **Production scenario:**
  - Product B has 5 units. Goroutine 1 checks B (5 ≥ 3 → ok). Goroutine 2 also checks B (5 ≥ 3 → ok). Both pass validation.
  - Goroutine 1 deducts B: stock = 2. Goroutine 2 deducts B: stock = -1.
  - Both believe they succeeded; B is now oversold.
- **Fix approach:** Wrap the entire check-then-deduct sequence in a single `s.mu.Lock()` / `s.mu.Unlock()` critical section so validation and application are atomic.

---

## Race Condition 4: Local Mutex in `SafeReserve`

- **Code:** `var mu sync.Mutex` declared inside the function body.
- **What happens:** Every call to `SafeReserve` creates a brand-new, independent `sync.Mutex` on the stack. Each goroutine locks *its own private* mutex — which no other goroutine knows about. The mutex therefore protects nothing: concurrent callers never contend on the same lock object, so they all proceed simultaneously as if no lock existed.
- **Production scenario:**
  - Goroutine 1 calls `SafeReserve("p1", 1)`. It creates `mu₁`, locks it, and proceeds.
  - Goroutine 2 calls `SafeReserve("p1", 1)` at the same time. It creates `mu₂`, locks it, and also proceeds.
  - Both goroutines execute the check-and-deduct concurrently — the same race as Race Condition 2 is fully present despite the apparent locking.
- **Fix approach:** The mutex must be a **shared** field on the struct (e.g., `s.mu sync.Mutex` or `s.mu sync.RWMutex`), not a local variable. Only then do all goroutines contend on the same lock.
