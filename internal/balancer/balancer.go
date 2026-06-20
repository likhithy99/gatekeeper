package balancer

import "fmt"

// Backend identifies a single backend instance.
type Backend struct {
	Addr string
}

// Balancer selects a backend for each incoming request.
type Balancer interface {
	// Next picks the next backend. For tracking strategies it also increments
	// the backend's in-flight count.
	Next() *Backend
	// Done signals that the request to b has finished so in-flight counts can
	// be decremented. No-op for strategies that do not track in-flight calls.
	Done(b *Backend)
}

// New constructs the named load-balancing strategy over the given addresses.
func New(strategy string, addrs []string) (Balancer, error) {
	switch strategy {
	case "round_robin", "":
		return NewRoundRobin(addrs), nil
	case "least_conn":
		return NewLeastConn(addrs), nil
	default:
		return nil, fmt.Errorf("unknown lb strategy %q (want round_robin or least_conn)", strategy)
	}
}
