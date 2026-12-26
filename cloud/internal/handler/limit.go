package handler

import (
	"container/list"
	"sync"
	"time"
)

const maxTracked = 50000

type limitEntry struct {
	key   string
	times []time.Time
	elem  *list.Element
}

type limit struct {
	n      int
	window time.Duration

	mu        sync.Mutex
	seen      map[string]*limitEntry
	order     *list.List
	lastPrune time.Time
}

func newLimit(n int, window time.Duration) *limit {
	return &limit{
		n:      n,
		window: window,
		seen:   map[string]*limitEntry{},
		order:  list.New(),
	}
}

func (l *limit) allow(key string, now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.seen) > 10000 && (l.lastPrune.IsZero() || now.Sub(l.lastPrune) >= l.window) {
		l.prune(now)
	}
	entry, exists := l.seen[key]
	if !exists {
		if l.n <= 0 {
			return false
		}
		l.makeRoom(now)
		entry = &limitEntry{key: key, times: []time.Time{now}}
		entry.elem = l.order.PushBack(entry)
		l.seen[key] = entry
		return true
	}
	recent := entry.times[:0]
	for _, at := range entry.times {
		if now.Sub(at) < l.window {
			recent = append(recent, at)
		}
	}
	if len(recent) >= l.n {
		entry.times = recent
		return false
	}
	entry.times = append(recent, now)
	l.order.MoveToBack(entry.elem)
	return true
}

func (l *limit) makeRoom(now time.Time) {
	if len(l.seen) < maxTracked {
		return
	}
	l.prune(now)
	if len(l.seen) < maxTracked {
		return
	}
	front := l.order.Front()
	if front == nil {
		return
	}
	oldest := front.Value.(*limitEntry)
	l.order.Remove(front)
	delete(l.seen, oldest.key)
}

func (l *limit) prune(now time.Time) {
	for front := l.order.Front(); front != nil; {
		next := front.Next()
		entry := front.Value.(*limitEntry)
		if len(entry.times) > 0 && now.Sub(entry.times[len(entry.times)-1]) < l.window {
			break
		}
		l.order.Remove(front)
		delete(l.seen, entry.key)
		front = next
	}
	l.lastPrune = now
}
