package cli

import "testing"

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
			"link in the workspace", []string{"mnt/data/", "home/me/src/app/data -> {root}/mnt/data"},
			[]string{"-C", app, "-m", "data"}, "",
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
			[]string{"-C", app + "/self"}, "",
		},
		{
			"link deep in the workspace to the workspace", []string{"home/me/src/app/sub/", "home/me/src/app/sub/up -> .."},
			[]string{"-C", app + "/sub/up"}, "",
		},
		{
			"link outside the home", []string{"srv/b/", "srv/a -> b"},
			[]string{"-m", "{root}/srv/a"}, "",
		},
		{
			"link to a link", []string{"mnt/demo/", "home/me/dotfiles/demo -> {root}/mnt/demo", "home/me/.demo -> dotfiles/demo"},
			nil, "",
		},
		{
			"link deep in the home", []string{"mnt/fonts/", "home/me/.local/share/fonts -> {root}/mnt/fonts", "home/me/.config/curb.yaml = mounts: [~/.local/share/fonts]"},
			nil, "",
		},
		{
			"link in .ssh", []string{"mnt/key", "home/me/.ssh/key -> {root}/mnt/key"},
			[]string{"-m", "{root}/home/me/.ssh/key"}, "",
		},
		{
			"link in the workspace to a system directory", []string{"home/me/src/app/etc -> /etc"},
			[]string{"-C", app, "-m", "etc:/x"},
			"cannot mount \"/etc\" at \"/x\": the source \"/etc\" is a host system path",
		},
		{
			"link in the workspace to the user file", []string{"home/me/.config/curb.yaml", "home/me/src/app/data -> {root}/home/me/.config/curb.yaml"},
			[]string{"-C", app, "-m", "data:/x:rw"},
			"cannot mount \"{root}/home/me/.config/curb.yaml\" as rw: the tool could change \"{root}/home/me/.config/curb.yaml\"",
		},
		{
			"link in the workspace to the approvals", []string{"home/me/.local/state/curb2/approvals/", "home/me/src/app/data -> {root}/home/me/.local/state/curb2/approvals"},
			[]string{"-C", app, "-m", "data:/x:rw"},
			"cannot mount \"{root}/home/me/.local/state/curb2/approvals\" as rw: the tool could change \"{root}/home/me/.local/state/curb2/approvals\"",
		},
		{
			"link in the workspace to the home", []string{"home/me/.config/", "home/me/src/app/up -> {root}/home/me"},
			[]string{"-C", app + "/up"},
			"cannot use \"{root}/home/me\" as the workspace: the tool could change \"{root}/home/me/.config\"",
		},
		{
			"colon in the workspace", []string{"mnt/x:/", "home/me/app -> {root}/mnt/x:"},
			[]string{"-C", "{root}/home/me/app"},
			"cannot use \"{root}/mnt/x:\" as the workspace: podman cannot mount \"{root}/mnt/x:\" because of the colon",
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
