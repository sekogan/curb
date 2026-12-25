package mount

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func physicalTempDir(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

func mkdir(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(path, 0o755); err != nil {
		t.Fatal(err)
	}
}

func TestParseSpecErrors(t *testing.T) {
	t.Parallel()
	workspaceDir := physicalTempDir(t)
	mkdir(t, filepath.Join(workspaceDir, "data"))
	srcDir := filepath.Join(workspaceDir, "data")
	tests := []struct {
		spec, want string
	}{
		{srcDir + ":/a:/b", "invalid mount spec \"" + srcDir + ":/a:/b\": more than one destination"},
		{srcDir + ":ro:rw", "invalid mount spec \"" + srcDir + ":ro:rw\": more than one mode"},
		{srcDir + ":ro:ro", "invalid mount spec \"" + srcDir + ":ro:ro\": more than one mode"},
		{srcDir + ":rx", "invalid mount spec \"" + srcDir + ":rx\": \"rx\" is neither an absolute DEST nor ro/rw"},
		{srcDir + ":rel/dest", "invalid mount spec \"" + srcDir + ":rel/dest\": \"rel/dest\" is neither an absolute DEST nor ro/rw"},
		{srcDir + "::ro", "invalid mount spec \"" + srcDir + "::ro\": \"\" is neither an absolute DEST nor ro/rw"},
		{"", "invalid mount spec \"\": empty source"},
		{":/dest", "invalid mount spec \":/dest\": empty source"},
		{":ro", "invalid mount spec \":ro\": empty source"},
		{"missing", "mount source \"missing\" does not exist"},
		{"/no/such/path:/dest", "mount source \"/no/such/path\" does not exist"},
	}
	for _, tc := range tests {
		t.Run(tc.spec, func(t *testing.T) {
			t.Parallel()
			_, err := ParseSpec(tc.spec, workspaceDir)
			if err == nil {
				t.Fatalf("ParseSpec(%q) succeeded, want %q", tc.spec, tc.want)
			}
			if err.Error() != tc.want {
				t.Errorf("ParseSpec(%q) error = %q, want %q", tc.spec, err, tc.want)
			}
		})
	}
}

func TestParseSpec(t *testing.T) {
	t.Parallel()
	workspaceDir := physicalTempDir(t)
	dataDir := filepath.Join(workspaceDir, "data")
	mkdir(t, dataDir)
	realDir := filepath.Join(workspaceDir, "real")
	mkdir(t, realDir)
	linkPath := filepath.Join(workspaceDir, "link")
	if err := os.Symlink(realDir, linkPath); err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		spec string
		want Mount
	}{
		{dataDir, Mount{HostPath: dataDir, ContainerPath: dataDir}},
		{dataDir + ":", Mount{HostPath: dataDir, ContainerPath: dataDir}},
		{dataDir + ":rw", Mount{HostPath: dataDir, ContainerPath: dataDir, RW: true}},
		{dataDir + ":ro", Mount{HostPath: dataDir, ContainerPath: dataDir}},
		{dataDir + ":/dest", Mount{HostPath: dataDir, ContainerPath: "/dest"}},
		{dataDir + ":/dest:rw", Mount{HostPath: dataDir, ContainerPath: "/dest", RW: true}},
		{dataDir + ":rw:/dest", Mount{HostPath: dataDir, ContainerPath: "/dest", RW: true}},
		{"data", Mount{HostPath: dataDir, ContainerPath: dataDir}},
		{"./data/../data:/d", Mount{HostPath: dataDir, ContainerPath: "/d"}},
		{linkPath, Mount{HostPath: realDir, ContainerPath: realDir}},
		{"link:/l:rw", Mount{HostPath: realDir, ContainerPath: "/l", RW: true}},
		{dataDir + ":" + workspaceDir + "/sub", Mount{HostPath: dataDir, ContainerPath: workspaceDir + "/sub"}},
		{dataDir + ":" + workspaceDir, Mount{HostPath: dataDir, ContainerPath: workspaceDir}},
		{".", Mount{HostPath: workspaceDir, ContainerPath: workspaceDir}},
	}
	for _, tc := range tests {
		t.Run(tc.spec, func(t *testing.T) {
			t.Parallel()
			tc.want.Relabel = true
			tc.want.SourcePath, _, _ = strings.Cut(tc.spec, ":")
			if !filepath.IsAbs(tc.want.SourcePath) {
				tc.want.SourcePath = filepath.Join(workspaceDir, tc.want.SourcePath)
			}
			m, err := ParseSpec(tc.spec, workspaceDir)
			if err != nil {
				t.Fatalf("ParseSpec(%q): %v", tc.spec, err)
			}
			if m != tc.want {
				t.Errorf("ParseSpec(%q) = %+v, want %+v", tc.spec, m, tc.want)
			}
		})
	}
}

