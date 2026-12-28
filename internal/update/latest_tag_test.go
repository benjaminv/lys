package update

import "testing"

func TestLatestTagSkipsLys1(t *testing.T) {
	list := []byte(`[{"tag_name":"lys-v1.5.3"},{"tag_name":"lys2-v2.1.0","draft":true},{"tag_name":"v9.0.0"},{"tag_name":"lys2-v2.0.0-alpha.3","prerelease":true},{"tag_name":"lys2-v2.0.0-alpha.2"},{"tag_name":"lys2-v2.0.0-alpha.1"}]`)
	if v, err := latestTag(list); err != nil || v != "2.0.0-alpha.2" {
		t.Errorf("latestTag = %q, %v", v, err)
	}
	// The highest, not the first: 2.0.9 published after 2.1.0.
	list = []byte(`[{"tag_name":"lys2-v2.0.9"},{"tag_name":"lys2-v2.1.0"},{"tag_name":"lys2-v2.0.10"},{"tag_name":"lys2-v3.0.0-beta.1","prerelease":true}]`)
	if v, err := latestTag(list); err != nil || v != "2.1.0" {
		t.Errorf("latestTag = %q, %v", v, err)
	}
	if _, err := latestTag([]byte(`[{"tag_name":"lys-v1.5.3"}]`)); err == nil {
		t.Error("a list of Lys 1.x releases only gave a version")
	}
}
