package tasks

import "testing"

func TestMaxTokensPerRoleZeroDisables(t *testing.T) {
	dir := t.TempDir()
	c, err := ParseBoardConfigFor(dir, []byte("max_tokens_per_role: 0\n"))
	if err != nil {
		t.Fatal(err)
	}
	if c.MaxTokensPerRole != 0 {
		t.Fatalf("got %d", c.MaxTokensPerRole)
	}
}
