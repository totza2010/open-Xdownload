package httpapi

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/chenbin3625/open-Xdownload/internal/storage"
)

func (s *Server) listAPITokens(w http.ResponseWriter, r *http.Request) {
	items, err := s.store.ListAPITokens(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, items)
}

func (s *Server) createAPIToken(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name          string `json:"name"`
		Scopes        string `json:"scopes"`
		ExpiresInDays int    `json:"expiresInDays"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	var expiresAt *time.Time
	if req.ExpiresInDays > 0 {
		t := time.Now().UTC().AddDate(0, 0, min(req.ExpiresInDays, 3650))
		expiresAt = &t
	}
	token, plaintext, err := s.store.CreateAPIToken(r.Context(), req.Name, req.Scopes, expiresAt)
	if err != nil {
		writeStorageError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{
		"token":     token,
		"plaintext": plaintext,
	})
}

func (s *Server) deleteAPIToken(w http.ResponseWriter, r *http.Request) {
	id, err := parseID(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if err := s.store.DeleteAPIToken(r.Context(), id); err != nil {
		writeStorageError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// userscriptPath is served without login: userscript managers fetch it themselves, for
// installing and for updates, and have no session. The script holds no account data.
const userscriptPath = "/api/extensions/userscript.user.js"

//go:embed userscript.js
var userscriptSource string

// userscriptLanguage picks the language built into the script; "auto" follows the browser.
func userscriptLanguage(r *http.Request) string {
	switch requested := strings.ToLower(r.URL.Query().Get("lang")); {
	case strings.HasPrefix(requested, "en"):
		return "en"
	case strings.HasPrefix(requested, "zh"):
		return "zh"
	default:
		return "auto"
	}
}

func (s *Server) serveUserscript(w http.ResponseWriter, r *http.Request) {
	scheme := "http"
	if r.TLS != nil || strings.EqualFold(strings.TrimSpace(r.Header.Get("X-Forwarded-Proto")), "https") {
		scheme = "https"
	}
	base := scheme + "://" + r.Host
	origin, err := json.Marshal(base)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	script := strings.NewReplacer(
		"\r\n", "\n",
		"__OXD_BASE__", string(origin),
		"__OXD_SCRIPT_URL__", base+userscriptPath+"?lang="+userscriptLanguage(r),
		"__OXD_LANG__", `"`+userscriptLanguage(r)+`"`,
	).Replace(userscriptSource)

	w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
	// Inline: userscript managers then offer to install the script.
	w.Header().Set("Content-Disposition", `inline; filename="open-xdownload.user.js"`)
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write([]byte(asciiScript(script)))
}

// asciiScript writes everything outside ASCII as JavaScript escapes, so that copying the
// script or reading it with the wrong charset cannot damage it.
func asciiScript(source string) string {
	var out strings.Builder
	out.Grow(len(source))
	for _, unit := range utf16.Encode([]rune(source)) {
		if unit < utf8.RuneSelf {
			out.WriteByte(byte(unit))
		} else {
			fmt.Fprintf(&out, `\u%04x`, unit)
		}
	}
	return out.String()
}

func writeStorageError(w http.ResponseWriter, err error) {
	var uf *storage.UserFacingError
	if err != nil {
		if ok := asUserFacingError(err, &uf); ok {
			writeError(w, uf.Status, err)
			return
		}
	}
	writeError(w, http.StatusInternalServerError, err)
}

func asUserFacingError(err error, target **storage.UserFacingError) bool {
	for err != nil {
		if uf, ok := err.(*storage.UserFacingError); ok {
			*target = uf
			return true
		}
		u, ok := err.(interface{ Unwrap() error })
		if !ok {
			break
		}
		err = u.Unwrap()
	}
	return false
}
