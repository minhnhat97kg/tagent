package web

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"regexp"

	"tagent/internal/library"
	"tagent/internal/skill"

	"gopkg.in/yaml.v3"
)

var libraryName = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

type libraryListing struct {
	Skills  []library.Skill   `json:"skills"`
	Servers []library.Server  `json:"servers"`
	Invalid map[string]string `json:"invalid"`
}

func (s *server) libraryAPI(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		cookie, err := r.Cookie("tmux_agent")
		if err != nil || !s.ok(cookie.Value) {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
	}
	lib, err := library.Load(s.dir)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if r.Method == http.MethodGet {
		out := libraryListing{Invalid: map[string]string{}}
		for _, v := range lib.Skills {
			out.Skills = append(out.Skills, v)
		}
		home, _ := os.UserHomeDir()
		for _, v := range library.ListNative(home, s.dir) {
			if _, shadowed := lib.Skills[v.Name]; !shadowed {
				out.Skills = append(out.Skills, v)
			}
		}
		state, _ := os.UserConfigDir()
		state = filepath.Join(state, "tagent")
		for _, v := range lib.Servers {
			v.Approved, _ = library.Approved(state, v)
			out.Servers = append(out.Servers, v)
		}
		for k, v := range lib.Invalid {
			out.Invalid[k] = v.Error()
		}
		json.NewEncoder(w).Encode(out)
		return
	}
	kind, name := r.PathValue("kind"), r.PathValue("name")
	if name != "" && !libraryName.MatchString(name) {
		http.Error(w, "invalid library name", http.StatusBadRequest)
		return
	}
	state, _ := os.UserConfigDir()
	state = filepath.Join(state, "tagent")
	if r.Method == http.MethodPost && kind == "approve" {
		v, ok := lib.Servers[name]
		if !ok {
			http.Error(w, "MCP server not found", 404)
			return
		}
		if err := library.Approve(state, v); err != nil {
			http.Error(w, err.Error(), 500)
			return
		}
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if r.Method == http.MethodPost {
		var body struct {
			Type    string         `json:"type"`
			Skill   string         `json:"skill"`
			Server  library.Server `json:"server"`
			Replace bool           `json:"replace"`
		}
		if json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&body) != nil {
			http.Error(w, "invalid JSON", 400)
			return
		}
		switch body.Type {
		case "skill":
			if err := library.AddSkill(s.dir, body.Skill); err != nil {
				libraryWriteError(w, err)
				return
			}
		case "mcp":
			if _, err := library.AddServer(s.dir, body.Server, body.Replace); err != nil {
				libraryWriteError(w, err)
				return
			}
		default:
			http.Error(w, "type must be skill or mcp", 400)
			return
		}
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if r.Method == http.MethodDelete {
		base := filepath.Join(s.dir, ".tasks", "library")
		if kind == "skills" {
			if _, ok := lib.Skills[name]; !ok {
				http.Error(w, "skill not found", 404)
				return
			}
			err = os.RemoveAll(filepath.Join(base, "skills", name))
		} else if kind == "mcp" {
			if _, ok := lib.Servers[name]; !ok {
				http.Error(w, "server not found", 404)
				return
			}
			delete(lib.Servers, name)
			var entries []library.Server
			for _, v := range lib.Servers {
				entries = append(entries, v)
			}
			var data []byte
			data, err = yaml.Marshal(struct {
				Servers []library.Server `yaml:"servers"`
			}{entries})
			if err == nil {
				err = os.WriteFile(filepath.Join(base, "mcp.yml"), data, 0644)
			}
		} else {
			http.Error(w, "unknown library type", 400)
			return
		}
		if err != nil {
			http.Error(w, err.Error(), 500)
			return
		}
		w.WriteHeader(http.StatusNoContent)
		return
	}
	http.Error(w, "method not allowed", 405)
}

// libraryWriteError maps a library write failure to its status: 409 when the name
// is taken, 400 for an invalid entry, and 500 otherwise.
func libraryWriteError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, library.ErrExists):
		http.Error(w, err.Error(), http.StatusConflict)
	case errors.Is(err, library.ErrInvalid):
		http.Error(w, err.Error(), http.StatusBadRequest)
	default:
		http.Error(w, err.Error(), http.StatusInternalServerError)
	}
}

// libraryDefaultsAPI adds the suggested entries (POST /api/library/defaults).
// Names already in the library are reported as exists.
func (s *server) libraryDefaultsAPI(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	cookie, err := r.Cookie("tmux_agent")
	if err != nil || !s.ok(cookie.Value) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	results, err := library.AddDefaults(s.dir, skill.Render("tagent"))
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	json.NewEncoder(w).Encode(map[string]any{"results": results})
}

// libraryImportAPI lists what can be imported from this machine (GET) and imports
// the named selections (POST). The POST body names items; it never carries a path.
func (s *server) libraryImportAPI(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if r.Method == http.MethodPost {
		cookie, err := r.Cookie("tmux_agent")
		if err != nil || !s.ok(cookie.Value) {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
	}
	home, _ := os.UserHomeDir()
	if r.Method == http.MethodGet {
		cands, warnings, err := library.Scan(home, s.dir)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		if warnings == nil {
			warnings = []string{}
		}
		if cands == nil {
			cands = []library.Candidate{}
		}
		json.NewEncoder(w).Encode(map[string]any{"candidates": cands, "warnings": warnings})
		return
	}
	var body struct {
		Items   []library.Selection `json:"items"`
		Replace bool                `json:"replace"`
	}
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&body) != nil {
		http.Error(w, "invalid JSON", http.StatusBadRequest)
		return
	}
	results, err := library.Import(home, s.dir, body.Items, body.Replace)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	json.NewEncoder(w).Encode(map[string]any{"results": results})
}