var testProtectedPaths = []string{"/home/u/.gitconfig", "/home/u/.config/git", "/home/u/.claude"}

func TestCheckMountsProtectsPaths(t *testing.T) {
	t.Parallel()
	tests := []struct {
		path, want string
	}{
		{"/", "hides \"/home/u/.gitconfig\""},
		{"/home", "hides \"/home/u/.gitconfig\""},
		{"/home/u", "hides \"/home/u/.gitconfig\""},
		{"/home/u/", "hides \"/home/u/.gitconfig\""},
		{"/home/u/.config", "hides \"/home/u/.config/git\""},
		{"/home/u/.claude", "is a protected path"},
		{"/home/u/.claude/x", "is inside \"/home/u/.claude\""},
		{"/home/u/.config/git/sub", "is inside \"/home/u/.config/git\""},
		{"/usr", "is a protected path"},
		{"/usr/local/src", "is inside the host system path \"/usr\""},
		{"/var", "hides \"/var/lib\""},
		{"/var/lib/x", "is inside the host system path \"/var/lib\""},
		{"/var/cache/x", "is inside the host system path \"/var/cache\""},
		{"/tmp", "is a protected path"},
		{"/var/tmp", "is a protected path"},
		{"/lib64", "is a protected path"},
		{"/proc/1", "is inside the host system path \"/proc\""},
	}
	for _, tc := range tests {
		t.Run(tc.path, func(t *testing.T) {
			t.Parallel()
			want := "cannot use \"" + tc.path + "\" as the workspace: \"" + tc.path + "\" " + tc.want
			err := CheckMounts(nil, tc.path, testProtectedPaths)
			if err == nil || err.Error() != want {
				t.Errorf("CheckMounts(%q) = %v, want %q", tc.path, err, want)
			}
		})
	}
}

func TestCheckMountsAllowsPaths(t *testing.T) {
	t.Parallel()
	for _, path := range []string{
		"/tmp/work", "/var/tmp/work", "/home/u/src", "/home/u/.claude-other", "/usr2",
		"/srv/data", "/home/other", "/var/libx", "/var/log",
	} {
		t.Run(path, func(t *testing.T) {
			t.Parallel()
			if err := CheckMounts(nil, path, testProtectedPaths); err != nil {
				t.Errorf("CheckMounts(%q) = %v, want nil", path, err)
			}
		})
	}
}

func TestCheckMountsProtectsSystemPathsWithoutProtected(t *testing.T) {
	t.Parallel()
	if err := CheckMounts(nil, "/etc/ssl", nil); err == nil {
		t.Error("CheckMounts(/etc/ssl) = nil, want an error")
	}
	if err := CheckMounts(nil, "/home/u", nil); err != nil {
		t.Errorf("CheckMounts(/home/u) = %v, want nil", err)
	}
}

