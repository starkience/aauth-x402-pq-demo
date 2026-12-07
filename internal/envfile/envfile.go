// Package envfile loads KEY=VALUE lines from a file into the environment,
// without overriding variables already set.
package envfile

import (
	"bufio"
	"os"
	"strings"
)

// Load reads path; a missing file is not an error. A variable already set,
// even to "", is kept. Values may be wrapped in matching single or double
// quotes, and a line may start with "export ".
func Load(path string) error {
	f, err := os.Open(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(strings.TrimPrefix(line, "export "), "=")
		k = strings.TrimSpace(k)
		if !ok || k == "" {
			continue
		}
		if _, set := os.LookupEnv(k); !set {
			_ = os.Setenv(k, unquote(strings.TrimSpace(v)))
		}
	}
	return sc.Err()
}

func unquote(v string) string {
	if len(v) >= 2 && (v[0] == '"' || v[0] == '\'') && v[len(v)-1] == v[0] {
		return v[1 : len(v)-1]
	}
	return v
}
