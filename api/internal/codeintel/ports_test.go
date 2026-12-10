package codeintel

import (
	"errors"
	"testing"
)

// sequence makes portSource return the given ports in turn.
func sequence(t *testing.T, ps ...int) {
	t.Helper()
	old := portSource
	i := 0
	portSource = func() (int, error) {
		p := ps[min(i, len(ps)-1)]
		i++
		return p, nil
	}
	t.Cleanup(func() { portSource = old })
}

func TestReservePort_SkipsHeldPortsAndGetsThemBackWhenReleased(t *testing.T) {
	const a, b = 61001, 61002
	t.Cleanup(func() { releasePort(a); releasePort(b) })

	sequence(t, a, a, b, a)
	first, err := reservePort()
	check(t, err)
	wantEqual(t, "first port", first, a)
	second, err := reservePort() // the source offers a again, which is held
	check(t, err)
	wantEqual(t, "second port", second, b)
	if !portHeld(a) || !portHeld(b) {
		t.Error("reserved ports are not held")
	}

	releasePort(a)
	if portHeld(a) {
		t.Error("a released port is still held")
	}
	third, err := reservePort()
	check(t, err)
	wantEqual(t, "a released port is available again", third, a)
}

func TestReservePort_GivesUpAndReportsSourceErrors(t *testing.T) {
	const a = 61003
	t.Cleanup(func() { releasePort(a) })
	sequence(t, a)
	_, err := reservePort()
	check(t, err)
	_, err = reservePort() // the source keeps offering the held port
	wantErr(t, err, "no free port")

	old := portSource
	t.Cleanup(func() { portSource = old })
	portSource = func() (int, error) { return 0, errors.New("no sockets") }
	_, err = reservePort()
	wantErr(t, err, "no sockets")
}

func TestKernelPort(t *testing.T) {
	p, err := kernelPort()
	check(t, err)
	if p <= 0 {
		t.Errorf("port = %d", p)
	}
}
