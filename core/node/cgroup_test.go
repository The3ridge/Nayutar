package node

import (
	"errors"
	"testing"
)

type fakeCgroupProbe struct {
	statfsPath      string
	magic           int64
	statfsErr       error
	controllersPath string
	controllers     []byte
	readErr         error
	readCalled      bool
}

func (f *fakeCgroupProbe) StatfsMagic(path string) (int64, error) {
	f.statfsPath = path
	return f.magic, f.statfsErr
}

func (f *fakeCgroupProbe) ReadControllers(path string) ([]byte, error) {
	f.readCalled = true
	f.controllersPath = path
	return f.controllers, f.readErr
}

func TestCheckCgroupV2(t *testing.T) {
	statfsErr := errors.New("no such file or directory")
	unsupportedErr := errors.New("unsupported platform")
	readErr := errors.New("permission denied")

	cases := []struct {
		name           string
		probe          *fakeCgroupProbe
		wantErr        string
		wantWrappedErr error
		wantReadCalled bool
	}{
		{
			name: "cgroup2_valid",
			probe: &fakeCgroupProbe{
				magic:       0x63677270,
				controllers: []byte("cpu memory\n"),
			},
			wantReadCalled: true,
		},
		{
			name: "hybrid_tmpfs_magic",
			probe: &fakeCgroupProbe{
				magic:       0x01021994,
				controllers: []byte("cpu memory\n"),
			},
			wantErr:        "node: cgroup v2 unified hierarchy required: /sys/fs/cgroup has filesystem magic 0x1021994, want cgroup2 (0x63677270)",
			wantReadCalled: false,
		},
		{
			name: "legacy_cgroup_v1_magic",
			probe: &fakeCgroupProbe{
				magic:       0x27e0eb,
				controllers: []byte("cpu memory\n"),
			},
			wantErr:        "node: cgroup v2 unified hierarchy required: /sys/fs/cgroup has filesystem magic 0x27e0eb, want cgroup2 (0x63677270)",
			wantReadCalled: false,
		},
		{
			name: "statfs_error",
			probe: &fakeCgroupProbe{
				statfsErr: statfsErr,
			},
			wantErr:        "node: cgroup v2 unified hierarchy required: statfs /sys/fs/cgroup: no such file or directory",
			wantWrappedErr: statfsErr,
			wantReadCalled: false,
		},
		{
			name: "unsupported_platform",
			probe: &fakeCgroupProbe{
				statfsErr: unsupportedErr,
			},
			wantErr:        "node: cgroup v2 unified hierarchy required: statfs /sys/fs/cgroup: unsupported platform",
			wantWrappedErr: unsupportedErr,
			wantReadCalled: false,
		},
		{
			name: "controllers_read_error",
			probe: &fakeCgroupProbe{
				magic:   0x63677270,
				readErr: readErr,
			},
			wantErr:        "node: cgroup v2 unified hierarchy required: read /sys/fs/cgroup/cgroup.controllers: permission denied",
			wantWrappedErr: readErr,
			wantReadCalled: true,
		},
		{
			name: "controllers_empty",
			probe: &fakeCgroupProbe{
				magic:       0x63677270,
				controllers: []byte(""),
			},
			wantErr:        "node: cgroup v2 unified hierarchy required: /sys/fs/cgroup/cgroup.controllers is empty",
			wantReadCalled: true,
		},
		{
			name: "controllers_whitespace_only",
			probe: &fakeCgroupProbe{
				magic:       0x63677270,
				controllers: []byte(" \t\r\n "),
			},
			wantErr:        "node: cgroup v2 unified hierarchy required: /sys/fs/cgroup/cgroup.controllers is empty",
			wantReadCalled: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := CheckCgroupV2(tc.probe)
			if tc.probe.statfsPath != DefaultCgroupMount {
				t.Fatalf("StatfsMagic path = %q, want %q", tc.probe.statfsPath, DefaultCgroupMount)
			}
			if tc.probe.readCalled != tc.wantReadCalled {
				t.Fatalf("ReadControllers called = %v, want %v", tc.probe.readCalled, tc.wantReadCalled)
			}
			if tc.wantReadCalled {
				wantPath := DefaultCgroupMount + "/cgroup.controllers"
				if tc.probe.controllersPath != wantPath {
					t.Fatalf("ReadControllers path = %q, want %q", tc.probe.controllersPath, wantPath)
				}
			}
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("CheckCgroupV2() unexpected error: %v", err)
				}
				return
			}
			if err == nil {
				t.Fatalf("CheckCgroupV2() = nil, want %q", tc.wantErr)
			}
			if !errors.Is(err, ErrCgroupV2Required) {
				t.Fatalf("errors.Is(%v, ErrCgroupV2Required) = false, want true", err)
			}
			if tc.wantWrappedErr != nil && !errors.Is(err, tc.wantWrappedErr) {
				t.Fatalf("errors.Is(%v, %v) = false, want true", err, tc.wantWrappedErr)
			}
			if err.Error() != tc.wantErr {
				t.Fatalf("CheckCgroupV2() error = %q, want %q", err.Error(), tc.wantErr)
			}
		})
	}

	t.Run("nil_probe", func(t *testing.T) {
		err := CheckCgroupV2(nil)
		if !errors.Is(err, ErrCgroupV2Required) {
			t.Fatalf("CheckCgroupV2(nil) = %v, want wrapping ErrCgroupV2Required", err)
		}
	})
}
