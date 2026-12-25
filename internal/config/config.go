// Package config reads and writes curb configuration files.
package config

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/sekogan/curb/internal/mount"
	"go.yaml.in/yaml/v3"
)

// FileName is the name of a configuration file.
const FileName = "curb.yaml"

// LocalFileName is the name of a local configuration file. It sits next to a workspace file.
const LocalFileName = "curb.local.yaml"

const defaultBaseImage = "node:lts-slim"

// Config is the configuration of one workspace.
type Config struct {
	BaseImage  BaseImage
	AutoUpdate bool
	Mounts     []mount.Mount // in file order
}

// BaseImage is the base image of one workspace.
type BaseImage struct {
	Name string
	// ConfigPath is the path of the configuration file that gave Name.
	// It is always set when Trusted is false.
	ConfigPath string
	// Trusted means that the user chose Name or that Name is the default.
	// A tool can write any other base image.
	Trusted bool
}

// file is the YAML shape of a configuration file.
type file struct {
	BaseImage  *baseImageValue  `yaml:"base-image"`
	AutoUpdate *autoUpdateValue `yaml:"auto-update"`
	Mounts     mountsValue      `yaml:"mounts"`
}

// baseImageValue is a base-image value. It must be a non-empty string.
type baseImageValue string

// UnmarshalYAML implements yaml.Unmarshaler.
func (v *baseImageValue) UnmarshalYAML(node *yaml.Node) error {
	var image string
	if node.Kind != yaml.ScalarNode || node.Decode(&image) != nil {
		return valueError(node, "base-image must be a string")
	}
	if image == "" {
		return valueError(node, "base-image must not be empty")
	}
	*v = baseImageValue(image)
	return nil
}

// autoUpdateValue is an auto-update value. It must be true or false.
type autoUpdateValue bool

// UnmarshalYAML implements yaml.Unmarshaler.
func (v *autoUpdateValue) UnmarshalYAML(node *yaml.Node) error {
	var update bool
	if node.Decode(&update) != nil {
		return valueError(node, "auto-update must be true or false")
	}
	*v = autoUpdateValue(update)
	return nil
}

// mountsValue is a mounts value. It must be a list of strings.
type mountsValue []string

// UnmarshalYAML implements yaml.Unmarshaler.
func (v *mountsValue) UnmarshalYAML(node *yaml.Node) error {
	if node.Kind != yaml.SequenceNode {
		return valueError(node, "mounts must be a list of strings")
	}
	for _, item := range node.Content {
		var spec string
		if item.Kind != yaml.ScalarNode || item.Decode(&spec) != nil {
			return valueError(item, "mounts must be a list of strings")
		}
		*v = append(*v, spec)
	}
	return nil
}

func valueError(node *yaml.Node, msg string) error {
	return &yaml.TypeError{Errors: []string{fmt.Sprintf("line %d: %s", node.Line, msg)}}
}

// Default returns the built-in configuration.
func Default() Config {
	return Config{BaseImage: BaseImage{Name: defaultBaseImage, Trusted: true}, AutoUpdate: true}
}

// Read returns the configuration of workspaceDir for the user whose home is hostHomeDir.
// It starts from the defaults. It applies the user file, the workspace file and the local file in this order.
// The workspace file is the one that FindWorkspaceConfig returns.
// The local file is LocalFileName in the directory of the workspace file.
// Without a workspace file there is no local file.
// A missing file changes nothing.
//
// A file is a YAML mapping. The keys are base-image (a string), auto-update
// (a bool) and mounts (a list of mount specs). An unknown key is an error
// that names the file and the line. A bad mount spec is an error that names
// the file. An empty file is valid. The mounts of a file add to the mounts
// of earlier files. No file can remove them. A leading ~/ in a mount source
// means the user home. A relative source is relative to the workspace.
// Each mount has the path of its file as its ConfigPath.
// Only the mounts of the user file have a trusted origin.
// The base image is trusted when its name is the default or the one of the user file.
// This also holds when a workspace file repeats that name.
func Read(hostHomeDir, workspaceDir string) (Config, error) {
	c := Default()
	if err := c.readFile(userConfigPath(hostHomeDir), hostHomeDir, workspaceDir); err != nil {
		return Config{}, err
	}
	for i := range c.Mounts {
		c.Mounts[i].TrustedOrigin = true
	}
	trustedBaseImages := []string{defaultBaseImage, c.BaseImage.Name}
	if workspaceConfigPath := FindWorkspaceConfig(workspaceDir); workspaceConfigPath != "" {
		if err := c.readFile(workspaceConfigPath, hostHomeDir, workspaceDir); err != nil {
			return Config{}, err
		}
		localConfigPath := filepath.Join(filepath.Dir(workspaceConfigPath), LocalFileName)
		if err := c.readFile(localConfigPath, hostHomeDir, workspaceDir); err != nil {
			return Config{}, err
		}
	}
	c.BaseImage.Trusted = slices.Contains(trustedBaseImages, c.BaseImage.Name)
	return c, nil
}

