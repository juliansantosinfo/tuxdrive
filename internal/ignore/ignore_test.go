package ignore

import (
	"path/filepath"
	"testing"
)

func TestMatcherAndSafeJoin(t *testing.T) {
	m := NewMatcher(".tuxdrive/**\n*.swp\nnode_modules/**\nbuild/\n")

	cases := []struct {
		path string
		want bool
	}{
		{".tuxdrive/trash/a.txt", true},
		{"Meu Drive/.tuxdrive.tmp.1234", true},
		{"Meu Drive/.driveignore", true},
		{"Meu Drive/notes.swp", true},
		{"Meu Drive/app/node_modules/pkg/index.js", true},
		{"Meu Drive/build/output.bin", true},
		{"Meu Drive/relatorio.pdf", false},
	}
	for _, tc := range cases {
		if got := m.ShouldIgnore(tc.path); got != tc.want {
			t.Errorf("ShouldIgnore(%q) = %v, want %v", tc.path, got, tc.want)
		}
	}

	root := t.TempDir()
	okPath, err := SafeJoin(root, "Meu Drive/arquivo.txt")
	if err != nil {
		t.Fatalf("SafeJoin valid failed: %v", err)
	}
	if okPath != filepath.Join(root, "Meu Drive", "arquivo.txt") {
		t.Fatalf("unexpected SafeJoin path: %s", okPath)
	}

	for _, bad := range []string{"../etc/passwd", "Meu Drive/../../secret", "bad\x00name"} {
		if _, err := SafeJoin(root, bad); err == nil {
			t.Errorf("expected SafeJoin to reject %q", bad)
		}
	}
}
