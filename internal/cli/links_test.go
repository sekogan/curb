package cli

import (
	"strings"
	"testing"
)

const linkOrigin = "a tool in a container may have made this link\n"

// linkMessage returns the end of the error about the link at linkPath, which leads to target.
func linkMessage(linkPath, target, advice string) string {
	return `"{root}/` + linkPath + "\" is a symlink\nit leads to \"{root}/" + target + "\"\n" + linkOrigin + "if the target is right, " + advice
}

func TestStartWithLinks(t *testing.T) {
	t.Parallel()
	const app = "{root}/home/me/src/app"
	tests := []struct {
		name    string
		entries []string
		args    []string
		wantErr string
	}{
		{"no links", []string{"home/me/src/app/data/"}, []string{"-C", app, "-m", "data"}, ""},
		{
			"home on another path", []string{"home -> var/home", "var/home/me/src/app/", "var/home/me/data/", "home/me/.config/curb.yaml = mounts: [~/data]"},
			[]string{"-C", app}, "",
		},
		{
			"home on another disk", []string{"data/me/src/app/", "home/me -> {root}/data/me"},
			[]string{"-C", app}, "",
		},
		{
			"home behind two links", []string{"home -> srv/home", "srv/home -> {root}/export/home", "export/home/me/src/app/", "export/home/me/.config/"},
			[]string{"-C", app}, "",
		},
		{
			"writable directory between two links to the home", []string{"home -> srv/home", "srv/home -> {root}/export/home", "export/home/me/src/app/", "export/home/me/.config/"},
			[]string{"-C", app, "-m", "{root}/srv:/x:rw"},
			"cannot mount \"{root}/srv\" as rw: the tool could change \"{root}/home/me/.config\"",
		},
		{
			"projects on another disk", []string{"mnt/big/src/app/", "home/me/src -> {root}/mnt/big/src"},
			[]string{"-C", app}, "",
		},
		{
			"linked git file and tool directory",
			[]string{"home/me/src/app/", "home/me/dotfiles/gitconfig", "home/me/dotfiles/git/", "home/me/dotfiles/demo/", "home/me/.gitconfig -> dotfiles/gitconfig", "home/me/.config/git -> ../dotfiles/git", "home/me/.demo -> dotfiles/demo"},
			[]string{"-C", app}, "",
		},
		{
			"dotfiles as the workspace", []string{"home/me/dotfiles/gitconfig", "home/me/dotfiles/demo/", "home/me/.gitconfig -> dotfiles/gitconfig", "home/me/.demo -> dotfiles/demo"},
			[]string{"-C", "{root}/home/me/dotfiles"}, "",
		},
		{
			"linked user file", []string{"home/me/src/app/", "home/me/dotfiles/curb.yaml", "home/me/.config/curb.yaml -> ../dotfiles/curb.yaml"},
			[]string{"-C", app}, "",
		},
		{
			"workspace holds the user file", []string{"home/me/dotfiles/curb.yaml", "home/me/.config/curb.yaml -> ../dotfiles/curb.yaml"},
			[]string{"-C", "{root}/home/me/dotfiles"},
			"cannot use \"{root}/home/me/dotfiles\" as the workspace: the tool could change \"{root}/home/me/.config/curb.yaml\"\n" +
				"replace the symlink \"{root}/home/me/.config/curb.yaml\" with a file to use this workspace",
		},
		{
			"linked .config", []string{"home/me/src/app/", "home/me/dotfiles/config/git/", "home/me/.config -> dotfiles/config"},
			[]string{"-C", app}, "",
		},
		{
			"link in a linked .config", []string{"home/me/src/app/", "home/me/dotfiles/config/", "home/me/dotfiles/git/", "home/me/.config -> dotfiles/config", "home/me/dotfiles/config/git -> ../git"},
			[]string{"-C", app}, "",
		},
		{
			"workspace holds .config", []string{"home/me/dotfiles/config/", "home/me/.config -> dotfiles/config"},
			[]string{"-C", "{root}/home/me/dotfiles"},
			"cannot use \"{root}/home/me/dotfiles\" as the workspace: the tool could change \"{root}/home/me/.config\"\n" +
				"replace the symlink \"{root}/home/me/.config\" with a directory to use this workspace",
		},
		{
			"link in the repository", []string{"home/me/src/app/curb.yaml = mounts: [data]", "mnt/data/", "home/me/src/app/data -> {root}/mnt/data"},
			[]string{"-C", app},
			"\"{root}/home/me/src/app/curb.yaml\": cannot mount \"{root}/home/me/src/app/data\": " +
				linkMessage("home/me/src/app/data", "mnt/data", "use \"{root}/mnt/data\" as the source"),
		},
		{
			"one linked project", []string{"home/me/src/", "mnt/ssd/app/", "home/me/src/app -> {root}/mnt/ssd/app"},
			[]string{"-C", app}, "",
		},
		{
			"directory in a linked project", []string{"home/me/src/", "mnt/ssd/app/sub/", "home/me/src/app -> {root}/mnt/ssd/app"},
			[]string{"-C", app + "/sub"}, "",
		},
		{
			"link in the workspace to the workspace", []string{"home/me/src/app/", "home/me/src/app/self -> ."},
			[]string{"-C", app + "/self"},
			"cannot use \"" + app + "/self\" as the workspace: " + linkMessage("home/me/src/app/self", "home/me/src/app", "pass -C \""+app+"\""),
		},
		{
			"link deep in the workspace to the workspace", []string{"home/me/src/app/sub/", "home/me/src/app/sub/up -> .."},
			[]string{"-C", app + "/sub/up"},
			"cannot use \"" + app + "/sub/up\" as the workspace: " + linkMessage("home/me/src/app/sub/up", "home/me/src/app", "pass -C \""+app+"\""),
		},
		{
			"link next to a workspace with the same prefix", []string{"home/me/src/app/", "home/me/src/app-link -> app"},
			[]string{"-C", app + "-link"}, "",
		},
		{
			"link outside the home", []string{"srv/b/", "srv/a -> b"},
			[]string{"-m", "{root}/srv/a"},
			"cannot mount \"{root}/srv/a\": " + linkMessage("srv/a", "srv/b", "use \"{root}/srv/b\" as the source"),
		},
		{
			"link to a link", []string{"mnt/demo/", "home/me/dotfiles/demo -> {root}/mnt/demo", "home/me/.demo -> dotfiles/demo"},
			nil,
			"cannot mount \"{root}/home/me/.demo\": " + linkMessage("home/me/dotfiles/demo", "mnt/demo", "link \"{root}/home/me/.demo\" directly to it"),
		},
		{
			"link deep in the home", []string{"mnt/fonts/", "home/me/.local/share/fonts -> {root}/mnt/fonts", "home/me/.config/curb.yaml = mounts: [~/.local/share/fonts]"},
			nil,
			"\"{root}/home/me/.config/curb.yaml\": cannot mount \"{root}/home/me/.local/share/fonts\": " +
				linkMessage("home/me/.local/share/fonts", "mnt/fonts", "use \"{root}/mnt/fonts\" as the source"),
		},
		{
			"link in .ssh", []string{"mnt/key", "home/me/.ssh/key -> {root}/mnt/key"},
			[]string{"-m", "{root}/home/me/.ssh/key"},
			"cannot mount \"{root}/home/me/.ssh/key\": " + linkMessage("home/me/.ssh/key", "mnt/key", "use \"{root}/mnt/key\" as the source"),
		},
		{
			"colon in a target", []string{"mnt/x:/", "home/me/data -> {root}/mnt/x:"},
			[]string{"-m", "{root}/home/me/data:/data"},
			"cannot mount \"{root}/home/me/data\": podman cannot mount \"{root}/mnt/x:\" because of the colon",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h := newHostTree(t, tt.entries...)
			for _, extraArgs := range [][]string{nil, {"--no-run"}} {
				r := h.start(t, append(tt.args, extraArgs...)...)
				if tt.wantErr == "" {
					r.checkGotToBuild(t)
				} else {
					r.checkStopped(t, h.logged(tt.wantErr))
				}
			}
		})
	}
}

