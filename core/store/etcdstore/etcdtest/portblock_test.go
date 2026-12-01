//go:build etcd

package etcdtest

import (
	"net"
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"
)

func TestProbedPortsStayFreeWhileProcessesFork(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	stop := make(chan struct{})
	var wg sync.WaitGroup
	defer func() {
		close(stop)
		wg.Wait()
	}()
	for range 4 {
		wg.Go(func() {
			for {
				select {
				case <-stop:
					return
				default:
				}
				cmd := exec.Command(exe, "-test.run=^$")
				if err := startProcess(cmd); err != nil {
					t.Error(err)
					return
				}
				_ = cmd.Process.Kill()
				_ = cmd.Wait()
			}
		})
	}

	for range 300 {
		urls, lock, err := claimPortBlock(3 * Members)
		if err != nil {
			t.Fatal(err)
		}
		for _, u := range urls {
			l, err := net.Listen("tcp", strings.TrimPrefix(u, "http://"))
			if err != nil {
				_ = lock.Close()
				t.Fatalf("bind a probed port: %v", err)
			}
			_ = l.Close()
		}
		_ = lock.Close()
	}
}
