package httpapi

import (
	"sync"
	"time"
)

// Progressive wait after failed sign-ins in a row (SEGURIDAD criteria 1
// and 9). The first failures of a run are free; from then on every failure
// doubles the wait, up to backoffMax.
const (
	backoffBase = time.Minute
	backoffMax  = 15 * time.Minute
	// backoffForget ends a run: a failure this long after the previous one
	// starts counting again from one.
	backoffForget = time.Hour
)

// backoff tracks failures in a row per key (an IP or an account). It only
// knows keys, never whether an account exists, so an unknown account waits
// exactly like a real one.
type backoff struct {
	mu        sync.Mutex
	free      int
	now       func() time.Time
	runs      map[string]*failureRun
	lastSweep time.Time
}

type failureRun struct {
	n    int
	last time.Time
}

func newBackoff(free int, now func() time.Time) *backoff {
	return &backoff{free: max(1, free), now: now, runs: map[string]*failureRun{}}
}

// delay is the wait after n failures in a row.
func (b *backoff) delay(n int) time.Duration {
	if n < b.free {
		return 0
	}
	d := backoffBase
	for i := b.free; i < n && d < backoffMax; i++ {
		d *= 2
	}
	return min(d, backoffMax)
}

// wait returns how long key must still wait before its next attempt.
func (b *backoff) wait(key string) time.Duration {
	now := b.now()
	b.mu.Lock()
	defer b.mu.Unlock()
	r := b.runs[key]
	if r == nil || now.Sub(r.last) >= backoffForget {
		return 0
	}
	return max(0, r.last.Add(b.delay(r.n)).Sub(now))
}

// fail counts one more failure of key.
func (b *backoff) fail(key string) {
	now := b.now()
	b.mu.Lock()
	defer b.mu.Unlock()
	if now.Sub(b.lastSweep) >= backoffForget {
		for k, r := range b.runs {
			if now.Sub(r.last) >= backoffForget {
				delete(b.runs, k)
			}
		}
		b.lastSweep = now
	}
	r := b.runs[key]
	if r == nil || now.Sub(r.last) >= backoffForget {
		r = &failureRun{}
		b.runs[key] = r
	}
	r.n++
	r.last = now
}

// reset forgets the failures of key after a success.
func (b *backoff) reset(key string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	delete(b.runs, key)
}

// waitAny is the longest wait among keys.
func (b *backoff) waitAny(keys ...string) time.Duration {
	var d time.Duration
	for _, k := range keys {
		d = max(d, b.wait(k))
	}
	return d
}

// failAll counts a failure of every key.
func (b *backoff) failAll(keys ...string) {
	for _, k := range keys {
		b.fail(k)
	}
}

// resetAll forgets the failures of every key.
func (b *backoff) resetAll(keys ...string) {
	for _, k := range keys {
		b.reset(k)
	}
}
