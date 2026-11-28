package agents

import (
	"maps"
	"slices"
	"strings"

	"tagent/internal/quota"
	"tagent/internal/roles"
	"tagent/internal/routing"
	"tagent/internal/tasks"

	"gopkg.in/yaml.v3"
)

// Change is one role the migration moves onto a tier.
type Change struct {
	Role    string
	From    string // the legacy harness:model the role ran on
	Tier    string
	Approx  bool   // no candidate of any tier has From; the default tier stands in
	Created bool   // the role exists only in profiles.toml; the migration adds it to board.yaml
	Effort  string // legacy effort, dropped: a tier's candidates set their own
}

// Plan is what a migration would change. Nothing is written until ApplyMigration.
type Plan struct {
	Default string
	Changes []Change
	Skipped []string // "role: reason" for roles that cannot take a tier
	Unused  []string // profiles.toml entries the board already overrides; kept, never deleted
}

// PlanMigration maps each board.yaml role that has no tier, and each profiles.toml
// entry without a board role, onto the tier whose candidates have its harness:model.
func PlanMigration(dir string) (Plan, error) {
	cfg, err := routing.Load()
	if err != nil {
		return Plan{}, err
	}
	def, err := cfg.DefaultTier()
	if err != nil {
		return Plan{}, err
	}
	board, err := tasks.LoadBoardConfig(dir)
	if err != nil {
		return Plan{}, err
	}
	p := Plan{Default: def}
	for _, name := range slices.Sorted(maps.Keys(board.Roles)) {
		r := board.Roles[name]
		switch {
		case r.Tier != "":
		case r.Set():
			p.Skipped = append(p.Skipped, name+": has skills, mcp or tools, which a tier role cannot take")
		default:
			p.Changes = append(p.Changes, change(cfg, def, name, r.Agent, r.Model, r.Effort, false))
		}
	}
	profiles := roles.Profiles()
	for _, name := range slices.Sorted(maps.Keys(profiles)) {
		pr := profiles[name]
		if _, ok := board.Roles[name]; ok {
			p.Unused = append(p.Unused, name)
		} else if pr.Harness != "" || pr.Model != "" {
			p.Changes = append(p.Changes, change(cfg, def, name, pr.Harness, pr.Model, "", true))
		}
	}
	return p, nil
}

func change(cfg routing.Config, def, name, harness, model, effort string, created bool) Change {
	c := Change{Role: name, From: strings.Trim(harness+":"+model, ":"), Tier: def, Created: created, Effort: effort}
	if tier, ok := matchTier(cfg, harness, model); ok {
		c.Tier = tier
	} else {
		c.Approx = true
	}
	return c
}

// matchTier returns the first tier, in name order, with a candidate harness:model.
func matchTier(cfg routing.Config, harness, model string) (string, bool) {
	if harness == "" {
		return "", false
	}
	for _, tier := range slices.Sorted(maps.Keys(cfg.Tiers)) {
		cands, err := cfg.Candidates(tier, quota.Snapshot{}, nil)
		if err != nil {
			continue
		}
		for _, cd := range cands {
			if cd.Harness == harness && cd.Model == model {
				return tier, true
			}
		}
	}
	return "", false
}

// ApplyMigration sets each planned role's tier in board.yaml in one atomic edit.
// It never touches profiles.toml.
func ApplyMigration(dir string, p Plan) error {
	if len(p.Changes) == 0 {
		return nil
	}
	return editBoard(dir, func(rs *yaml.Node) error {
		for _, c := range p.Changes {
			if err := setRole(rs, Agent{Name: c.Role, Tier: c.Tier}); err != nil {
				return err
			}
		}
		return nil
	})
}