func TestCheckMountsErrorOrder(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name, path     string
		protectedPaths []string
		want           string
	}{
		{"protected before system", "/", []string{"/srv/x"}, "hides \"/srv/x\""},
		{"system before temp", "/", nil, "hides \"/bin\""},
		{"system order", "/var", nil, "hides \"/var/lib\""},
		{"inside protected before hidden temp", "/var/tmp", []string{"/var"}, "is inside \"/var\""},
		{"hidden before inside", "/home/u/x", []string{"/home", "/home/u/x/y"}, "hides \"/home/u/x/y\""},
		{"first inside", "/a/b/c", []string{"/a/b", "/a"}, "is inside \"/a/b\""},
		{"parent before equal in list order", "/a/b", []string{"/a/b/c", "/a/b"}, "hides \"/a/b/c\""},
		{"equal before parent in list order", "/a/b", []string{"/a/b", "/a/b/c"}, "is a protected path"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			want := "cannot use \"" + tc.path + "\" as the workspace: \"" + tc.path + "\" " + tc.want
			err := CheckMounts(nil, tc.path, tc.protectedPaths)
			if err == nil || err.Error() != want {
				t.Errorf("CheckMounts(%q, %q) = %v, want %q", tc.path, tc.protectedPaths, err, want)
			}
		})
	}
}

func TestFindHiddenPath(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name, path string
		paths      []string
		want       string
		found      bool
	}{
		{"no paths", "/", nil, "", false},
		{"not found", "/d", []string{"/a/b", "/c"}, "", false},
		{"sibling with prefix", "/a/bx", []string{"/a/b"}, "", false},
		{"equal", "/a/b", []string{"/a/b", "/c"}, "/a/b", true},
		{"equal with trailing slash", "/a/b/", []string{"/a/b"}, "/a/b", true},
		{"parent", "/a", []string{"/c", "/a/b"}, "/a/b", true},
		{"parent with trailing slash", "/a/", []string{"/a/b"}, "/a/b", true},
		{"root", "/", []string{"/a/b", "/c"}, "/a/b", true},
		{"child", "/a/b/x", []string{"/a/b"}, "", false},
		{"parent first in list order", "/a/b", []string{"/a/b/c", "/a/b"}, "/a/b/c", true},
		{"equal first in list order", "/a/b", []string{"/a/b", "/a/b/c"}, "/a/b", true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, found := findHiddenPath(tc.path, tc.paths)
			if got != tc.want || found != tc.found {
				t.Errorf("findHiddenPath(%q, %q) = %q, %v, want %q, %v", tc.path, tc.paths, got, found, tc.want, tc.found)
			}
		})
	}
}

func TestFindContainingPath(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name, path string
		paths      []string
		want       string
		found      bool
	}{
		{"no paths", "/a/b", nil, "", false},
		{"not found", "/d/e", []string{"/a", "/c"}, "", false},
		{"sibling with prefix", "/a/bx/y", []string{"/a/b"}, "", false},
		{"equal", "/a/b", []string{"/a/b"}, "", false},
		{"equal with trailing slash", "/a/b/", []string{"/a/b"}, "/a/b", true},
		{"parent", "/a", []string{"/a/b"}, "", false},
		{"child", "/a/b/x", []string{"/c", "/a/b"}, "/a/b", true},
		{"deep child", "/a/b/x/y", []string{"/a"}, "/a", true},
		{"first in list order", "/a/b/c", []string{"/a/b", "/a"}, "/a/b", true},
		{"other first in list order", "/a/b/c", []string{"/a", "/a/b"}, "/a", true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, found := findContainingPath(tc.path, tc.paths)
			if got != tc.want || found != tc.found {
				t.Errorf("findContainingPath(%q, %q) = %q, %v, want %q, %v", tc.path, tc.paths, got, found, tc.want, tc.found)
			}
		})
	}
}

func TestCheckMountsRefusesWorkspaceDest(t *testing.T) {
	t.Parallel()
	workspaceDir := physicalTempDir(t)
	mkdir(t, filepath.Join(workspaceDir, "data"))
	srcDir := filepath.Join(workspaceDir, "data")
	linkPath := filepath.Join(physicalTempDir(t), "ws")
	if err := os.Symlink(workspaceDir, linkPath); err != nil {
		t.Fatal(err)
	}
	for _, spec := range []string{srcDir + ":" + workspaceDir, srcDir + ":" + workspaceDir + "/", workspaceDir, ".", linkPath} {
		t.Run(spec, func(t *testing.T) {
			t.Parallel()
			m, err := ParseSpec(spec, workspaceDir)
			if err != nil {
				t.Fatal(err)
			}
			want := "cannot mount \"" + m.HostPath + "\" at \"" + workspaceDir + "\": the workspace is mounted there"
			err = CheckMounts([]Mount{m}, workspaceDir, nil)
			if err == nil || err.Error() != want {
				t.Errorf("CheckMounts(%q) error = %v, want %q", spec, err, want)
			}
		})
	}
}

