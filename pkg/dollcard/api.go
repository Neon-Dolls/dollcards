// Public entrypoints for the dollcard package.
//
// These are the functions the CLI (and future tooling) call. They route a
// path to the appropriate directory/archive path, keeping callers agnostic to
// whether they are validating, compressing, or extracting a directory or a
// .dollcard file.

package dollcard

import (
	"fmt"
	"os"
)

// ValidatePath validates whatever path refers to: a directory (unpacked
// Doll Card) or a .dollcard archive. It returns the list of problems (empty
// list = valid).
func ValidatePath(path string) []problem {
	files, err := indexPath(path)
	if err != nil {
		return []problem{Problem("", err.Error())}
	}
	return Validate(files)
}

func indexPath(path string) (map[string][]byte, error) {
	info, err := os.Lstat(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, fmt.Errorf("path does not exist: %s", path)
		}
		return nil, err
	}
	if info.IsDir() {
		files, err := IndexDir(path)
		if err != nil {
			return nil, fmt.Errorf("index: %w", err)
		}
		return files, nil
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("dollcard: expected regular file or directory")
	}
	files, err := IndexArchive(path)
	if err != nil {
		return nil, fmt.Errorf("archive: %w", err)
	}
	return files, nil
}

// DescribeProblems formats the problem list into human-readable lines for
// printing to a terminal.
func DescribeProblems(ps []problem) []string {
	var out []string
	for _, p := range ps {
		where := p.Path
		if where == "" {
			where = "(card)"
		}
		out = append(out, fmt.Sprintf("%s: %s", where, p.Msg))
	}
	return out
}
