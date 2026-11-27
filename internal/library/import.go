package library

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

// ErrExists means the name is already in the library, so nothing was written.
var ErrExists = errors.New("already in the library")

// ErrInvalid means the skill or server cannot be in the library as given.
var ErrInvalid = errors.New("invalid library entry")

var serverName = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

var envVar = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// maxSkillBytes caps one imported skill, so a stray large directory is not copied into the repo.
const maxSkillBytes = 20 << 20

// Candidate is a skill or MCP server on this machine that the library can import.
// Err blocks the import; Note says what was changed on the way. Server has its
// env values replaced by ${NAME} references, so it never holds a secret.
type Candidate struct {
	Kind    string  `json:"kind"`
	Name    string  `json:"name"`
	Source  string  `json:"source"`
	Exists  bool    `json:"exists"`
	Err     string  `json:"error,omitempty"`
	Note    string  `json:"note,omitempty"`
	Command string  `json:"command,omitempty"`
	Server  *Server `json:"-"` // args stay server-side: they can carry secrets
	path    string
}

// Selection names one candidate to import.
type Selection struct {
	Kind string `json:"kind"`
	Name string `json:"name"`
}

// Result is the outcome of one Selection: imported, replaced, exists or error.
type Result struct {
	Kind   string `json:"kind"`
	Name   string `json:"name"`
	Status string `json:"status"`
	Error  string `json:"error,omitempty"`
	Note   string `json:"note,omitempty"`
}

// Scan lists the skills and MCP servers Import can copy in: the harness skill
// directories and the MCP servers of the project's .mcp.json and ~/.claude.json.
// It writes nothing. A malformed source is a warning, and the others are still listed.
func Scan(home, root string) ([]Candidate, []string, error) {
	lib, err := Load(root)
	if err != nil {
		return nil, nil, err
	}
	var out []Candidate
	for _, s := range ListNative(home, root) {
		// ListNative names the skill by its directory entry, which is the name claude uses
		// for its override, so a symlinked skill keeps that name.
		name := s.Name
		c := Candidate{Kind: "skill", Name: name, Source: s.Source, path: s.Path, Exists: libraryHasSkill(root, lib, name)}
		if !skillName.MatchString(name) {
			c.Err = fmt.Sprintf("skill name %q: use letters, digits, ., - and _", name)
		}
		out = append(out, c)
	}
	var warnings []string
	seen := map[string]bool{}
	add := func(servers map[string]map[string]any, source string) {
		names := make([]string, 0, len(servers))
		for name := range servers {
			names = append(names, name)
		}
		sort.Strings(names)
		for _, name := range names {
			if seen[name] { // the first source wins, as in findMCPServer
				continue
			}
			seen[name] = true
			c := serverCandidate(name, servers[name], source)
			_, c.Exists = lib.Servers[name]
			out = append(out, c)
		}
	}
	project, w := readMCPDoc(filepath.Join(root, ".mcp.json"))
	warnings = appendWarn(warnings, w)
	add(project.MCPServers, "mcp-project")
	claude, w := readMCPDoc(filepath.Join(home, ".claude.json"))
	warnings = appendWarn(warnings, w)
	add(claude.Projects[root].MCPServers, "claude-project")
	add(claude.MCPServers, "claude-user")
	return out, warnings, nil
}

func appendWarn(list []string, w string) []string {
	if w == "" {
		return list
	}
	return append(list, w)
}

func libraryHasSkill(root string, lib *Library, name string) bool {
	if _, ok := lib.Skills[name]; ok {
		return true
	}
	_, err := os.Stat(filepath.Join(root, ".tasks", "library", "skills", name))
	return err == nil
}

// mcpDoc is the part of a Claude-style JSON file that holds MCP servers.
type mcpDoc struct {
	MCPServers map[string]map[string]any `json:"mcpServers"`
	Projects   map[string]struct {
		MCPServers map[string]map[string]any `json:"mcpServers"`
	} `json:"projects"`
}

// readMCPDoc reads a file of MCP servers. A missing file is empty; a malformed
// one returns a warning and no servers, so the other sources are still scanned.
func readMCPDoc(file string) (mcpDoc, string) {
	var doc mcpDoc
	b, err := os.ReadFile(file)
	if os.IsNotExist(err) {
		return doc, ""
	}
	if err != nil {
		return mcpDoc{}, filepath.Base(file) + ": " + err.Error()
	}
	if err := json.Unmarshal(b, &doc); err != nil {
		return mcpDoc{}, filepath.Base(file) + " is not valid JSON; its MCP servers were skipped"
	}
	return doc, ""
}