func TestCheckMountsAcceptsExplicitDest(t *testing.T) {
	t.Parallel()
	tests := []Mount{
		{HostPath: "/home/x/bin/mm", ContainerPath: "/usr/local/bin/mm", Relabel: true},
		{HostPath: "/data", ContainerPath: "/etc/data", Relabel: true},
		{HostPath: "/data", ContainerPath: "/var/lib/data", Relabel: true},
		{HostPath: "/data", ContainerPath: "/tmp/data", Relabel: true},
		{HostPath: "/etc", ContainerPath: "/mnt/etc"},
	}
	for _, m := range tests {
		t.Run(m.ContainerPath, func(t *testing.T) {
			t.Parallel()
			if err := CheckMounts([]Mount{m}, "/work", testProtectedPaths); err != nil {
				t.Errorf("CheckMounts(%+v) = %v, want nil", m, err)
			}
		})
	}
}

func TestCheckMountsRefusesExplicitDest(t *testing.T) {
	t.Parallel()
	tests := []struct {
		destPath, want string
	}{
		{"/usr", "\"/usr\" is a protected path"},
		{"/usr/", "\"/usr/\" is a protected path"},
		{"/", "\"/\" hides \"/home/u/.gitconfig\""},
		{"/var", "\"/var\" hides \"/var/lib\""},
		{"/home/u/.claude", "\"/home/u/.claude\" is a protected path"},
		{"/home/u", "\"/home/u\" hides \"/home/u/.gitconfig\""},
		{"/home/u/.claude/x", "\"/home/u/.claude/x\" is inside \"/home/u/.claude\""},
		{"/home/u/.config/git/x", "\"/home/u/.config/git/x\" is inside \"/home/u/.config/git\""},
		{"/tmp", "\"/tmp\" is a protected path"},
	}
	for _, tc := range tests {
		t.Run(tc.destPath, func(t *testing.T) {
			t.Parallel()
			mounts := []Mount{{HostPath: "/data", ContainerPath: tc.destPath}}
			want := "cannot mount \"/data\" at \"" + tc.destPath + "\": " + tc.want
			if err := CheckMounts(mounts, "/work", testProtectedPaths); err == nil || err.Error() != want {
				t.Errorf("CheckMounts(%q) error = %v, want %q", tc.destPath, err, want)
			}
		})
	}
}

func TestCheckMountsRefusesSystemDest(t *testing.T) {
	t.Parallel()
	mounts := []Mount{{HostPath: "/data", ContainerPath: "/", Relabel: true}}
	want := "cannot mount \"/data\" at \"/\": \"/\" hides \"/bin\""
	if err := CheckMounts(mounts, "/work", nil); err == nil || err.Error() != want {
		t.Errorf("CheckMounts error = %v, want %q", err, want)
	}
}

