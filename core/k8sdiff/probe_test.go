package k8sdiff

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestTCPProbeShellScript(t *testing.T) {
	cases := []struct {
		name     string
		targetIP string
		port     int
		wantCmd  string
	}{
		{
			name:     "ipv4 port 8080",
			targetIP: "10.244.0.9",
			port:     8080,
			wantCmd:  "nc -z -w 1 10.244.0.9 8080",
		},
		{
			name:     "ipv4 control port",
			targetIP: "10.244.2.15",
			port:     9099,
			wantCmd:  "nc -z -w 1 10.244.2.15 9099",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			script := TCPProbeShellScript(tc.targetIP, tc.port)
			for _, want := range []string{
				"command -v nc",
				"exit 127",
				tc.wantCmd,
				`"$rc" -ge 126`,
				ProbeSentinelOK,
				ProbeSentinelDenied,
			} {
				if !strings.Contains(script, want) {
					t.Errorf("TCPProbeShellScript(%q, %d) missing %q in %q", tc.targetIP, tc.port, want, script)
				}
			}
		})
	}
}

func TestClassifyTCPProbeOutput(t *testing.T) {
	errSPDY := errors.New("spdy dial failed")
	errExit126 := errors.New("command terminated with exit code 126")
	errExit127 := errors.New("command terminated with exit code 127")

	cases := []struct {
		name        string
		stdout      string
		execErr     error
		wantAllowed bool
		wantErr     bool
		wantErrIs   error
	}{
		{
			name:        "allowed sentinel",
			stdout:      ProbeSentinelOK + "\n",
			wantAllowed: true,
		},
		{
			name:        "allowed sentinel with CRLF and surrounding whitespace",
			stdout:      " \t" + ProbeSentinelOK + " \r\n",
			wantAllowed: true,
		},
		{
			name:        "denied sentinel without exec error",
			stdout:      ProbeSentinelDenied + "\n",
			wantAllowed: false,
		},
		{
			name:        "denied sentinel with CRLF and whitespace",
			stdout:      "  " + ProbeSentinelDenied + " \r\n",
			wantAllowed: false,
		},
		{
			name:        "denied sentinel with busybox nc timeout stderr",
			stdout:      "nc: timed out\n" + ProbeSentinelDenied + "\n",
			wantAllowed: false,
		},
		{
			name:        "denied sentinel with busybox nc connection refused stderr",
			stdout:      "nc: can't connect to remote host (10.244.0.9): Connection refused\n" + ProbeSentinelDenied + "\n",
			wantAllowed: false,
		},
		{
			name:    "empty output with nil execErr is infra failure",
			stdout:  "",
			wantErr: true,
		},
		{
			name:    "whitespace only output is infra failure",
			stdout:  "  \t\r\n",
			wantErr: true,
		},
		{
			name:    "timeout text without sentinel is infra failure",
			stdout:  "nc: timed out\n",
			wantErr: true,
		},
		{
			name:    "exec error text without sentinel is infra failure",
			stdout:  "error: unable to upgrade connection: container not found\n",
			wantErr: true,
		},
		{
			name:    "shell missing nc text without sentinel is infra failure",
			stdout:  "sh: 1: nc: not found\n",
			wantErr: true,
		},
		{
			name:      "execErr SPDY failure fails loudly",
			stdout:    "",
			execErr:   errSPDY,
			wantErr:   true,
			wantErrIs: errSPDY,
		},
		{
			name:      "execErr exit 126 fails loudly",
			stdout:    "",
			execErr:   errExit126,
			wantErr:   true,
			wantErrIs: errExit126,
		},
		{
			name:      "execErr exit 127 fails loudly",
			stdout:    "",
			execErr:   errExit127,
			wantErr:   true,
			wantErrIs: errExit127,
		},
		{
			name:      "execErr context canceled fails loudly",
			stdout:    "",
			execErr:   context.Canceled,
			wantErr:   true,
			wantErrIs: context.Canceled,
		},
		{
			name:      "execErr context deadline exceeded fails loudly",
			stdout:    ProbeSentinelDenied + "\n",
			execErr:   context.DeadlineExceeded,
			wantErr:   true,
			wantErrIs: context.DeadlineExceeded,
		},
		{
			name:      "execErr overrides ok sentinel",
			stdout:    ProbeSentinelOK + "\n",
			execErr:   errSPDY,
			wantErr:   true,
			wantErrIs: errSPDY,
		},
		{
			name:    "conflicting sentinels ok then denied fails loudly",
			stdout:  ProbeSentinelOK + "\n" + ProbeSentinelDenied + "\n",
			wantErr: true,
		},
		{
			name:    "conflicting sentinels denied then ok fails loudly",
			stdout:  ProbeSentinelDenied + "\n" + ProbeSentinelOK + "\n",
			wantErr: true,
		},
		{
			name:    "repeated ok sentinel fails loudly",
			stdout:  ProbeSentinelOK + "\n" + ProbeSentinelOK + "\n",
			wantErr: true,
		},
		{
			name:    "repeated denied sentinel fails loudly",
			stdout:  ProbeSentinelDenied + "\n" + ProbeSentinelDenied + "\n",
			wantErr: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ClassifyTCPProbeOutput(tc.stdout, tc.execErr)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("ClassifyTCPProbeOutput() = (%v, nil), want (false, error)", got)
				}
				if got {
					t.Fatalf("ClassifyTCPProbeOutput() = (true, %v), want allowed=false on error", err)
				}
				if tc.wantErrIs != nil && !errors.Is(err, tc.wantErrIs) {
					t.Fatalf("ClassifyTCPProbeOutput() error = %v, want errors.Is(_, %v)", err, tc.wantErrIs)
				}
				return
			}
			if err != nil {
				t.Fatalf("ClassifyTCPProbeOutput() unexpected error = %v", err)
			}
			if got != tc.wantAllowed {
				t.Fatalf("ClassifyTCPProbeOutput() = %v, want %v", got, tc.wantAllowed)
			}
		})
	}
}