func TestToolCannotSwapAPath(t *testing.T) {
	t.Parallel()
	const secret = "{root}/home/me/.ssh/id"
	useSecret := "use \"" + secret + "\" as the source"
	dataLink := linkMessage("home/me/app/data", "home/me/.ssh/id", useSecret)
	tests := []struct {
		name, swapped string
		entries       []string
		args          []string
		wantErr       string
	}{
		{
			"source of the user file", "home/me/app/data",
			[]string{"home/me/app/data/", "home/me/.config/curb.yaml = mounts: ['~/app/data:/data']"}, nil,
			"\"{root}/home/me/.config/curb.yaml\": cannot mount \"{root}/home/me/app/data\": " + dataLink,
		},
		{
			"source of -m", "home/me/app/data",
			[]string{"home/me/app/data/"}, []string{"-m", "{root}/home/me/app/data:/data"},
			"cannot mount \"{root}/home/me/app/data\": " + dataLink,
		},
		{
			"relative source of -m", "home/me/app/data",
			[]string{"home/me/app/data/"}, []string{"-C", "{root}/home/me/app", "-m", "data:/data"},
			"cannot mount \"{root}/home/me/app/data\": " + dataLink,
		},
		{
			"target of a link in the home", "home/me/app/data",
			[]string{"home/me/app/data/", "home/me/data -> app/data"}, []string{"-m", "{root}/home/me/data:/data"},
			"cannot mount \"{root}/home/me/data\": " + dataLink,
		},
		{
			"linked git file", "home/me/dotfiles/gitconfig",
			[]string{"home/me/dotfiles/gitconfig", "home/me/.gitconfig -> dotfiles/gitconfig"}, nil,
			"cannot mount \"{root}/home/me/.gitconfig\": " + linkMessage("home/me/dotfiles/gitconfig", "home/me/.ssh/id", "link \"{root}/home/me/.gitconfig\" directly to it"),
		},
		{
			"linked git directory", "home/me/dotfiles/git",
			[]string{"home/me/dotfiles/git/", "home/me/.config/git -> ../dotfiles/git"}, nil,
			"cannot mount \"{root}/home/me/.config/git\": " + linkMessage("home/me/dotfiles/git", "home/me/.ssh/id", "link \"{root}/home/me/.config/git\" directly to it"),
		},
		{
			"linked tool directory", "home/me/dotfiles/demo",
			[]string{"home/me/dotfiles/demo/", "home/me/.demo -> dotfiles/demo"}, nil,
			"cannot mount \"{root}/home/me/.demo\": " + linkMessage("home/me/dotfiles/demo", "home/me/.ssh/id", "link \"{root}/home/me/.demo\" directly to it"),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h := newHostTree(t, tt.entries...)
			h.start(t, tt.args...).checkGotToBuild(t)
			if strings.HasSuffix(tt.swapped, "gitconfig") {
				h.add(t, "home/me/.ssh/id = dummy")
			} else {
				h.add(t, "home/me/.ssh/id/")
			}
			h.swap(t, tt.swapped, secret)
			h.start(t, tt.args...).checkStopped(t, h.logged(tt.wantErr))
		})
	}
}

