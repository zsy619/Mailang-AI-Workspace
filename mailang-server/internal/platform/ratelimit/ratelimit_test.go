package ratelimit

import (
	"sync"
	"testing"
	"time"
)

func TestBurstThenThrottle(t *testing.T) {
	lim := New(3, 60) // 突发 3，稳态 60/分钟 = 1/秒

	for i := 0; i < 3; i++ {
		if ok, _ := lim.Allow("a"); !ok {
			t.Fatalf("request %d should be allowed within burst", i+1)
		}
	}

	allowed, wait := lim.Allow("a")
	if allowed {
		t.Fatal("4th request should be throttled")
	}
	if wait <= 0 {
		t.Fatal("throttled request should report a retry delay")
	}
}

func TestKeysAreIndependent(t *testing.T) {
	lim := New(1, 60)

	if ok, _ := lim.Allow("a"); !ok {
		t.Fatal("first request for a should pass")
	}
	if ok, _ := lim.Allow("a"); ok {
		t.Fatal("second request for a should be throttled")
	}
	// b 的桶不应被 a 消耗
	if ok, _ := lim.Allow("b"); !ok {
		t.Fatal("key b must have its own bucket")
	}
}

func TestTokensRefill(t *testing.T) {
	// 600/分钟 = 10/秒，等待 150ms 应补出至少 1 个令牌
	lim := New(1, 600)

	if ok, _ := lim.Allow("a"); !ok {
		t.Fatal("first should pass")
	}
	if ok, _ := lim.Allow("a"); ok {
		t.Fatal("should be throttled immediately after burst")
	}

	time.Sleep(150 * time.Millisecond)
	if ok, _ := lim.Allow("a"); !ok {
		t.Fatal("token should have refilled after 150ms")
	}
}

func TestBucketNeverExceedsCapacity(t *testing.T) {
	lim := New(2, 6000)

	lim.Allow("a") // 消耗 1
	time.Sleep(120 * time.Millisecond)
	// 上限是 2：即便补了很多也不能无限放行
	passes := 0
	for i := 0; i < 10; i++ {
		if ok, _ := lim.Allow("a"); ok {
			passes++
		}
	}
	if passes > 2 {
		t.Fatalf("bucket exceeded capacity: %d passes", passes)
	}
}

func TestConcurrentAccessIsSafe(t *testing.T) {
	lim := New(50, 6000)

	var wg sync.WaitGroup
	var mu sync.Mutex
	allowed := 0

	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if ok, _ := lim.Allow("shared"); ok {
				mu.Lock()
				allowed++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()

	if allowed > 50 {
		t.Fatalf("allowed %d requests, capacity is 50", allowed)
	}
	if allowed == 0 {
		t.Fatal("some requests should pass")
	}
}

func TestDefaultsForInvalidInput(t *testing.T) {
	lim := New(0, 0)
	if ok, _ := lim.Allow("a"); !ok {
		t.Fatal("invalid params should fall back to sane defaults, not block everything")
	}
}
