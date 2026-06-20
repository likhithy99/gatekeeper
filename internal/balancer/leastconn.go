package balancer

import (
	"sync"
	"sync/atomic"
)

type lcBackend struct {
	b        *Backend
	inflight atomic.Int64
}

// LeastConn routes each request to the backend with the fewest in-flight calls.
// A mutex makes the read-compare-increment in Next() atomic so concurrent
// callers cannot both pick the same "least busy" backend simultaneously.
type LeastConn struct {
	mu       sync.Mutex
	backends []*lcBackend
	byPtr    map[*Backend]*lcBackend
}

func NewLeastConn(addrs []string) *LeastConn {
	bs := make([]*lcBackend, len(addrs))
	byPtr := make(map[*Backend]*lcBackend, len(addrs))
	for i, a := range addrs {
		b := &Backend{Addr: a}
		lcb := &lcBackend{b: b}
		bs[i] = lcb
		byPtr[b] = lcb
	}
	return &LeastConn{backends: bs, byPtr: byPtr}
}

func (l *LeastConn) Next() *Backend {
	l.mu.Lock()
	defer l.mu.Unlock()

	chosen := l.backends[0]
	for _, b := range l.backends[1:] {
		if b.inflight.Load() < chosen.inflight.Load() {
			chosen = b
		}
	}
	chosen.inflight.Add(1)
	return chosen.b
}

func (l *LeastConn) Done(b *Backend) {
	if lcb, ok := l.byPtr[b]; ok {
		lcb.inflight.Add(-1)
	}
}
