package launcher

import (
	"os"
	"path/filepath"
)

type Paths struct {
	Root   string
	PBData string
	Models string
	Cache  string
	Log    string
}

func Default() (Paths, error) {
	root := os.Getenv("SIRENE_HOME")
	if root == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return Paths{}, err
		}
		root = filepath.Join(home, ".sirene")
	}
	p := Paths{
		Root:   root,
		PBData: filepath.Join(root, "pb_data"),
		Models: filepath.Join(root, "models"),
		Cache:  filepath.Join(root, "cache"),
		Log:    filepath.Join(root, "logs"),
	}
	for _, dir := range []string{p.Root, p.PBData, p.Models, p.Cache, p.Log} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return Paths{}, err
		}
	}
	return p, nil
}
