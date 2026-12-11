package codeintel

import (
	"fmt"
	"net"
	"sync"
)

// A port is picked by asking the kernel for a free one and closing it again,
// and Serena binds it seconds later, when Python has started. Two instances
// starting meanwhile could be given the same port, and the slower one's probe
// would reach the faster one's server, which lists the same three tools, and
// pass. So every port is reserved from the moment it is picked until its
// instance is gone or its start has failed, across the whole supervisor.
var ports = struct {
	mu   sync.Mutex
	held map[int]bool
}{held: map[int]bool{}}

// portSource returns a loopback port that is free now; tests replace it.
var portSource = kernelPort

// maxPortTries bounds the picks for a port that is not reserved.
const maxPortTries = 50

func kernelPort() (int, error) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, fmt.Errorf("finding a free port: %w", err)
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port, nil
}

// reservePort returns a free port that no other instance holds, and holds it
// until releasePort.
func reservePort() (int, error) {
	for range maxPortTries {
		p, err := portSource()
		if err != nil {
			return 0, err
		}
		ports.mu.Lock()
		taken := ports.held[p]
		if !taken {
			ports.held[p] = true
		}
		ports.mu.Unlock()
		if !taken {
			return p, nil
		}
	}
	return 0, fmt.Errorf("no free port that is not held by another instance after %d tries", maxPortTries)
}

// releasePort makes the port available to other instances again.
func releasePort(p int) {
	ports.mu.Lock()
	delete(ports.held, p)
	ports.mu.Unlock()
}

// portHeld reports whether the port is reserved.
func portHeld(p int) bool {
	ports.mu.Lock()
	defer ports.mu.Unlock()
	return ports.held[p]
}