// serverCandidate turns one harness MCP entry into a candidate. Literal env
// values are never copied: a key that is a valid variable name becomes ${KEY}.
func serverCandidate(name string, raw map[string]any, source string) Candidate {
	c := Candidate{Kind: "mcp", Name: name, Source: source}
	s := Server{Name: name, Env: map[string]string{}}
	fail := func(msg string) Candidate {
		c.Err = msg
		return c
	}
	if !serverName.MatchString(name) {
		return fail("name must use letters, digits, - and _")
	}
	if name == "tagent" {
		return fail("tagent is the generated server name")
	}
	cmd, _ := raw["command"].(string)
	if cmd == "" {
		return fail("not a stdio server (no command); url and sse servers are not imported")
	}
	s.Command = cmd
	rawArgs, _ := raw["args"].([]any)
	for _, a := range rawArgs {
		str, ok := a.(string)
		if !ok {
			return fail("args must be strings")
		}
		s.Args = append(s.Args, str)
	}
	if flag, bad := secretArg(s.Args); bad {
		return fail("args hold a secret (" + flag + "); move it to an env variable by hand")
	}
	env, _ := raw["env"].(map[string]any)
	keys := make([]string, 0, len(env))
	for k := range env {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var redacted []string
	for _, k := range keys {
		val, _ := env[k].(string)
		switch {
		case envRef.MatchString(val):
			s.Env[k] = val
		case envVar.MatchString(k):
			s.Env[k] = "${" + k + "}"
			redacted = append(redacted, k)
		default:
			return fail(fmt.Sprintf("env %s is not a valid variable name", k))
		}
	}
	if len(redacted) > 0 {
		c.Note = "env values not copied; export " + strings.Join(redacted, ", ") + " before launch"
	}
	c.Server = &s
	c.Command = cmd
	return c
}

// secretKeyWords mark an argument whose value is probably a credential.
var secretKeyWords = []string{"token", "key", "secret", "password", "passwd", "pass", "auth", "credential"}

// tokenShaped matches credential prefixes that need no flag name.
var tokenShaped = regexp.MustCompile(`^(ghp_|gho_|github_pat_|sk-|xox[abp]-|AKIA)`)

// secretArg reports the flag of the first argument that looks like it carries a
// credential, as "--token" or "--token=...", or "" and false. Values are never returned.
func secretArg(args []string) (string, bool) {
	secretName := func(name string) bool {
		name = strings.ToLower(strings.TrimLeft(name, "-"))
		for _, w := range secretKeyWords {
			if strings.Contains(name, w) {
				return true
			}
		}
		return false
	}
	for i, a := range args {
		if tokenShaped.MatchString(a) {
			return "a token-shaped value", true
		}
		name, value, hasEq := strings.Cut(a, "=")
		if strings.HasPrefix(a, "-") && secretName(name) && (hasEq && value != "" || !hasEq && i+1 < len(args)) {
			return name, true
		}
	}
	return "", false
}

// Import copies the selected candidates into .tasks/library. Each name is looked
// up in a fresh Scan, so callers pass names, never paths. A name already in the
// library is left alone unless replace is set. One failed item does not stop the
// others. An imported MCP server is not approved: the user approves it.
func Import(home, root string, sel []Selection, replace bool) ([]Result, error) {
	cands, _, err := Scan(home, root)
	if err != nil {
		return nil, err
	}
	out := make([]Result, 0, len(sel))
	for _, want := range sel {
		r := Result{Kind: want.Kind, Name: want.Name}
		c, ok := findCandidate(cands, want.Kind, want.Name)
		switch {
		case !ok:
			r.Status, r.Error = "error", "not found on this machine"
		case c.Err != "":
			r.Status, r.Error = "error", c.Err
		case c.Exists && !replace:
			r.Status = "exists"
		default:
			if err := importCandidate(root, c, replace); err != nil {
				r.Status, r.Error = "error", err.Error()
				break
			}
			r.Status, r.Note = "imported", c.Note
			if c.Exists {
				r.Status = "replaced"
			}
		}
		out = append(out, r)
	}
	return out, nil
}

func findCandidate(cands []Candidate, kind, name string) (Candidate, bool) {
	for _, c := range cands {
		if c.Kind == kind && c.Name == name {
			return c, true
		}
	}
	return Candidate{}, false
}

func importCandidate(root string, c Candidate, replace bool) error {
	if c.Kind == "skill" {
		return copySkill(c.path, filepath.Join(root, ".tasks", "library", "skills", c.Name), replace)
	}
	_, err := AddServer(root, *c.Server, replace)
	return err
}

// copySkill copies the skill directory src to dst. The copy is staged in a
// temporary directory and renamed into place, so a failed copy leaves nothing in
// the library. With replace, the old dst is kept until the new one is in place.
func copySkill(src, dst string, replace bool) error {
	parent := filepath.Dir(dst)
	if err := os.MkdirAll(parent, 0755); err != nil {
		return err
	}
	tmp, err := os.MkdirTemp(parent, ".import-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	staged := filepath.Join(tmp, "skill")
	if err := copyTree(src, staged); err != nil {
		return err
	}
	old := ""
	if _, err := os.Lstat(dst); err == nil {
		if !replace {
			return ErrExists
		}
		old = filepath.Join(tmp, "old")
		if err := os.Rename(dst, old); err != nil {
			return err
		}
	}
	if err := os.Rename(staged, dst); err != nil {
		if old != "" {
			os.Rename(old, dst)
		}
		return err
	}
	return nil
}

// copyTree copies the regular files of src into dst. Symlinks are followed to
// regular files only, so a link to a directory is skipped and cannot loop.
func copyTree(src, dst string) error {
	var total int64
	return filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, p)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0755)
		}
		info, err := os.Stat(p)
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return nil
		}
		total += info.Size()
		if total > maxSkillBytes {
			return fmt.Errorf("skill is larger than %d MB", maxSkillBytes>>20)
		}
		return copyFile(p, target, info.Mode().Perm()|0600)
	})
}