func TestToolCannotSwapADirectoryOnTheWayToTheGitFile(t *testing.T) {
	t.Parallel()
	h := newHostTree(t, "home/me/dotfiles/git/config", "home/me/.gitconfig -> dotfiles/git/config", "home/me/other/config = dummy")
	h.start(t).checkGotToBuild(t)
	h.swap(t, "home/me/dotfiles/git", "{root}/home/me/other")
	h.start(t).checkStopped(t, h.logged("cannot mount \"{root}/home/me/.gitconfig\": "+
		linkMessage("home/me/dotfiles/git", "home/me/other", "link \"{root}/home/me/.gitconfig\" directly to it")))
}

func TestToolCannotPlantAMissingToolDirectory(t *testing.T) {
	t.Parallel()
	h := newHostTree(t, "home/me/dotfiles/", "home/me/.demo -> dotfiles/demo")
	h.start(t).checkGotToBuild(t)
	h.add(t, "home/me/dotfiles/demo -> {root}/home/me/missing")
	h.start(t).checkStopped(t, h.logged("cannot mount \"{root}/home/me/.demo\": "+
		linkMessage("home/me/dotfiles/demo", "home/me/missing", "link \"{root}/home/me/.demo\" directly to it")))
	if pathExists(h.path("home/me/missing")) {
		t.Error("the refused start created the target of the link")
	}
}