func TestTCPEchoProbeShellScript(t *testing.T) {
	cases := []struct {
		name     string
		targetIP string
		port     int
		wantCmd  string
	}{
		{
			name:     "ipv4 port 8080",
			targetIP: "10.244.0.9",
			port:     8080,
			wantCmd:  "nc -w 2 10.244.0.9 8080",
		},
		{
			name:     "ipv4 custom port",
			targetIP: "10.244.2.15",
			port:     9001,
			wantCmd:  "nc -w 2 10.244.2.15 9001",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			script := TCPEchoProbeShellScript(tc.targetIP, tc.port)
			for _, want := range []string{
				"command -v nc",
				"exit 127",
				tc.wantCmd,
				`"$rc" -ge 126`,
				ProbeSentinelOK,
				ProbeSentinelEnd,
				ProbeSentinelDenied,
			} {
				if !strings.Contains(script, want) {
					t.Errorf("TCPEchoProbeShellScript(%q, %d) missing %q in %q", tc.targetIP, tc.port, want, script)
				}
			}
			if strings.Contains(script, "nc -z") {
				t.Errorf("TCPEchoProbeShellScript(%q, %d) must read echo payload rather than using -z: %q", tc.targetIP, tc.port, script)
			}
		})
	}
}

func TestClassifyTCPEchoProbeOutput(t *testing.T) {
	cases := []struct {
		name        string
		stdout      string
		wantSubstr  string
		execErr     error
		wantAllowed bool
		wantErr     bool
	}{
		{
			name:        "connected with exact echo payload",
			stdout:      ProbeSentinelOK + "\nok\n" + ProbeSentinelEnd + "\n",
			wantSubstr:  "ok",
			wantAllowed: true,
		},
		{
			name:        "connected with multiline payload containing substring",
			stdout:      ProbeSentinelOK + "\nheader: test\nbody: echo-ok-123\n" + ProbeSentinelEnd + "\n",
			wantSubstr:  "echo-ok",
			wantAllowed: true,
		},
		{
			name:        "connected with CRLF and surrounding whitespace",
			stdout:      "  " + ProbeSentinelOK + " \r\nreply: ok\r\n " + ProbeSentinelEnd + "\r\n",
			wantSubstr:  "ok",
			wantAllowed: true,
		},
		{
			name:        "denied sentinel without exec error",
			stdout:      ProbeSentinelDenied + "\n",
			wantSubstr:  "ok",
			wantAllowed: false,
		},
		{
			name:        "denied sentinel with CRLF and whitespace",
			stdout:      " \t" + ProbeSentinelDenied + " \r\n",
			wantSubstr:  "ok",
			wantAllowed: false,
		},
		{
			name:        "connected but partial echo missing expected substring",
			stdout:      ProbeSentinelOK + "\no\n" + ProbeSentinelEnd + "\n",
			wantSubstr:  "ok",
			wantAllowed: false,
		},
		{
			name:        "connected but empty return payload",
			stdout:      ProbeSentinelOK + "\n\n" + ProbeSentinelEnd + "\n",
			wantSubstr:  "ok",
			wantAllowed: false,
		},
		{
			name:       "empty wantSubstr fails loudly",
			stdout:     ProbeSentinelOK + "\nok\n" + ProbeSentinelEnd + "\n",
			wantSubstr: "",
			wantErr:    true,
		},
		{
			name:       "empty output with nil execErr is machinery failure",
			stdout:     "",
			wantSubstr: "ok",
			wantErr:    true,
		},
		{
			name:       "whitespace only output is machinery failure",
			stdout:     "   \n\t\r\n",
			wantSubstr: "ok",
			wantErr:    true,
		},
		{
			name:       "timeout text without sentinel is machinery failure",
			stdout:     "nc: timed out\n",
			wantSubstr: "ok",
			wantErr:    true,
		},
		{
			name:       "exec error text without sentinel is machinery failure",
			stdout:     "error: unable to upgrade connection: container not found\n",
			wantSubstr: "ok",
			wantErr:    true,
		},
		{
			name:       "shell missing nc text without sentinel is machinery failure",
			stdout:     "sh: 1: nc: not found\n",
			wantSubstr: "ok",
			wantErr:    true,
		},
		{
			name:       "execErr with empty output fails loudly",
			stdout:     "",
			wantSubstr: "ok",
			execErr:    errors.New("spdy dial failed"),
			wantErr:    true,
		},
		{
			name:       "execErr exit 127 fails loudly",
			stdout:     "",
			wantSubstr: "ok",
			execErr:    errors.New("command terminated with exit code 127"),
			wantErr:    true,
		},
		{
			name:       "execErr exit 126 fails loudly",
			stdout:     "",
			wantSubstr: "ok",
			execErr:    errors.New("command terminated with exit code 126"),
			wantErr:    true,
		},
		{
			name:       "execErr overrides denied sentinel",
			stdout:     ProbeSentinelDenied + "\n",
			wantSubstr: "ok",
			execErr:    context.DeadlineExceeded,
			wantErr:    true,
		},
		{
			name:       "execErr overrides ok sentinel",
			stdout:     ProbeSentinelOK + "\nok\n" + ProbeSentinelEnd + "\n",
			wantSubstr: "ok",
			execErr:    errors.New("exec stream reset"),
			wantErr:    true,
		},
		{
			name:       "missing end sentinel after ok payload is machinery failure",
			stdout:     ProbeSentinelOK + "\nok\n",
			wantSubstr: "ok",
			wantErr:    true,
		},
		{
			name:       "ok followed by denied without end sentinel is machinery failure",
			stdout:     ProbeSentinelOK + "\n" + ProbeSentinelDenied + "\n",
			wantSubstr: "ok",
			wantErr:    true,
		},
		{
			name:       "end sentinel without ok sentinel is machinery failure",
			stdout:     "ok\n" + ProbeSentinelEnd + "\n",
			wantSubstr: "ok",
			wantErr:    true,
		},
		{
			name:       "both sentinels with denied before ok is ambiguous",
			stdout:     ProbeSentinelDenied + "\n" + ProbeSentinelOK + "\nok\n" + ProbeSentinelEnd + "\n",
			wantSubstr: "ok",
			wantErr:    true,
		},
		{
			name:       "both sentinels with ok before denied is ambiguous",
			stdout:     ProbeSentinelOK + "\nok\n" + ProbeSentinelEnd + "\n" + ProbeSentinelDenied + "\n",
			wantSubstr: "ok",
			wantErr:    true,
		},
		{
			name:       "denied sentinel inside ok payload is ambiguous",
			stdout:     ProbeSentinelOK + "\n" + ProbeSentinelDenied + "\n" + ProbeSentinelEnd + "\n",
			wantSubstr: "ok",
			wantErr:    true,
		},
		{
			name:       "repeated ok sentinel with contradicting payload is ambiguous",
			stdout:     ProbeSentinelOK + "\nok\n" + ProbeSentinelEnd + "\n" + ProbeSentinelOK + "\nno\n" + ProbeSentinelEnd + "\n",
			wantSubstr: "ok",
			wantErr:    true,
		},
		{
			name:       "repeated denied sentinel is ambiguous",
			stdout:     ProbeSentinelDenied + "\n" + ProbeSentinelDenied + "\n",
			wantSubstr: "ok",
			wantErr:    true,
		},
		{
			name:       "denied sentinel with exec error text is machinery failure",
			stdout:     "error: unable to upgrade connection: container not found\n" + ProbeSentinelDenied + "\n",
			wantSubstr: "ok",
			wantErr:    true,
		},
		{
			name:       "denied sentinel with timeout text is machinery failure",
			stdout:     "nc: timed out\n" + ProbeSentinelDenied + "\n",
			wantSubstr: "ok",
			wantErr:    true,
		},
		{
			name:       "denied sentinel followed by timeout text is machinery failure",
			stdout:     ProbeSentinelDenied + "\nnc: timed out\n",
			wantSubstr: "ok",
			wantErr:    true,
		},
		{
			name:       "denied sentinel with stray end sentinel is ambiguous",
			stdout:     ProbeSentinelDenied + "\n" + ProbeSentinelEnd + "\n",
			wantSubstr: "ok",
			wantErr:    true,
		},
		{
			name:       "ok sentinel preceded by extraneous error text is ambiguous",
			stdout:     "error: unable to upgrade connection: container not found\n" + ProbeSentinelOK + "\nok\n" + ProbeSentinelEnd + "\n",
			wantSubstr: "ok",
			wantErr:    true,
		},
		{
			name:       "ok sentinel followed by extraneous text after end is ambiguous",
			stdout:     ProbeSentinelOK + "\nok\n" + ProbeSentinelEnd + "\nnc: timed out\n",
			wantSubstr: "ok",
			wantErr:    true,
		},
		{
			name:       "end sentinel before ok sentinel is machinery failure",
			stdout:     ProbeSentinelEnd + "\n" + ProbeSentinelOK + "\nok\n",
			wantSubstr: "ok",
			wantErr:    true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ClassifyTCPEchoProbeOutput(tc.stdout, tc.wantSubstr, tc.execErr)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("ClassifyTCPEchoProbeOutput() = (%v, nil), want (false, error)", got)
				}
				if got {
					t.Fatalf("ClassifyTCPEchoProbeOutput() = (true, %v), want allowed=false on error", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("ClassifyTCPEchoProbeOutput() unexpected error = %v", err)
			}
			if got != tc.wantAllowed {
				t.Fatalf("ClassifyTCPEchoProbeOutput() = %v, want %v", got, tc.wantAllowed)
			}
		})
	}
}
