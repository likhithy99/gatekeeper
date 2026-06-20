package balancer

import "sync/atomic"

// RoundRobin distributes requests evenly across backends in order.
// It uses an atomic counter so concurrent Next() calls are contention-free.
type RoundRobin struct {
	backends []*Backend
	counter  atomic.Uint64
}

func NewRoundRobin(addrs []string) *RoundRobin {
	bs := make([]*Backend, len(addrs))
	for i, a := range addrs {
		bs[i] = &Backend{Addr: a}
	}
	return &RoundRobin{backends: bs}
}

func (r *RoundRobin) Next() *Backend {
	n := r.counter.Add(1) - 1
	return r.backends[n%uint64(len(r.backends))]
}

func (r *RoundRobin) Done(_ *Backend) {}
