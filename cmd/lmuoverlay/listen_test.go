package main

import (
	"net"
	"testing"
)

func TestListen_FallsBackToFreePort(t *testing.T) {
	first, err := listen("127.0.0.1:0", false)
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close()
	taken := first.Addr().String()

	// The configured port is taken: another one.
	second, err := listen(taken, false)
	if err != nil {
		t.Fatalf("fallback: %v", err)
	}
	defer second.Close()
	if second.Addr().String() == taken {
		t.Errorf("got the taken port %s", taken)
	}

	// Replays never use the configured port, even when it is free.
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	free := ln.Addr().String()
	ln.Close()
	r, err := listen(free, true)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if r.Addr().String() == free {
		t.Errorf("replay took the configured port %s", free)
	}
}
