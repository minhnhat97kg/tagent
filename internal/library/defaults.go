package library

// AddDefaults adds the suggested entries whose names are not in the library yet:
// the tagent skill (tagentSkill is its SKILL.md) and the playwright MCP server.
// A name already present is reported as exists and never overwritten. The MCP
// server is not approved: it stays unlaunchable until the user approves it.
func AddDefaults(root, tagentSkill string) ([]Result, error) {
	var out []Result
	skill := Result{Kind: "skill", Name: "tagent", Status: "imported"}
	switch err := writeSkill(root, "tagent", tagentSkill); err {
	case nil:
	case ErrExists:
		skill.Status = "exists"
	default:
		return out, err
	}
	out = append(out, skill)
	server := Result{Kind: "mcp", Name: "playwright", Status: "imported", Note: "approve it before a role can use it"}
	s := Server{Name: "playwright", Command: "npx", Args: []string{"@playwright/mcp@latest"}}
	switch _, err := AddServer(root, s, false); err {
	case nil:
	case ErrExists:
		server.Status, server.Note = "exists", ""
	default:
		return out, err
	}
	return append(out, server), nil
}
