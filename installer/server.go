package main

// Local HTTP server for the portable installer UI.
// Ported from alien_installer/server.py.

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"unicode"
)

const maxUpload = 128 * 1024 * 1024

var assetMIME = map[string]string{
	".html": "text/html; charset=utf-8",
	".css":  "text/css; charset=utf-8",
	".js":   "text/javascript; charset=utf-8",
	".ttf":  "font/ttf",
	".svg":  "image/svg+xml",
}

type installerServer struct {
	engine *InstallerEngine
	token  string
}

func newInstallerServer(engine *InstallerEngine) (*installerServer, error) {
	tokenBytes := make([]byte, 24)
	if _, err := rand.Read(tokenBytes); err != nil {
		return nil, err
	}
	return &installerServer{
		engine: engine,
		token:  base64.RawURLEncoding.EncodeToString(tokenBytes),
	}, nil
}

func (s *installerServer) send(w http.ResponseWriter, status int, body []byte, contentType string, extra map[string]string) {
	h := w.Header()
	h.Set("Content-Type", contentType)
	h.Set("Content-Length", strconv.Itoa(len(body)))
	h.Set("Cache-Control", "no-store")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("Content-Security-Policy",
		"default-src 'self'; img-src 'self' data:; style-src 'self'; "+
			"script-src 'self'; connect-src 'self'; font-src 'self'; "+
			"frame-ancestors 'none'; base-uri 'none'; form-action 'none'")
	for k, v := range extra {
		h.Set(k, v)
	}
	w.WriteHeader(status)
	_, _ = w.Write(body)
}

func (s *installerServer) writeJSON(w http.ResponseWriter, status int, payload map[string]any) {
	data, err := marshalCompact(payload)
	if err != nil {
		data = []byte(`{"ok":false,"error":"JSON encoding failed"}`)
		status = 500
	}
	s.send(w, status, data, "application/json; charset=utf-8", nil)
}

func (s *installerServer) errorJSON(w http.ResponseWriter, status int, message string) {
	s.writeJSON(w, status, map[string]any{"ok": false, "error": message})
}

func (s *installerServer) respondError(w http.ResponseWriter, err error) {
	var ie *InstallerError
	if errors.As(err, &ie) {
		s.errorJSON(w, 400, ie.Msg)
		return
	}
	fmt.Fprintf(os.Stderr, "unexpected error: %v\n", err)
	name := "error"
	t := reflect.TypeOf(err)
	if t != nil {
		if t.Kind() == reflect.Ptr {
			t = t.Elem()
		}
		name = t.Name()
	}
	s.errorJSON(w, 500, fmt.Sprintf("Unexpected error: %s: %s", name, errorMessage(err)))
}

func readJSONBody(r *http.Request) (map[string]any, error) {
	cl := r.Header.Get("Content-Length")
	length := 0
	if cl != "" {
		n, err := strconv.Atoi(cl)
		if err != nil {
			return nil, ierr("Invalid content length")
		}
		length = n
	}
	if length <= 0 {
		_, _ = io.Copy(io.Discard, io.LimitReader(r.Body, 1024*1024))
		return map[string]any{}, nil
	}
	if length > 1024*1024 {
		return nil, ierr("Request body is too large")
	}
	buf := make([]byte, length)
	if _, err := io.ReadFull(r.Body, buf); err != nil {
		return nil, ierr("Invalid JSON body")
	}
	var data any
	if err := json.Unmarshal(buf, &data); err != nil {
		return nil, ierr("Invalid JSON body")
	}
	obj, ok := data.(map[string]any)
	if !ok || obj == nil {
		return nil, ierr("JSON body must be an object")
	}
	return obj, nil
}

func (s *installerServer) serveAsset(w http.ResponseWriter, rel string) {
	if rel == "" || strings.Contains(rel, "..") || strings.HasPrefix(rel, "/") ||
		strings.Contains(rel, "\\") || strings.ContainsRune(rel, 0) {
		s.errorJSON(w, 404, "Not found")
		return
	}
	full := "assets/" + rel
	st, err := fs.Stat(embeddedFS, full)
	if err != nil || st.IsDir() {
		s.errorJSON(w, 404, "Not found")
		return
	}
	data, err := fs.ReadFile(embeddedFS, full)
	if err != nil {
		s.errorJSON(w, 404, "Not found")
		return
	}
	ext := strings.ToLower(filepath.Ext(full))
	contentType := assetMIME[ext]
	if contentType == "" {
		contentType = mime.TypeByExtension(ext)
		if contentType == "" {
			contentType = "application/octet-stream"
		}
	}
	s.send(w, 200, data, contentType, nil)
}

