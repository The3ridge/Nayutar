package etcdtest

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestProcStatState(t *testing.T) {
	cases := []struct {
		name  string
		raw   string
		state byte
		ok    bool
	}{
		{name: "stopped", raw: "1234 (etcd) T 1 1234 1234 0 -1\n", state: 'T', ok: true},
		{name: "tracing stop", raw: "1234 (etcd) t 1 1234\n", state: 't', ok: true},
		{name: "running", raw: "1234 (etcd) R 1 1234\n", state: 'R', ok: true},
		{name: "sleeping", raw: "1234 (etcd) S 1 1234\n", state: 'S', ok: true},
		{name: "comm with spaces and parens", raw: "1234 (my (etcd) proc) T 1 2 3\n", state: 'T', ok: true},
		{name: "trailing newline after state", raw: "1234 (etcd) T\n", state: 'T', ok: true},
		{name: "end of buffer after state", raw: "1234 (etcd) T", state: 'T', ok: true},
		{name: "empty", raw: "", ok: false},
		{name: "missing closing paren", raw: "1234 (etcd T 1", ok: false},
		{name: "missing opening paren", raw: "1234 etcd) T 1", ok: false},
		{name: "truncated after paren", raw: "1234 (etcd)", ok: false},
		{name: "missing space after paren", raw: "1234 (etcd)T 1", ok: false},
		{name: "double space missing state", raw: "1234 (etcd)  1", ok: false},
		{name: "multi-char state token", raw: "1234 (etcd) TX 1", ok: false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := procStatState([]byte(tc.raw))
			if ok != tc.ok || got != tc.state {
				t.Fatalf("procStatState(%q) = (%q, %v), want (%q, %v)", tc.raw, got, ok, tc.state, tc.ok)
			}
		})
	}
}

func TestCheckAllThreadsStopped(t *testing.T) {
	const (
		taskDir   = "/proc/100/task"
		leaderTID = "100"
	)

	statPath := func(tid string) string {
		return filepath.Join(taskDir, tid, "stat")
	}

	t.Run("all threads stopped and stable", func(t *testing.T) {
		files := map[string]string{
			statPath("100"): "100 (etcd) T 1 2\n",
			statPath("101"): "101 (etcd) t 1 2\n",
		}
		stopped, _, fatalErr := checkAllThreadsStopped(
			taskDir,
			leaderTID,
			func(string) ([]string, error) { return []string{"100", "101"}, nil },
			func(p string) ([]byte, error) { return []byte(files[p]), nil },
		)
		if fatalErr != nil || !stopped {
			t.Fatalf("got stopped=%v fatalErr=%v, want true, nil", stopped, fatalErr)
		}
	})

	t.Run("one thread still running", func(t *testing.T) {
		files := map[string]string{
			statPath("100"): "100 (etcd) T 1 2\n",
			statPath("101"): "101 (etcd) R 1 2\n",
		}
		stopped, state, fatalErr := checkAllThreadsStopped(
			taskDir,
			leaderTID,
			func(string) ([]string, error) { return []string{"100", "101"}, nil },
			func(p string) ([]byte, error) { return []byte(files[p]), nil },
		)
		if fatalErr != nil || stopped {
			t.Fatalf("got stopped=%v fatalErr=%v, want false, nil", stopped, fatalErr)
		}
		if !strings.Contains(state, "101") || !strings.Contains(state, "'R'") {
			t.Fatalf("lastState = %q, want tid 101 and state 'R'", state)
		}
	})

	t.Run("leader zombie fails fast", func(t *testing.T) {
		files := map[string]string{
			statPath("100"): "100 (etcd) Z 1 2\n",
		}
		stopped, _, fatalErr := checkAllThreadsStopped(
			taskDir,
			leaderTID,
			func(string) ([]string, error) { return []string{"100"}, nil },
			func(p string) ([]byte, error) { return []byte(files[p]), nil },
		)
		if stopped || fatalErr == nil {
			t.Fatalf("got stopped=%v fatalErr=%v, want false, non-nil", stopped, fatalErr)
		}
	})

	t.Run("missing task dir fails fast", func(t *testing.T) {
		stopped, _, fatalErr := checkAllThreadsStopped(
			taskDir,
			leaderTID,
			func(string) ([]string, error) { return nil, os.ErrNotExist },
			func(string) ([]byte, error) { return nil, errors.New("unexpected") },
		)
		if stopped || fatalErr == nil {
			t.Fatalf("got stopped=%v fatalErr=%v, want false, non-nil", stopped, fatalErr)
		}
	})

	t.Run("empty task dir retries", func(t *testing.T) {
		stopped, _, fatalErr := checkAllThreadsStopped(
			taskDir,
			leaderTID,
			func(string) ([]string, error) { return nil, nil },
			func(string) ([]byte, error) { return nil, errors.New("unexpected") },
		)
		if stopped || fatalErr != nil {
			t.Fatalf("got stopped=%v fatalErr=%v, want false, nil", stopped, fatalErr)
		}
	})

	t.Run("vanished non-leader thread retries", func(t *testing.T) {
		stopped, _, fatalErr := checkAllThreadsStopped(
			taskDir,
			leaderTID,
			func(string) ([]string, error) { return []string{"100", "101"}, nil },
			func(p string) ([]byte, error) {
				if p == statPath("100") {
					return []byte("100 (etcd) T 1 2\n"), nil
				}
				return nil, os.ErrNotExist
			},
		)
		if stopped || fatalErr != nil {
			t.Fatalf("got stopped=%v fatalErr=%v, want false, nil", stopped, fatalErr)
		}
	})

	t.Run("newly cloned thread detected on second scan", func(t *testing.T) {
		calls := 0
		stopped, _, fatalErr := checkAllThreadsStopped(
			taskDir,
			leaderTID,
			func(string) ([]string, error) {
				calls++
				if calls == 1 {
					return []string{"100"}, nil
				}
				return []string{"100", "102"}, nil
			},
			func(string) ([]byte, error) { return []byte("100 (etcd) T 1 2\n"), nil },
		)
		if stopped || fatalErr != nil {
			t.Fatalf("got stopped=%v fatalErr=%v, want false, nil", stopped, fatalErr)
		}
	})
}
