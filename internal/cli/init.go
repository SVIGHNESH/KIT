package cli

import (
	"errors"
	"fmt"
	"path/filepath"

	"github.com/openencrypt/kit/internal/repo"
)

const initUsage = "kit init [directory]"

var initCmd = &Command{
	Name:    "init",
	Summary: "Create an empty kit repository",
	Usage:   initUsage,
	Run:     runInit,
}

func runInit(env *Env, args []string) error {
	if len(args) > 1 {
		return fmt.Errorf("usage: %s", initUsage)
	}

	dir := env.Wd
	if len(args) == 1 {
		dir = args[0]
		if !filepath.IsAbs(dir) {
			dir = filepath.Join(env.Wd, dir)
		}
	}

	l, err := repo.Init(dir)
	if err != nil {
		if errors.Is(err, repo.ErrExists) {
			return fmt.Errorf("%s already contains a kit repository", filepath.Join(dir, repo.MetaDir))
		}
		return err
	}

	fmt.Fprintf(env.Stdout, "Initialized empty kit repository in %s\n", l.Meta)
	return nil
}