// readFile applies the file at configPath on top of c. A missing file changes nothing.
// The mounts of the file add to c.Mounts with configPath as their ConfigPath.
// A base image of the file has configPath as its ConfigPath and is not trusted.
// A leading ~/ in a mount source becomes hostHomeDir.
// On error c stays unchanged.
func (c *Config) readFile(configPath, hostHomeDir, workspaceDir string) error {
	data, err := os.ReadFile(configPath)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return quotePath(err)
	}
	var f file
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	decoder.KnownFields(true)
	if err := decoder.Decode(&f); err != nil && err != io.EOF {
		return yamlError(configPath, err)
	}
	var mounts []mount.Mount
	for _, spec := range f.Mounts {
		m, err := mount.ParseSpec(expandHome(spec, hostHomeDir), workspaceDir)
		if err != nil {
			return fmt.Errorf("%q: %w", configPath, err)
		}
		m.ConfigPath = configPath
		mounts = append(mounts, m)
	}
	if f.BaseImage != nil {
		c.BaseImage = BaseImage{Name: string(*f.BaseImage), ConfigPath: configPath}
	}
	if f.AutoUpdate != nil {
		c.AutoUpdate = bool(*f.AutoUpdate)
	}
	c.Mounts = append(c.Mounts, mounts...)
	return nil
}

// quotePath returns an error of the os package with its path quoted.
func quotePath(err error) error {
	if pathErr, ok := errors.AsType[*fs.PathError](err); ok {
		return fmt.Errorf("%s %q: %w", pathErr.Op, pathErr.Path, pathErr.Err)
	}
	return err
}

// escape returns text with each character that is not printable as an escape. So the text stays on one line.
func escape(text string) string {
	var b strings.Builder
	for _, r := range text {
		if strconv.IsPrint(r) {
			b.WriteRune(r)
			continue
		}
		b.WriteString(strings.Trim(strconv.QuoteRune(r), "'"))
	}
	return b.String()
}

// yamlError returns one line for each error of the YAML parser. Each line starts with the quoted path.
func yamlError(path string, err error) error {
	typeErr, ok := errors.AsType[*yaml.TypeError](err)
	if !ok {
		return fmt.Errorf("%q: %s", path, escape(strings.TrimPrefix(err.Error(), "yaml: ")))
	}
	var errs []error
	for _, msg := range typeErr.Errors {
		errs = append(errs, fmt.Errorf("%q: %s", path, userMessage(msg)))
	}
	return errors.Join(errs...)
}

var (
	unknownKey = regexp.MustCompile(`(?s)^(line \d+: )field (.*) not found in type config\.file$`)
	notMapping = regexp.MustCompile(`(?s)^(line \d+: )cannot unmarshal .* into config\.file$`)
)

func userMessage(msg string) string {
	if m := unknownKey.FindStringSubmatch(msg); m != nil {
		return m[1] + "unknown key " + strconv.Quote(m[2])
	}
	if m := notMapping.FindStringSubmatch(msg); m != nil {
		return m[1] + "the configuration must be a mapping of keys to values"
	}
	return escape(msg)
}

func expandHome(spec, hostHomeDir string) string {
	if rest, ok := strings.CutPrefix(spec, "~/"); ok {
		return filepath.Join(hostHomeDir, rest)
	}
	return spec
}

// FindWorkspaceConfig returns the first of workspaceDir/curb.yaml and workspaceDir/.config/curb.yaml that exists, or "".
func FindWorkspaceConfig(workspaceDir string) string {
	for _, configPath := range []string{
		filepath.Join(workspaceDir, FileName),
		filepath.Join(workspaceDir, ".config", FileName),
	} {
		if info, err := os.Stat(configPath); err == nil && info.Mode().IsRegular() {
			return configPath
		}
	}
	return ""
}

// ProtectedUserPaths returns the host paths that the container must not change.
// They are ~/.config and the user file.
func ProtectedUserPaths(hostHomeDir string) []string {
	configPath := userConfigPath(hostHomeDir)
	return []string{filepath.Dir(configPath), configPath}
}

// userConfigPath returns the path of the user configuration file under hostHomeDir.
func userConfigPath(hostHomeDir string) string {
	return filepath.Join(hostHomeDir, ".config", FileName)
}

// CreateWorkspaceConfig writes a new commented configuration file with baseImage into workspaceDir.
// It returns the path of the file. It never overwrites a file that exists.
func CreateWorkspaceConfig(workspaceDir, baseImage string) (string, error) {
	configPath := filepath.Join(workspaceDir, FileName)
	f, err := os.OpenFile(configPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o666)
	if err != nil {
		return "", quotePath(err)
	}
	_, err = f.Write(template(baseImage))
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	return configPath, err
}

// template returns the text of a new file with the given base image.
func template(baseImage string) []byte {
	return fmt.Appendf(nil, `# curb configuration
# Flags on the command line take precedence over this file.
# So does %s next to this file in a workspace. Use it for your own settings.

# Base image to build each tool on.
# It must be Debian or Ubuntu (apt-get) or RHEL, Fedora or UBI (dnf) compatible.
# Each distinct base image gets its own cached container image.
base-image: %s

# Check for a new release of the tool at each start.
# Rebuild the tool layer when there is one. Set to false to turn this off.
# auto-update: true

# Extra host paths to mount into the container. They are read-only unless :rw.
#   SRC[:DEST][:ro|rw]    DEST defaults to the physical path of SRC.
# A leading ~/ in SRC means your home. A relative SRC is relative to the workspace.
# These mounts add to the mounts of ~/.config/curb.yaml. They never replace them.
# The -m and --mount flags add to this list.
# Mounts are relabelled for SELinux. Do not mount shared system directories.
# mounts:
#   - ~/datasets
#   - /srv/shared:/mnt/shared:rw
`, LocalFileName, yamlString(baseImage))
}

func yamlString(s string) string {
	data, err := yaml.Marshal(s)
	if err != nil {
		panic(err)
	}
	return strings.TrimSuffix(string(data), "\n")
}
