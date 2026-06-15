package cmd

import "path/filepath"

func stdRel(base, target string) (string, error) {
	return filepath.Rel(base, target)
}
