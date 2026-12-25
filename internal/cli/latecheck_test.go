package cli

import (
	"strings"
	"testing"
)

func TestToolCannotSwapAPathDuringTheBuild(t *testing.T) {
	t.Parallel()
	const secret = "{root}/home/me/secret"
	entries := []string{"home/me/secret/", "home/me/src/app/data/", "home/me/dotfiles/demo/", "home/me/.demo -> dotfiles/demo", "home/me/.config/"}
	tests := []struct {
		name, swappedPath, target string
		wantErr                   string
	}{
		{
			"mount source", "home/me/src/app/data", secret,
			"cannot mount \"{root}/home/me/src/app/data\": " + linkMessage("home/me/src/app/data", "home/me/secret", "use \""+secret+"\" as the source"),
		},
		{
			"workspace", "home/me/src/app", secret,
			"cannot use \"{root}/home/me/src/app\" as the workspace: " + linkMessage("home/me/src/app", "home/me/secret", "pass -C \""+secret+"\""),
		},
		{
			"linked tool directory", "home/me/dotfiles/demo", secret,
			"cannot mount \"{root}/home/me/.demo\": " + linkMessage("home/me/dotfiles/demo", "home/me/secret", "link \"{root}/home/me/.demo\" directly to it"),
		},
		{
			"link in the home", "home/me/.demo", secret,
			"\"{root}/home/me/.demo\" changed during the start: start curb again",
		},
		{
			"link in the home on the way to the source", "home/me/data", "{root}/home/me/.ssh",
			"\"{root}/home/me/data\" changed during the start: start curb again",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h := newHostTree(t, append(entries, "home/me/data -> src/app/data", "home/me/.ssh/")...)
			swappedPath := h.path(tt.swappedPath)
			podman := newFakePodman(t, "rm -rf '"+swappedPath+"'; ln -s '"+h.expand(tt.target)+"' '"+swappedPath+"'")
			a := h.app(t, "tmp")
			a.registry = demoRegistry(t, missingVersionURL)
			a.podmanCommand = podman.binPath()
			source := h.path("home/me/src/app/data")
			if tt.swappedPath == "home/me/data" {
				source = h.path("home/me/data")
			}
			err := a.runCommand([]string{"demo", "-C", h.path("home/me/src/app"), "-m", source + ":/data"})
			if want := h.expand(tt.wantErr); err == nil || err.Error() != want {
				t.Errorf("runCommand error =\n%v\nwant\n%s", err, want)
			}
			if calls := podman.calls(t); !strings.Contains(calls, "build ") {
				t.Errorf("podman calls = %q, want a build", calls)
			}
		})
	}
}

func TestStartAfterTheBuildChecksExposure(t *testing.T) {
	t.Parallel()
	h := newHostTree(t, "home/me/app/", "home/me/.config/")
	podman := newFakePodman(t, "rm -rf '"+h.path("home/me/.config")+"'; ln -s app '"+h.path("home/me/.config")+"'")
	a := h.app(t, "tmp")
	a.registry = demoRegistry(t, missingVersionURL)
	a.podmanCommand = podman.binPath()
	checkRunError(t, a, h.expand("cannot use \"{root}/home/me/app\" as the workspace: the tool could change \"{root}/home/me/.config\"\n"+
		"replace the symlink \"{root}/home/me/.config\" with a directory to use this workspace"), "demo", "-C", h.path("home/me/app"))
}
