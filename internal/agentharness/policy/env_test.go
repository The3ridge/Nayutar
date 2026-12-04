package policy

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

func TestNormpath(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"", "."},
		{".", "."},
		{"./a/./b/", "a/b"},
		{"a/b/../c", "a/c"},
		{"../a", "../a"},
		{"../../a/..", "../.."},
		{"/", "/"},
		{"///", "/"},
		{"/a/b/..", "/a"},
		{"/../../a", "/a"},
		{"/a//b/./c/..", "/a/b"},
	}
	for _, tc := range cases {
		if got := normpath(tc.in); got != tc.want {
			t.Errorf("normpath(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestPathHelpers(t *testing.T) {
	t.Run("splitPath", func(t *testing.T) {
		if got := splitPath("/a/./b//c/"); !slices.Equal(got, []string{"a", "b", "c"}) {
			t.Errorf("splitPath = %v", got)
		}
		if got := splitPath("/"); len(got) != 0 {
			t.Errorf("splitPath(/) = %v, want empty", got)
		}
	})

	t.Run("joinPath", func(t *testing.T) {
		if got := joinPath("/", "a"); got != "/a" {
			t.Errorf("joinPath(/, a) = %q", got)
		}
		if got := joinPath("/a", "b"); got != "/a/b" {
			t.Errorf("joinPath(/a, b) = %q", got)
		}
	})

	t.Run("parentDir", func(t *testing.T) {
		cases := [][2]string{
			{"/a/b", "/a"},
			{"/a", "/"},
			{"/", "/"},
			{"a/b", "a"},
			{"a", ""},
			{"", ""},
		}
		for _, tc := range cases {
			if got := parentDir(tc[0]); got != tc[1] {
				t.Errorf("parentDir(%q) = %q, want %q", tc[0], got, tc[1])
			}
		}
	})

	t.Run("inside", func(t *testing.T) {
		cases := []struct {
			target, root string
			want         bool
		}{
			{"/a/b", "/a/b", true},
			{"/a/b/c", "/a/b", true},
			{"/a/bc", "/a/b", false},
			{"/x", "/", true},
			{"rel", "/", false},
		}
		for _, tc := range cases {
			if got := inside(tc.target, tc.root); got != tc.want {
				t.Errorf("inside(%q, %q) = %v, want %v", tc.target, tc.root, got, tc.want)
			}
		}
	})

	t.Run("baseName_and_suffix", func(t *testing.T) {
		if got := baseName("/a/b.txt"); got != "b.txt" {
			t.Errorf("baseName = %q", got)
		}
		if got := baseName("plain"); got != "plain" {
			t.Errorf("baseName = %q", got)
		}
		suffixCases := [][2]string{
			{"a.yaml", ".yaml"},
			{"a.schema.lkal", ".lkal"},
			{".env", ""},
			{".yaml", ""},
			{"trailing.", ""},
			{"noext", ""},
		}
		for _, tc := range suffixCases {
			if got := suffix(tc[0]); got != tc[1] {
				t.Errorf("suffix(%q) = %q, want %q", tc[0], got, tc[1])
			}
		}
	})

	t.Run("pySpace", func(t *testing.T) {
		for _, r := range []rune{' ', '\t', '\n', '\r', '\v', '\f', 0x1c, 0x85, 0xa0, 0x1680, 0x2003, 0x2028, 0x2029, 0x202f, 0x205f, 0x3000} {
			if !pySpace(r) {
				t.Errorf("pySpace(%U) = false, want true", r)
			}
		}
		for _, r := range []rune{'a', '0', '/', '_', '-', '日'} {
			if pySpace(r) {
				t.Errorf("pySpace(%U) = true, want false", r)
			}
		}
	})
}

func TestEnvLexicalAbs(t *testing.T) {
	e := &Env{Cwd: "/work/repo", Home: "/home/alice/"}
	cases := []struct {
		in   string
		want string
	}{
		{"~", "/home/alice"},
		{"~/notes.txt", "/home/alice/notes.txt"},
		{"~bob/notes.txt", "/work/repo/~bob/notes.txt"},
		{"config/dev.lkal", "/work/repo/config/dev.lkal"},
		{"../outside/x.yaml", "/work/outside/x.yaml"},
		{"/abs/./dir/../file", "/abs/file"},
	}
	for _, tc := range cases {
		if got := e.lexicalAbs(tc.in); got != tc.want {
			t.Errorf("lexicalAbs(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}

	rootHome := &Env{Cwd: "/work", Home: "/"}
	if got := rootHome.lexicalAbs("~"); got != "/" {
		t.Errorf("Home=/ lexicalAbs(~) = %q, want /", got)
	}
	noHome := &Env{Cwd: "/work", Home: ""}
	if got := noHome.lexicalAbs("~/x"); got != "/work/~/x" {
		t.Errorf("empty Home lexicalAbs(~/x) = %q, want /work/~/x", got)
	}
}

func TestEnvRealpath(t *testing.T) {
	m := newMemFS()
	m.addFile("/repo/spec/comparator.json", "{}")
	m.addSymlink("/repo/links/rel", "../spec/comparator.json")
	m.addSymlink("/repo/links/abs", "/repo/spec/comparator.json")
	m.addSymlink("/repo/links/dir", "../spec")
	m.addSymlink("/repo/links/dangling", "nowhere")
	m.addSymlink("/repo/links/loop-a", "loop-b")
	m.addSymlink("/repo/links/loop-b", "loop-a")
	m.addSymlink("/repo/links/self", "self")

	e := &Env{Cwd: "/repo", FS: m}

	cases := []struct {
		in      string
		want    string
		wantErr bool
	}{
		{"/", "/", false},
		{"/repo/links/rel", "/repo/spec/comparator.json", false},
		{"/repo/links/abs", "/repo/spec/comparator.json", false},
		{"/repo/links/dir/new-file.lean", "/repo/spec/new-file.lean", false},
		{"/repo/links/dangling", "/repo/links/nowhere", false},
		{"/repo/links/dangling/sub", "/repo/links/nowhere/sub", false},
		{"/repo/links/loop-a", "", true},
		{"/repo/links/loop-a/x", "", true},
		{"/repo/links/self", "", true},
	}
	for _, tc := range cases {
		got, err := e.realpath(tc.in)
		if tc.wantErr {
			if !errors.Is(err, errSymlinkLoop) {
				t.Errorf("realpath(%q): err = %v, want errSymlinkLoop", tc.in, err)
			}
			continue
		}
		if err != nil || got != tc.want {
			t.Errorf("realpath(%q) = (%q, %v), want (%q, nil)", tc.in, got, err, tc.want)
		}
	}
}

func TestEnvNulBytePath(t *testing.T) {
	f := newPolicyFixture()
	f.fs.addSymlink(f.repo+"/links/nul", "../spec/comparator.json\x00")
	e := f.env(f.repo)

	for _, in := range []string{
		f.repo + "/spec/comparator.json\x00",
		f.repo + "/spec\x00/comparator.json",
		f.repo + "/links/nul",
	} {
		if got, err := e.realpath(in); !errors.Is(err, errEmbeddedNul) {
			t.Errorf("realpath(%q) = (%q, %v), want errEmbeddedNul", in, got, err)
		}
	}

	for _, raw := range []string{
		"spec/comparator.json\x00",
		"README.md\x00",
		"links/nul",
	} {
		got := e.CheckEditPath(raw)
		if got == "" || !strings.Contains(got, "could not be safely resolved") {
			t.Errorf("CheckEditPath(%q) = %q, want deny with resolution error", raw, got)
		}
	}
}

func TestEnvRepoRootsAndSpecProject(t *testing.T) {
	m := newMemFS()
	m.addFile("/real/repo/.git/HEAD", "")
	m.addDir("/real/repo/sub/deep")
	m.addSymlink("/alias/repo", "/real/repo")

	e := &Env{Cwd: "/alias/repo/sub/deep", HarnessRoot: "/other/harness", FS: m}
	roots := e.repoRoots()
	if want := []string{"/real/repo", "/other/harness"}; !slices.Equal(roots, want) {
		t.Errorf("repoRoots = %v, want %v", roots, want)
	}

	// HarnessRoot equal to discovered git root is not duplicated.
	eSame := &Env{Cwd: "/real/repo/sub", HarnessRoot: "/real/repo", FS: m}
	if got := eSame.repoRoots(); !slices.Equal(got, []string{"/real/repo"}) {
		t.Errorf("dedup repoRoots = %v, want [/real/repo]", got)
	}

	// Outside any git repository falls back to HarnessRoot only.
	eOut := &Env{Cwd: "/tmp/no-git", HarnessRoot: "/other/harness", FS: m}
	if got := eOut.repoRoots(); !slices.Equal(got, []string{"/other/harness"}) {
		t.Errorf("outside repoRoots = %v, want [/other/harness]", got)
	}

	// hasSpecProject detects any of the four spec markers.
	for _, marker := range specProjectMarkers {
		mm := newMemFS()
		ee := &Env{Cwd: "/r", FS: mm}
		if ee.hasSpecProject("/r") {
			t.Fatalf("empty fs unexpectedly hasSpecProject")
		}
		mm.addFile("/r/"+marker, "")
		if !ee.hasSpecProject("/r") {
			t.Errorf("hasSpecProject = false when %s exists", marker)
		}
	}
}

func TestEnvKisageTrustBoundary(t *testing.T) {
	t.Run("default_path_when_env_unset", func(t *testing.T) {
		m := newMemFS()
		e := &Env{Cwd: "/repo", Home: "/home/u", FS: m}
		got := e.kisageTrustBoundary()
		if want := []string{"/home/u/.config/kisage/nayutar.json"}; !slices.Equal(got, want) {
			t.Errorf("boundary = %v, want %v", got, want)
		}
	})

	t.Run("valid_host_config_extracts_all_paths", func(t *testing.T) {
		m := newMemFS()
		m.addFile("/kisage/host.json", `{
			"storeDirectory": "/state/store",
			"lockDirectory": "/state/locks",
			"resources": [
				{"managementRoot": "/managed", "targetPath": "/managed/dev.lkal"},
				{"managementRoot": "   ", "targetPath": "~/extra.lkal"}
			]
		}`)
		e := &Env{Cwd: "/repo", Home: "/home/u", KisageHostConfig: "/kisage/host.json", FS: m}
		got := e.kisageTrustBoundary()
		want := []string{"/kisage/host.json", "/state/store", "/state/locks", "/managed", "/managed/dev.lkal", "/home/u/extra.lkal"}
		if !slices.Equal(got, want) {
			t.Errorf("boundary = %v, want %v", got, want)
		}
	})

	t.Run("malformed_json_still_protects_host_config", func(t *testing.T) {
		m := newMemFS()
		m.addFile("/kisage/host.json", "{not json")
		e := &Env{Cwd: "/repo", Home: "/home/u", KisageHostConfig: "/kisage/host.json", FS: m}
		got := e.kisageTrustBoundary()
		if want := []string{"/kisage/host.json"}; !slices.Equal(got, want) {
			t.Errorf("boundary = %v, want %v", got, want)
		}
	})

	t.Run("cyclic_host_config_falls_back_to_lexical", func(t *testing.T) {
		m := newMemFS()
		m.addSymlink("/kisage/a", "b")
		m.addSymlink("/kisage/b", "a")
		e := &Env{Cwd: "/repo", Home: "/home/u", KisageHostConfig: "/kisage/a", FS: m}
		got := e.kisageTrustBoundary()
		if want := []string{"/kisage/a"}; !slices.Equal(got, want) {
			t.Errorf("boundary = %v, want %v", got, want)
		}
	})
}

func TestEnvModelClosureCachesPerRoot(t *testing.T) {
	calls := map[string]int{}
	boom := errors.New("boom")
	e := &Env{
		Closure: func(root string) ([]string, error) {
			calls[root]++
			if root == "/bad" {
				return nil, boom
			}
			return []string{"spec/Nayutar/Store.lean"}, nil
		},
	}

	m1, err1 := e.modelClosure("/ok")
	m2, err2 := e.modelClosure("/ok")
	if err1 != nil || err2 != nil || !m1["spec/Nayutar/Store.lean"] || !m2["spec/Nayutar/Store.lean"] {
		t.Fatalf("unexpected ok closure: (%v, %v) / (%v, %v)", m1, err1, m2, err2)
	}
	if calls["/ok"] != 1 {
		t.Errorf("ok Closure called %d times, want 1", calls["/ok"])
	}

	_, bErr1 := e.modelClosure("/bad")
	_, bErr2 := e.modelClosure("/bad")
	if !errors.Is(bErr1, boom) || !errors.Is(bErr2, boom) {
		t.Fatalf("unexpected bad closure errors: %v / %v", bErr1, bErr2)
	}
	if calls["/bad"] != 1 {
		t.Errorf("bad Closure called %d times, want 1", calls["/bad"])
	}
}