func TestCheckMountsRefusesSystemSource(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		m    Mount
		want string
	}{
		{
			"inside at own path",
			Mount{HostPath: "/usr/lib/foo", ContainerPath: "/usr/lib/foo", Relabel: true},
			"cannot mount \"/usr/lib/foo\": the source \"/usr/lib/foo\" is inside the host system path \"/usr\"",
		},
		{
			"inside at DEST",
			Mount{HostPath: "/usr/lib/foo", ContainerPath: "/data", Relabel: true},
			"cannot mount \"/usr/lib/foo\" at \"/data\": the source \"/usr/lib/foo\" is inside the host system path \"/usr\"",
		},
		{
			"equal at DEST",
			Mount{HostPath: "/etc", ContainerPath: "/mnt/etc", Relabel: true},
			"cannot mount \"/etc\" at \"/mnt/etc\": the source \"/etc\" is a host system path",
		},
		{
			"root at DEST",
			Mount{HostPath: "/", ContainerPath: "/mnt/root", Relabel: true},
			"cannot mount \"/\" at \"/mnt/root\": the source \"/\" contains the host system path \"/bin\"",
		},
		{
			"parent at DEST",
			Mount{HostPath: "/var", ContainerPath: "/x", Relabel: true},
			"cannot mount \"/var\" at \"/x\": the source \"/var\" contains the host system path \"/var/lib\"",
		},
		{
			"config mount",
			Mount{HostPath: "/var/lib/x", ContainerPath: "/x", Relabel: true, ConfigPath: "/work/curb.yaml"},
			"\"/work/curb.yaml\": cannot mount \"/var/lib/x\" at \"/x\": the source \"/var/lib/x\" is inside the host system path \"/var/lib\"",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if err := CheckMounts([]Mount{tc.m}, "/work", testProtectedPaths); err == nil || err.Error() != tc.want {
				t.Errorf("CheckMounts error = %v, want %q", err, tc.want)
			}
		})
	}
}

func TestCheckMountsAllowsHostPaths(t *testing.T) {
	t.Parallel()
	for _, hostPath := range []string{"/usr2/x", "/var/libx", "/var/log/x", "/tmp/x", "/home/x/bin/mm", "/home/x", "/home"} {
		t.Run(hostPath, func(t *testing.T) {
			t.Parallel()
			mounts := []Mount{{HostPath: hostPath, ContainerPath: "/data", Relabel: true}}
			if err := CheckMounts(mounts, "/work", nil); err != nil {
				t.Errorf("CheckMounts(%q) = %v, want nil", hostPath, err)
			}
		})
	}
}

func TestCheckMountsParsedRootSource(t *testing.T) {
	t.Parallel()
	m, err := ParseSpec("/usr/..:/mnt/root", physicalTempDir(t))
	if err != nil {
		t.Fatal(err)
	}
	want := "cannot mount \"/\" at \"/mnt/root\": the source \"/\" contains the host system path \"/bin\""
	if err := CheckMounts([]Mount{m}, "/work", nil); err == nil || err.Error() != want {
		t.Errorf("CheckMounts error = %v, want %q", err, want)
	}
}

func TestCheckMountsAcceptsWorkspaceSource(t *testing.T) {
	t.Parallel()
	workspaceDir := physicalTempDir(t)
	srcPath := filepath.Join(workspaceDir, "bin", "mm")
	mkdir(t, srcPath)
	m, err := ParseSpec(srcPath+":/usr/local/bin/mm", workspaceDir)
	if err != nil {
		t.Fatal(err)
	}
	if err := CheckMounts([]Mount{m}, workspaceDir, testProtectedPaths); err != nil {
		t.Errorf("CheckMounts = %v, want nil", err)
	}
}

func TestCheckMountsNamesHostPath(t *testing.T) {
	t.Parallel()
	mounts := []Mount{
		{HostPath: "/data", ContainerPath: "/data/"},
		{HostPath: "/etc", ContainerPath: "/etc"},
	}
	want := "cannot mount \"/etc\": \"/etc\" is a protected path"
	if err := CheckMounts(mounts, "/work", nil); err == nil || err.Error() != want {
		t.Errorf("CheckMounts error = %v, want %q", err, want)
	}
}

func TestCheckMountsChecksWorkspaceLast(t *testing.T) {
	t.Parallel()
	mounts := []Mount{{HostPath: "/data", ContainerPath: "/data"}}
	want := "cannot use \"/home\" as the workspace: \"/home\" hides \"/home/dev/.gitconfig\""
	if err := CheckMounts(mounts, "/home", []string{"/home/dev/.gitconfig"}); err == nil || err.Error() != want {
		t.Errorf("CheckMounts error = %v, want %q", err, want)
	}
}

