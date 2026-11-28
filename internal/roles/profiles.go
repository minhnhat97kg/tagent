package roles

import (
	"path/filepath"

	"github.com/BurntSushi/toml"
)

// Profile is a legacy global default for a role name: the board.yaml entry wins.
type Profile struct {
	Harness string `toml:"harness"`
	Model   string `toml:"model"`
}

// Profiles reads profiles.toml, keyed by role name.
func Profiles() map[string]Profile {
	var profiles map[string]Profile
	_, _ = toml.DecodeFile(filepath.Join(GlobalDir(), "profiles.toml"), &profiles)
	return profiles
}

func ProfileFor(name string) Profile { return Profiles()[name] }
