package laravelgo

import (
	"errors"
	"fmt"
	"go/version"
	"io"
	"os"
	"syscall"

	"golang.org/x/mod/modfile"
)

type Requirements struct {
	Minimum   string `json:"minimum,omitempty"`
	Suggested string `json:"suggested,omitempty"`
	Workspace bool   `json:"workspace"`
}

func (r Requirements) Check(compiler string) error {
	if r.Minimum != "" && version.Compare(compiler, r.Minimum) < 0 {
		return fmt.Errorf("the repository needs at least %s, but this site has selected %s", r.Minimum, compiler)
	}
	if r.Suggested != "" && version.Compare(compiler, r.Suggested) < 0 {
		return fmt.Errorf("the repository asks for %s, but this site has selected %s; review its compiler selection", r.Suggested, compiler)
	}
	return nil
}

func SourceRequirements(sitePath string) (Requirements, error) {
	root, err := os.OpenRoot(sitePath)
	if err != nil {
		return Requirements{}, err
	}
	defer root.Close()
	module, err := readProjectFile(root, "go.mod")
	if err != nil {
		return Requirements{}, err
	}
	parsed, err := modfile.Parse("go.mod", module, nil)
	if err != nil {
		return Requirements{}, fmt.Errorf("invalid Go module directives: %w", err)
	}
	var req Requirements
	if parsed.Go != nil {
		req.Minimum = "go" + parsed.Go.Version
	}
	if parsed.Toolchain != nil && parsed.Toolchain.Name != "default" {
		req.Suggested = parsed.Toolchain.Name
	}
	work, err := readProjectFile(root, "go.work")
	if os.IsNotExist(err) {
		return req, nil
	}
	if err != nil {
		return Requirements{}, err
	}
	workspace, err := modfile.ParseWork("go.work", work, nil)
	if err != nil {
		return Requirements{}, fmt.Errorf("invalid Go workspace directives: %w", err)
	}
	req.Workspace = true
	if workspace.Go != nil {
		v := "go" + workspace.Go.Version
		if version.Compare(v, req.Minimum) > 0 {
			req.Minimum = v
		}
	}
	if workspace.Toolchain != nil && workspace.Toolchain.Name != "default" && version.Compare(workspace.Toolchain.Name, req.Suggested) > 0 {
		req.Suggested = workspace.Toolchain.Name
	}
	return req, nil
}

func readProjectFile(root *os.Root, name string) ([]byte, error) {
	f, err := root.OpenFile(name, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() || st.Size() > 1<<20 {
		return nil, errors.New("Go project file must be a regular file no larger than 1 MiB")
	}
	raw, err := io.ReadAll(io.LimitReader(f, (1<<20)+1))
	if err == nil && len(raw) > 1<<20 {
		return nil, errors.New("Go project file exceeded 1 MiB")
	}
	return raw, err
}
