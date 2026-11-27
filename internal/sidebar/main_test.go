package sidebar

import (
	"os"
	"testing"

	"tagent/internal/quota"
)

// Tests never read the machine's quota cache or credentials, and never wait on
// the harness CLIs' model lists, which refresh in the background and would
// flip the new-agent form's model row between a picker and free text mid-test.
func TestMain(m *testing.M) {
	quotaGet = func() quota.Snapshot { return quota.Snapshot{} }
	agentModels = func() map[string][]string { return map[string][]string{"claude": {"opus", "sonnet", "haiku"}} }
	os.Exit(m.Run())
}