func TestCheckMountsNamesConfigPath(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		m    Mount
		want string
	}{
		{
			"config mount",
			Mount{HostPath: "/etc", ContainerPath: "/etc", ConfigPath: "/home/u/.config/curb.yaml"},
			"\"/home/u/.config/curb.yaml\": cannot mount \"/etc\": \"/etc\" is a protected path",
		},
		{
			"config mount at DEST",
			Mount{HostPath: "/data", ContainerPath: "/usr", ConfigPath: "/work/curb.yaml"},
			"\"/work/curb.yaml\": cannot mount \"/data\" at \"/usr\": \"/usr\" is a protected path",
		},
		{
			"config mount at workspace",
			Mount{HostPath: "/data", ContainerPath: "/work", ConfigPath: "/work/curb.yaml"},
			"\"/work/curb.yaml\": cannot mount \"/data\" at \"/work\": the workspace is mounted there",
		},
		{
			"command-line mount",
			Mount{HostPath: "/etc", ContainerPath: "/etc"},
			"cannot mount \"/etc\": \"/etc\" is a protected path",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if err := CheckMounts([]Mount{tc.m}, "/work", nil); err == nil || err.Error() != tc.want {
				t.Errorf("CheckMounts error = %v, want %q", err, tc.want)
			}
		})
	}
}

func TestCheckMountsNamesNoConfigPathForWorkspace(t *testing.T) {
	t.Parallel()
	mounts := []Mount{{HostPath: "/data", ContainerPath: "/data", ConfigPath: "/home/curb.yaml"}}
	want := "cannot use \"/home\" as the workspace: \"/home\" hides \"/home/dev/.gitconfig\""
	if err := CheckMounts(mounts, "/home", []string{"/home/dev/.gitconfig"}); err == nil || err.Error() != want {
		t.Errorf("CheckMounts error = %v, want %q", err, want)
	}
}

