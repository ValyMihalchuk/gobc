// Package models: hand-written oracle stubs (step 5). Channel/mutex-only models of context, sync.Cond and
// sync.WaitGroup with the same API surface the GoKer kernels use, so a channel-aware analyzer (GCatch) can see
// their blocking behaviour. Approximations: WaitGroup ignores counts (each Done releases one Wait), Context ignores
// values and deadlines (WithTimeout/WithDeadline behave like WithCancel plus a timer goroutine).
package models

import (
	"sync"
	"time"
)

// ---- WaitGroup
type WaitGroup struct{ ch chan struct{} }

func (wg *WaitGroup) init() {
	if wg.ch == nil {
		wg.ch = make(chan struct{}, 1024)
	}
}
func (wg *WaitGroup) Add(n int) { wg.init() }
func (wg *WaitGroup) Done()     { wg.init(); wg.ch <- struct{}{} }
func (wg *WaitGroup) Wait()     { wg.init(); <-wg.ch }

// ---- Cond
type Cond struct {
	L  sync.Locker
	ch chan struct{}
}

func NewCond(l sync.Locker) *Cond { return &Cond{L: l, ch: make(chan struct{})} }
func (c *Cond) Wait()             { c.L.Unlock(); <-c.ch; c.L.Lock() }
func (c *Cond) Signal() {
	select {
	case c.ch <- struct{}{}:
	default:
	}
}
func (c *Cond) Broadcast() {
	for {
		select {
		case c.ch <- struct{}{}:
		default:
			return
		}
	}
}

// ---- Context
type Context interface {
	Done() <-chan struct{}
	Err() error
	Deadline() (time.Time, bool)
	Value(key interface{}) interface{}
}
type CancelFunc func()

type ctx struct {
	done   chan struct{}
	parent Context
	once   sync.Once
}

func (c *ctx) Done() <-chan struct{}               { return c.done }
func (c *ctx) Err() error                          { return nil }
func (c *ctx) Deadline() (time.Time, bool)         { return time.Time{}, false }
func (c *ctx) Value(key interface{}) interface{}   { return nil }
func (c *ctx) cancel()                             { c.once.Do(func() { close(c.done) }) }

var Canceled = errorString("context canceled")
var DeadlineExceeded = errorString("context deadline exceeded")

type errorString string

func (e errorString) Error() string { return string(e) }

func Background() Context { return &ctx{done: make(chan struct{})} }
func TODO() Context       { return Background() }

func WithCancel(parent Context) (Context, CancelFunc) {
	c := &ctx{done: make(chan struct{}), parent: parent}
	go func() {
		select {
		case <-parent.Done():
			c.cancel()
		case <-c.done:
		}
	}()
	return c, c.cancel
}
func WithTimeout(parent Context, d time.Duration) (Context, CancelFunc) {
	c, cancel := WithCancel(parent)
	go func() {
		select {
		case <-time.After(d):
			cancel()
		case <-c.Done():
		}
	}()
	return c, cancel
}
func WithDeadline(parent Context, t time.Time) (Context, CancelFunc) { return WithTimeout(parent, time.Until(t)) }
func WithValue(parent Context, key, val interface{}) Context      { return parent }
