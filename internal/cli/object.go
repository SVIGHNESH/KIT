package cli

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/openencrypt/kit/internal/objects"
	"github.com/openencrypt/kit/internal/repo"
)

const hashObjectUsage = "kit hash-object <file>"

var hashObjectCmd = &Command{
	Name:    "hash-object",
	Summary: "Store a file in the object database and print its id",
	Usage:   hashObjectUsage,
	Run:     runHashObject,
}

func runHashObject(env *Env, args []string) error {
	if len(args) != 1 {
		return fmt.Errorf("usage: %s", hashObjectUsage)
	}

	store, err := openStore(env)
	if err != nil {
		return err
	}

	path := args[0]
	if !filepath.IsAbs(path) {
		path = filepath.Join(env.Wd, path)
	}
	content, err := os.ReadFile(path)
	if err != nil {
		return err
	}

	id, err := store.Write(objects.KindBlob, content)
	if err != nil {
		return err
	}
	fmt.Fprintln(env.Stdout, id)
	return nil
}

const catObjectUsage = "kit cat-object <id>"

var catObjectCmd = &Command{
	Name:    "cat-object",
	Summary: "Print the contents of a stored object",
	Usage:   catObjectUsage,
	Run:     runCatObject,
}

func runCatObject(env *Env, args []string) error {
	if len(args) != 1 {
		return fmt.Errorf("usage: %s", catObjectUsage)
	}

	store, err := openStore(env)
	if err != nil {
		return err
	}

	_, content, err := store.Read(args[0])
	if err != nil {
		return err
	}
	_, err = env.Stdout.Write(content)
	return err
}

// openStore locates the repository containing env.Wd and returns its object
// store.
func openStore(env *Env) (*objects.Store, error) {
	l, err := repo.Discover(env.Wd)
	if err != nil {
		return nil, err
	}
	return objects.NewStore(l.ObjectsDir()), nil
}
