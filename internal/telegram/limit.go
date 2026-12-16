package telegram

import (
	"sync"
	"time"
)

// limiter counts hits per Telegram user in fixed windows.
type limiter struct {
	mu        sync.Mutex
	limit     int
	window    time.Duration
	now       func() time.Time
	hits      map[int64]*hitWindow
	lastSweep time.Time
}

type hitWindow struct {
	start  time.Time
	n      int
	warned bool
}

func newLimiter(limit int, window time.Duration, now func() time.Time) *limiter {
	return &limiter{limit: limit, window: window, now: now, hits: map[int64]*hitWindow{}}
}

// full reports whether key has used up its window, without counting a hit.
func (l *limiter) full(key int64) bool {
	now := l.now()
	l.mu.Lock()
	defer l.mu.Unlock()
	w := l.hits[key]
	return w != nil && now.Sub(w.start) < l.window && w.n >= l.limit
}

// allow counts one hit for key and reports whether it is within the limit.
// Over it, warn is true only the first time in the window, so the bot tells
// the user once instead of answering every extra message.
func (l *limiter) allow(key int64) (ok, warn bool) {
	now := l.now()
	l.mu.Lock()
	defer l.mu.Unlock()
	if now.Sub(l.lastSweep) >= l.window {
		for k, w := range l.hits {
			if now.Sub(w.start) >= l.window {
				delete(l.hits, k)
			}
		}
		l.lastSweep = now
	}
	w := l.hits[key]
	if w == nil || now.Sub(w.start) >= l.window {
		l.hits[key] = &hitWindow{start: now, n: 1}
		return true, false
	}
	if w.n >= l.limit {
		warn = !w.warned
		w.warned = true
		return false, warn
	}
	w.n++
	return true, false
}
