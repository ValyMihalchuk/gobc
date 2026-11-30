package models

// Behaviour tests for ANY model implementation (oracle or LLM), committed before any LLM call.
import (
	"sync"
	"testing"
	"time"
)

func blocks(f func(), d time.Duration) bool {
	done := make(chan struct{})
	go func() { f(); close(done) }()
	select {
	case <-done:
		return false
	case <-time.After(d):
		return true
	}
}

func TestWaitGroupReleases(t *testing.T) {
	var wg WaitGroup
	wg.Add(1)
	go func() { time.Sleep(10 * time.Millisecond); wg.Done() }()
	if blocks(wg.Wait, time.Second) {
		t.Fatal("Wait did not return after Done")
	}
}

func TestWaitGroupBlocksWithoutDone(t *testing.T) {
	var wg WaitGroup
	wg.Add(1)
	if !blocks(wg.Wait, 100*time.Millisecond) {
		t.Fatal("Wait returned without Done")
	}
}

func TestCondSignal(t *testing.T) {
	var mu sync.Mutex
	c := NewCond(&mu)
	ready := make(chan struct{})
	go func() { mu.Lock(); close(ready); c.Wait(); mu.Unlock() }()
	<-ready
	time.Sleep(10 * time.Millisecond)
	if !blocks(func() {}, 0) { // no-op sanity
	}
	mu.Lock()
	c.Signal()
	mu.Unlock()
	// the waiter must be able to finish: acquire and release the lock again after a short delay
	time.Sleep(20 * time.Millisecond)
	if blocks(func() { mu.Lock(); mu.Unlock() }, time.Second) {
		t.Fatal("lock not available after Signal")
	}
}

func TestCondWaitBlocksWithoutSignal(t *testing.T) {
	var mu sync.Mutex
	c := NewCond(&mu)
	if !blocks(func() { mu.Lock(); c.Wait(); mu.Unlock() }, 100*time.Millisecond) {
		t.Fatal("Cond.Wait returned without Signal")
	}
}

func TestContextCancel(t *testing.T) {
	ctx, cancel := WithCancel(Background())
	if !blocks(func() { <-ctx.Done() }, 50*time.Millisecond) {
		t.Fatal("Done closed before cancel")
	}
	cancel()
	if blocks(func() { <-ctx.Done() }, time.Second) {
		t.Fatal("Done not closed after cancel")
	}
}

func TestContextParentCancel(t *testing.T) {
	p, cancel := WithCancel(Background())
	c, _ := WithCancel(p)
	cancel()
	if blocks(func() { <-c.Done() }, time.Second) {
		t.Fatal("child Done not closed after parent cancel")
	}
}

func TestContextTimeout(t *testing.T) {
	c, _ := WithTimeout(Background(), 20*time.Millisecond)
	if blocks(func() { <-c.Done() }, time.Second) {
		t.Fatal("Done not closed after timeout")
	}
}

func TestBackgroundNeverDone(t *testing.T) {
	if !blocks(func() { <-Background().Done() }, 50*time.Millisecond) {
		t.Fatal("Background().Done() closed")
	}
}
