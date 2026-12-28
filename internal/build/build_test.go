package build

import (
	"os"
	"path/filepath"
	"testing"
)

// A file replaced at its path is changed; one left, or gone, is not.
func TestChanged(t *testing.T) {
	p := filepath.Join(t.TempDir(), "lys")
	if err := os.WriteFile(p, []byte("old build"), 0o755); err != nil {
		t.Fatal(err)
	}
	stamp := exeStamp(p)
	if changed(p, stamp) {
		t.Fatal("a file left as it was is changed")
	}
	if err := os.WriteFile(p+".new", []byte("the new build"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(p+".new", p); err != nil {
		t.Fatal(err)
	}
	if !changed(p, stamp) {
		t.Fatal("a file replaced is not changed")
	}
	os.Remove(p)
	if changed(p, stamp) {
		t.Fatal("a file gone is changed")
	}
	if Replaced() {
		t.Error("the test's own executable was replaced")
	}
}