func TestCheckMountsConflicts(t *testing.T) {
	t.Parallel()
	const shared, local = "/work/curb.yaml", "/work/curb.local.yaml"
	tests := []struct {
		name   string
		mounts []Mount
		want   string
	}{
		{
			"another mode",
			[]Mount{
				{HostPath: "/data", ContainerPath: "/data", ConfigPath: shared},
				{HostPath: "/data", ContainerPath: "/data", RW: true, ConfigPath: local},
			},
			"\"/work/curb.local.yaml\": cannot mount \"/data\" at \"/data\" as rw: \"/work/curb.yaml\" already mounts \"/data\" there as ro",
		},
		{
			"another source",
			[]Mount{
				{HostPath: "/a", ContainerPath: "/x", ConfigPath: shared},
				{HostPath: "/b", ContainerPath: "/x/", ConfigPath: local},
			},
			"\"/work/curb.local.yaml\": cannot mount \"/b\" at \"/x/\" as ro: \"/work/curb.yaml\" already mounts \"/a\" there as ro",
		},
		{
			"command line after a file",
			[]Mount{
				{HostPath: "/a", ContainerPath: "/x", ConfigPath: shared},
				{HostPath: "/b", ContainerPath: "/x"},
			},
			"cannot mount \"/b\" at \"/x\" as ro: \"/work/curb.yaml\" already mounts \"/a\" there as ro",
		},
		{
			"command line twice",
			[]Mount{
				{HostPath: "/a", ContainerPath: "/x"},
				{HostPath: "/b", ContainerPath: "/x"},
			},
			"cannot mount \"/b\" at \"/x\" as ro: the command line already mounts \"/a\" there as ro",
		},
		{
			"equal mounts",
			[]Mount{
				{HostPath: "/a", ContainerPath: "/x", ConfigPath: shared},
				{HostPath: "/a", ContainerPath: "/x", ConfigPath: local},
			},
			"",
		},
		{
			"one source at two paths",
			[]Mount{
				{HostPath: "/a", ContainerPath: "/x"},
				{HostPath: "/a", ContainerPath: "/y", RW: true},
			},
			"",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := ""
			if err := CheckMounts(tc.mounts, "/work", nil); err != nil {
				got = err.Error()
			}
			if got != tc.want {
				t.Errorf("CheckMounts error = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestParseSpecCleansContainerPath(t *testing.T) {
	t.Parallel()
	workspaceDir := physicalTempDir(t)
	for _, dest := range []string{"/x", "/x/", "//x", "/y/../x"} {
		m, err := ParseSpec(".:"+dest, workspaceDir)
		if err != nil {
			t.Fatal(err)
		}
		if m.ContainerPath != "/x" {
			t.Errorf("ContainerPath of DEST %q = %q, want /x", dest, m.ContainerPath)
		}
	}
}

func TestSelectUntrusted(t *testing.T) {
	t.Parallel()
	a := Mount{HostPath: "/a", ContainerPath: "/x", ConfigPath: "/work/curb.yaml"}
	localA := Mount{HostPath: "/a", ContainerPath: "/x", ConfigPath: "/work/curb.local.yaml"}
	trustedA := Mount{HostPath: "/a", ContainerPath: "/x", TrustedOrigin: true}
	trustedRW := Mount{HostPath: "/a", ContainerPath: "/x", RW: true, TrustedOrigin: true}
	trustedElsewhere := Mount{HostPath: "/a", ContainerPath: "/y", TrustedOrigin: true}
	tests := []struct {
		name         string
		mounts, want []Mount
	}{
		{"no trusted mount", []Mount{a, localA}, []Mount{a, localA}},
		{"equal trusted mount before", []Mount{trustedA, a, localA}, nil},
		{"equal trusted mount after", []Mount{a, trustedA}, nil},
		{"trusted mounts that differ", []Mount{trustedRW, trustedElsewhere, a}, []Mount{a}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := SelectUntrusted(tt.mounts); !slices.Equal(got, tt.want) {
				t.Errorf("SelectUntrusted = %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestRemoveDuplicates(t *testing.T) {
	t.Parallel()
	a := Mount{HostPath: "/a", ContainerPath: "/x", ConfigPath: "/work/curb.yaml"}
	repeatedA := Mount{HostPath: "/a", ContainerPath: "/x", ConfigPath: "/work/curb.local.yaml"}
	b := Mount{HostPath: "/a", ContainerPath: "/y"}
	c := Mount{HostPath: "/a", ContainerPath: "/z", RW: true}
	got := RemoveDuplicates([]Mount{a, b, repeatedA, c, b})
	if want := []Mount{a, b, c}; !slices.Equal(got, want) {
		t.Errorf("RemoveDuplicates = %+v, want %+v", got, want)
	}
}

func TestCheckMountsErrorsEscapePaths(t *testing.T) {
	t.Parallel()
	const hostile = "\x1b[2J\nrun\u202e"
	const escaped = `\x1b[2J\nrun\u202e`
	tests := []struct {
		name         string
		workspaceDir string
		mounts       []Mount
		want         string
	}{
		{
			"protected path", "/work", []Mount{{HostPath: "/" + hostile, ContainerPath: "/p/" + hostile, ConfigPath: "/c" + hostile}},
			`"/c` + escaped + `": cannot mount "/` + escaped + `" at "/p/` + escaped + `": "/p/` + escaped + `" is inside "/p"`,
		},
		{
			"system source", "/work", []Mount{{HostPath: "/usr/" + hostile, ContainerPath: "/x", Relabel: true}},
			`cannot mount "/usr/` + escaped + `" at "/x": the source "/usr/` + escaped + `" is inside the host system path "/usr"`,
		},
		{
			"conflict", "/work", []Mount{{HostPath: "/a" + hostile, ContainerPath: "/x" + hostile, ConfigPath: "/c" + hostile}, {HostPath: "/b", ContainerPath: "/x" + hostile}},
			`cannot mount "/b" at "/x` + escaped + `" as ro: "/c` + escaped + `" already mounts "/a` + escaped + `" there as ro`,
		},
		{
			"workspace destination", "/w" + hostile, []Mount{{HostPath: "/a", ContainerPath: "/w" + hostile}},
			`cannot mount "/a" at "/w` + escaped + `": the workspace is mounted there`,
		},
		{
			"workspace", "/usr/" + hostile, nil,
			`cannot use "/usr/` + escaped + `" as the workspace: "/usr/` + escaped + `" is inside the host system path "/usr"`,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			checkErrorText(t, CheckMounts(tc.mounts, tc.workspaceDir, []string{"/p"}), tc.want)
		})
	}
}
