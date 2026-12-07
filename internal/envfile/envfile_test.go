package envfile

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoad(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".env")
	body := "# comment\n\nEF_PLAIN=abc\nEF_DOUBLE=\"quoted value\"\nEF_SINGLE='single'\nEF_SPACES =  padded  \nEF_SET=from-file\nEF_EMPTY_SET=from-file\nEF_HALF=\"open\nexport EF_EXPORT=x\nnot a pair\n"
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("EF_SET", "from-env")
	t.Setenv("EF_EMPTY_SET", "") // set on purpose, even if empty: the file must not override it
	for _, k := range []string{"EF_PLAIN", "EF_DOUBLE", "EF_SINGLE", "EF_SPACES", "EF_HALF", "EF_EXPORT"} {
		t.Setenv(k, "")
		_ = os.Unsetenv(k)
	}
	if err := Load(path); err != nil {
		t.Fatal(err)
	}
	for k, want := range map[string]string{
		"EF_PLAIN": "abc", "EF_DOUBLE": "quoted value", "EF_SINGLE": "single", "EF_SPACES": "padded",
		"EF_SET": "from-env", "EF_EMPTY_SET": "", "EF_HALF": "\"open", "EF_EXPORT": "x",
	} {
		if got := os.Getenv(k); got != want {
			t.Errorf("%s = %q, want %q", k, got, want)
		}
	}
}

func TestLoadMissingFile(t *testing.T) {
	if err := Load(filepath.Join(t.TempDir(), "absent")); err != nil {
		t.Fatalf("missing file: %v", err)
	}
}
