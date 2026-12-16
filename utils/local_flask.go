package utils

import (
	"fmt"
	"net"
	"os"
	"strconv"
	"time"
)

// StopLocalProcess terminates a legacy local runtime OS process by PID.
// Retained so stopping or deleting projects started before the built-in Go
// runtime migration can still clean up old "local:<pid>" processes.
func StopLocalProcess(pid int) error {
	if pid <= 0 {
		return fmt.Errorf("invalid local process id")
	}

	process, err := os.FindProcess(pid)
	if err != nil {
		return fmt.Errorf("failed to find local process %d: %w", pid, err)
	}

	_ = process.Signal(os.Interrupt)
	time.Sleep(700 * time.Millisecond)
	_ = process.Kill()

	return nil
}

// IsTCPPortOpen reports whether a TCP listener accepts connections on host:port.
func IsTCPPortOpen(host string, port uint, timeout time.Duration) bool {
	if port == 0 {
		return false
	}
	address := net.JoinHostPort(host, strconv.Itoa(int(port)))
	conn, err := net.DialTimeout("tcp", address, timeout)
	if err != nil {
		return false
	}
	_ = conn.Close()
	return true
}