func copyFile(src, dst string, perm fs.FileMode) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, perm)
	if err != nil {
		return err
	}
	_, werr := io.Copy(out, in)
	if err := out.Close(); werr == nil {
		werr = err
	}
	return werr
}

// AddSkill creates an empty skill in the library: a SKILL.md with its name in
// frontmatter. An existing skill of that name is ErrExists and is not touched.
func AddSkill(root, name string) error {
	return writeSkill(root, name, "---\nname: "+name+"\ndescription: Describe when to use this skill.\n---\n")
}

// writeSkill creates the skill name with the SKILL.md body. An existing skill is ErrExists.
func writeSkill(root, name, body string) error {
	if !skillName.MatchString(name) {
		return fmt.Errorf("%w: skill name %q: use letters, digits, ., - and _", ErrInvalid, name)
	}
	dir := filepath.Join(root, ".tasks", "library", "skills", name)
	if _, err := os.Stat(dir); err == nil {
		return ErrExists
	}
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte(body), 0644)
}

// AddServer writes s to .tasks/library/mcp.yml, or replaces the server of that
// name when replace is set; without replace an existing name is ErrExists. It
// never approves the server: approval is recorded per fingerprint by the user.
// A mcp.yml with invalid entries is not rewritten, since that would drop them.
func AddServer(root string, s Server, replace bool) (bool, error) {
	if !serverName.MatchString(s.Name) || s.Name == "tagent" || s.Command == "" {
		return false, fmt.Errorf("%w: name must use letters, digits, - and _ (not tagent), and command is required", ErrInvalid)
	}
	for k, v := range s.Env {
		if !envRef.MatchString(v) {
			return false, fmt.Errorf("%w: env %s must reference ${VAR}", ErrInvalid, k)
		}
	}
	lib, err := Load(root)
	if err != nil {
		return false, err
	}
	for k := range lib.Invalid {
		if strings.HasPrefix(k, "mcp") {
			return false, fmt.Errorf("mcp.yml has an invalid entry (%s); fix it before adding a server", k)
		}
	}
	_, exists := lib.Servers[s.Name]
	if exists && !replace {
		return true, ErrExists
	}
	s.Approved = false
	lib.Servers[s.Name] = s
	names := make([]string, 0, len(lib.Servers))
	for name := range lib.Servers {
		names = append(names, name)
	}
	sort.Strings(names)
	entries := make([]Server, 0, len(names))
	for _, name := range names {
		entries = append(entries, lib.Servers[name])
	}
	data, err := yaml.Marshal(struct {
		Servers []Server `yaml:"servers"`
	}{entries})
	if err != nil {
		return exists, err
	}
	base := filepath.Join(root, ".tasks", "library")
	if err := os.MkdirAll(base, 0755); err != nil {
		return exists, err
	}
	return exists, os.WriteFile(filepath.Join(base, "mcp.yml"), data, 0644)
}