func (s *installerServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		urlPath := r.URL.Path
		if urlPath == "/api/state" {
			s.writeJSON(w, 200, map[string]any{"ok": true, "state": s.engine.stateJSON()})
			return
		}
		if urlPath == "/" || urlPath == "/index.html" {
			data, err := fs.ReadFile(embeddedFS, "assets/index.html")
			if err != nil {
				s.errorJSON(w, 404, "Not found")
				return
			}
			html := strings.ReplaceAll(string(data), "__ALIEN_TOKEN__", s.token)
			s.send(w, 200, []byte(html), assetMIME[".html"], nil)
			return
		}
		if strings.HasPrefix(urlPath, "/assets/") {
			s.serveAsset(w, strings.TrimPrefix(urlPath, "/assets/"))
			return
		}
		s.errorJSON(w, 404, "Not found")
	case http.MethodPost:
		s.handlePost(w, r)
	default:
		s.errorJSON(w, 404, "Not found")
	}
}

func (s *installerServer) handlePost(w http.ResponseWriter, r *http.Request) {
	if subtle.ConstantTimeCompare([]byte(r.Header.Get("X-Alien-Token")), []byte(s.token)) != 1 {
		// Drain the small JSON body so Windows does not reset the connection
		// while the client is still writing it.
		_, _ = io.Copy(io.Discard, io.LimitReader(r.Body, 1024*1024))
		s.errorJSON(w, 403, "Invalid local session token. Reload the page.")
		return
	}
	urlPath := r.URL.Path
	if urlPath == "/api/image/upload" {
		s.handleUpload(w, r)
		return
	}
	body, err := readJSONBody(r)
	if err != nil {
		s.respondError(w, err)
		return
	}
	switch urlPath {
	case "/api/mode":
		err = s.engine.setMode(body)
	case "/api/probe":
		err = s.engine.probe(body)
	case "/api/root":
		err = s.engine.runRoot(body)
	case "/api/backup":
		err = s.engine.backupRouter(body)
	case "/api/extras":
		err = s.engine.saveExtras(body)
	case "/api/setup":
		err = s.engine.saveSetup(body)
	case "/api/install":
		err = s.engine.installRouter(body)
	case "/api/restore":
		err = s.engine.restoreRouter(body)
	case "/api/post-install":
		err = s.engine.postInstall(body)
	case "/api/reset":
		err = s.engine.reset()
	default:
		s.errorJSON(w, 404, "Unknown API endpoint")
		return
	}
	if err != nil {
		s.respondError(w, err)
		return
	}
	s.writeJSON(w, 200, map[string]any{"ok": true, "state": s.engine.stateJSON()})
}

func (s *installerServer) handleUpload(w http.ResponseWriter, r *http.Request) {
	length := 0
	if cl := r.Header.Get("Content-Length"); cl != "" {
		if n, err := strconv.Atoi(cl); err == nil {
			length = n
		}
	}
	if length <= 0 || length > maxUpload {
		s.errorJSON(w, 400, "Image upload is empty or too large")
		return
	}
	rawName := r.Header.Get("X-Filename")
	if rawName == "" {
		rawName = "sysupgrade.bin"
	}
	normalized := strings.ReplaceAll(rawName, "\\", "/")
	base := path.Base(normalized)
	var filtered strings.Builder
	for _, ch := range base {
		if unicode.IsLetter(ch) || unicode.IsDigit(ch) || ch == '.' || ch == '_' || ch == '-' {
			filtered.WriteRune(ch)
		}
	}
	safe := filtered.String()
	if safe == "" {
		safe = "sysupgrade.bin"
	}
	randBytes := make([]byte, 4)
	_, _ = rand.Read(randBytes)
	target := filepath.Join(s.engine.tempDir, fmt.Sprintf("upload-%s-%s", hex.EncodeToString(randBytes), safe))
	f, err := os.Create(target)
	if err != nil {
		s.respondError(w, err)
		return
	}
	remaining := int64(length)
	buf := make([]byte, 1024*1024)
	var ioErr error
	for remaining > 0 {
		want := int64(len(buf))
		if remaining < want {
			want = remaining
		}
		n, readErr := r.Body.Read(buf[:want])
		if n > 0 {
			if _, writeErr := f.Write(buf[:n]); writeErr != nil {
				ioErr = writeErr
				break
			}
			remaining -= int64(n)
		}
		if readErr != nil {
			if readErr == io.EOF {
				break
			}
			ioErr = readErr
			break
		}
	}
	closeErr := f.Close()
	if ioErr != nil {
		_ = os.Remove(target)
		s.respondError(w, ioErr)
		return
	}
	if closeErr != nil {
		_ = os.Remove(target)
		s.respondError(w, closeErr)
		return
	}
	if remaining > 0 {
		_ = os.Remove(target)
		s.errorJSON(w, 400, "Upload ended before the full file arrived")
		return
	}
	if err := s.engine.uploadImage(target); err != nil {
		_ = os.Remove(target)
		s.respondError(w, err)
		return
	}
	s.writeJSON(w, 200, map[string]any{"ok": true, "state": s.engine.stateJSON()})
}
