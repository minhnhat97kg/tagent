package web

import (
	"encoding/base64"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"tagent/internal/apppath"
	"tagent/internal/tasks"
)

// mediaDir is the one folder a pane may read images from: <config dir>/media. It is never created here.
func mediaDir() string {
	d := filepath.Join(apppath.ConfigDir(), "media")
	if !filepath.IsAbs(d) {
		return ""
	}
	return d
}

const maxVRM = 128 << 20

// serveVRM writes a .vrm (a glTF binary) as {"url":"data:model/gltf-binary;base64,..."}, encoding while it streams so
// the file is never held twice in memory.
func serveVRM(w http.ResponseWriter, f *os.File, size int64, head []byte) {
	if size > maxVRM {
		http.Error(w, "vrm exceeds 128 MiB", http.StatusRequestEntityTooLarge)
		return
	}
	if len(head) < 4 || string(head[:4]) != "glTF" {
		http.Error(w, "not a glTF binary (.vrm)", http.StatusUnsupportedMediaType)
		return
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	io.WriteString(w, `{"url":"data:model/gltf-binary;base64,`)
	enc := base64.NewEncoder(base64.StdEncoding, w)
	io.Copy(enc, io.LimitReader(f, maxVRM))
	enc.Close()
	io.WriteString(w, `"}`)
}

// media is GET /api/media?path=: an image (or a .vrm model) under <config dir>/media, as a JSON data URL. The pane bridge is
// JSON-only and a sandboxed <img> carries no cookie, so the bytes travel in the reply.
func (s *server) media(w http.ResponseWriter, r *http.Request) {
	dir := mediaDir()
	name := strings.TrimSpace(r.URL.Query().Get("path"))
	if dir == "" || name == "" {
		http.NotFound(w, r)
		return
	}
	if strings.HasPrefix(name, "~/") {
		home, err := os.UserHomeDir()
		if err != nil {
			http.NotFound(w, r)
			return
		}
		name = filepath.Join(home, name[2:])
	}
	if !filepath.IsAbs(name) {
		name = filepath.Join(dir, name)
	}
	rel, err := filepath.Rel(dir, name)
	if err != nil || !filepath.IsLocal(rel) {
		http.NotFound(w, r)
		return
	}
	f, err := tasks.OpenConfined(dir, rel)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		http.NotFound(w, r)
		return
	}
	if st.Size() > maxUpload {
		http.Error(w, "image exceeds 10 MiB", http.StatusRequestEntityTooLarge)
		return
	}
	head := make([]byte, 512)
	n, _ := io.ReadFull(f, head)
	if strings.EqualFold(filepath.Ext(rel), ".vrm") {
		serveVRM(w, f, st.Size(), head[:n])
		return
	}
	kind := http.DetectContentType(head[:n])
	if !imageTypes[kind] {
		http.Error(w, "not a png, jpeg, gif or webp image", http.StatusUnsupportedMediaType)
		return
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		http.NotFound(w, r)
		return
	}
	data, err := io.ReadAll(io.LimitReader(f, maxUpload+1))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	if len(data) > maxUpload {
		http.Error(w, "image exceeds 10 MiB", http.StatusRequestEntityTooLarge)
		return
	}
	writeJSON(w, map[string]string{"url": "data:" + kind + ";base64," + base64.StdEncoding.EncodeToString(data)})
}
