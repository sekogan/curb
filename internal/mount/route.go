package mount

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
)

const maxFollowedLinks = 40

// route is the way from the root directory to path.
// files holds each directory on the way and then the file at path.
// The directories that hold symlinks count too.
// linkPaths are the physical paths of the symlinks on the way, in order.
// physicalPath is where path leads.
// The files end early when the rest of the way is missing. physicalPath then still has the missing names.
type route struct {
	path         string
	files        []passedFile
	linkPaths    []string
	physicalPath string
}

// passedFile is one file on a route. behindPath means that path itself is a symlink that leads there.
type passedFile struct {
	info       os.FileInfo
	behindPath bool
}

// findRoute follows the absolute path as the kernel does.
func findRoute(path string) (route, error) {
	r, err := walkRoute(path)
	if err != nil {
		return route{}, fmt.Errorf("cannot follow the path %q: %w", path, withoutPath(err))
	}
	return r, nil
}

func walkRoute(path string) (route, error) {
	currentPath := "/"
	root, err := os.Lstat(currentPath)
	if err != nil {
		return route{}, err
	}
	r := route{path: path, files: []passedFile{{info: root}}}
	behindPath := false
	followedLinks := 0
	names := splitPath(path)
	for len(names) > 0 {
		nextPath := filepath.Join(currentPath, names[0])
		names = names[1:]
		info, err := os.Lstat(nextPath)
		if errors.Is(err, fs.ErrNotExist) {
			r.physicalPath = filepath.Join(nextPath, filepath.Join(names...))
			return r, nil
		}
		if err != nil {
			return route{}, err
		}
		if info.Mode()&fs.ModeSymlink == 0 {
			r.files = append(r.files, passedFile{info, behindPath})
			currentPath = nextPath
			continue
		}
		if followedLinks++; followedLinks > maxFollowedLinks {
			return route{}, syscall.ELOOP
		}
		r.linkPaths = append(r.linkPaths, nextPath)
		target, err := os.Readlink(nextPath)
		if err != nil {
			return route{}, err
		}
		if filepath.IsAbs(target) {
			currentPath = "/"
		}
		behindPath = behindPath || len(names) == 0
		names = slices.Concat(splitPath(target), names)
	}
	r.physicalPath = currentPath
	return r, nil
}

// withoutPath returns the cause of an error of the os package. The text of such an error holds the raw path.
func withoutPath(err error) error {
	if pathErr, ok := errors.AsType[*fs.PathError](err); ok {
		return pathErr.Err
	}
	return err
}

func splitPath(path string) []string {
	return strings.FieldsFunc(path, func(c rune) bool { return c == '/' })
}
