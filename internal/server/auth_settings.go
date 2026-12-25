package server

import (
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"

	"hitomi-docker/internal/auth"
	"hitomi-docker/internal/mem"
)

var md5HexRe = regexp.MustCompile(`^[0-9a-fA-F]{32}$`)

func parseJSONDict(raw string) map[string]any {
	var m map[string]any
	if err := json.Unmarshal([]byte(raw), &m); err != nil || m == nil {
		return map[string]any{}
	}
	return m
}

// --- Auth ---

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	var payload struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := decodeJSON(r, &payload); err != nil {
		writeError(w, http.StatusBadRequest, "잘못된 요청 형식입니다.")
		return
	}
	ip := auth.GetClientIP(r)
	if s.authMgr.Limiter.IsBlocked(ip) {
		writeError(w, http.StatusTooManyRequests, "로그인 시도가 너무 많습니다. 5분 후 다시 시도하세요.")
		return
	}
	user := s.authMgr.AuthenticateUser(payload.Username, payload.Password)
	if user == nil {
		s.authMgr.Limiter.RecordFailure(ip)
		writeError(w, http.StatusUnauthorized, "아이디 또는 비밀번호가 올바르지 않습니다.")
		return
	}
	s.authMgr.Limiter.Reset(ip)
	_, signed, err := s.authMgr.CreateSession(user.ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "세션 생성에 실패했습니다.")
		return
	}
	s.authMgr.SetSessionCookie(w, r, signed)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "username": user.Username})
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	s.authMgr.DestroySession(r)
	s.authMgr.ClearSessionCookie(w, r)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleMe(w http.ResponseWriter, r *http.Request) {
	needsSetup := !s.db.HasAnyUser()
	user := s.authMgr.GetSessionUser(r)
	if user == nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"authenticated": false,
			"username":      nil,
			"needs_setup":   needsSetup,
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"authenticated": true,
		"username":      user.Username,
		"needs_setup":   false,
	})
}

func (s *Server) handleSetup(w http.ResponseWriter, r *http.Request) {
	if s.db.HasAnyUser() {
		writeError(w, http.StatusForbidden, "초기 관리자 계정이 이미 설정되어 있습니다.")
		return
	}
	var payload struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := decodeJSON(r, &payload); err != nil {
		writeError(w, http.StatusBadRequest, "잘못된 요청 형식입니다.")
		return
	}
	uname := strings.TrimSpace(payload.Username)
	if len(uname) < 2 || len(payload.Password) < 4 {
		writeError(w, http.StatusBadRequest, "아이디는 2자 이상, 비밀번호는 4자 이상 입력하세요.")
		return
	}
	user := s.db.CreateInitialAdmin(uname, payload.Password)
	if user == nil {
		writeError(w, http.StatusForbidden, "초기 관리자 계정이 이미 설정되어 있습니다.")
		return
	}
	_, signed, err := s.authMgr.CreateSession(user.ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "세션 생성에 실패했습니다.")
		return
	}
	s.authMgr.SetSessionCookie(w, r, signed)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "username": user.Username})
}

func (s *Server) handleChangePassword(w http.ResponseWriter, r *http.Request, user *auth.SessionUser) {
	var payload struct {
		CurrentPassword string `json:"current_password"`
		NewPassword     string `json:"new_password"`
	}
	if err := decodeJSON(r, &payload); err != nil {
		writeError(w, http.StatusBadRequest, "잘못된 요청 형식입니다.")
		return
	}
	if len(payload.NewPassword) < 4 || len(payload.NewPassword) > 128 {
		writeError(w, http.StatusBadRequest, "새 비밀번호는 4~128자 사이여야 합니다.")
		return
	}
	if !s.db.ChangePassword(user.ID, payload.CurrentPassword, payload.NewPassword, user.TokenHash) {
		writeError(w, http.StatusBadRequest, "현재 비밀번호가 올바르지 않습니다.")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// --- Health & Ad Hashes ---

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"status": "ok"})
}

func (s *Server) handleListAdHashes(w http.ResponseWriter, r *http.Request, _ *auth.SessionUser) {
	writeJSON(w, http.StatusOK, map[string]any{"items": s.db.ListAdHashes()})
}

func (s *Server) handleAddAdHash(w http.ResponseWriter, r *http.Request, _ *auth.SessionUser) {
	var payload struct {
		MD5  string `json:"md5"`
		Note string `json:"note"`
	}
	if err := decodeJSON(r, &payload); err != nil {
		writeError(w, http.StatusBadRequest, "잘못된 요청 형식입니다.")
		return
	}
	h := strings.ToLower(strings.TrimSpace(payload.MD5))
	if !md5HexRe.MatchString(h) {
		writeError(w, http.StatusBadRequest, "유효한 32자리 MD5 해시가 아닙니다.")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "item": s.db.AddAdHash(h, payload.Note)})
}

func (s *Server) handleUploadAdHash(w http.ResponseWriter, r *http.Request, _ *auth.SessionUser) {
	if err := r.ParseMultipartForm(32 << 20); err != nil {
		writeError(w, http.StatusBadRequest, "파일 업로드 파싱 실패")
		return
	}
	file, header, err := r.FormFile("file")
	if err != nil {
		writeError(w, http.StatusBadRequest, "파일을 업로드하세요.")
		return
	}
	defer file.Close()
	data, err := io.ReadAll(file)
	if err != nil || len(data) == 0 {
		writeError(w, http.StatusBadRequest, "빈 파일입니다.")
		return
	}
	sum := md5.Sum(data)
	h := hex.EncodeToString(sum[:])
	note := strings.TrimSpace(r.FormValue("note"))
	if note == "" {
		fname := "image"
		if header != nil && header.Filename != "" {
			fname = header.Filename
		}
		note = "업로드: " + fname
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "item": s.db.AddAdHash(h, note)})
}

func (s *Server) handleDeleteAdHash(w http.ResponseWriter, r *http.Request, _ *auth.SessionUser) {
	s.db.DeleteAdHash(r.PathValue("md5"))
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// --- Stats & GC ---

func (s *Server) handleStats(w http.ResponseWriter, r *http.Request, _ *auth.SessionUser) {
	data := s.db.GetStats()
	data["hitomi_index"] = s.hitomiIdx.GetBounds(false)
	data["staging_count"] = len(s.stagedIDSet())
	data["memory"] = mem.GetStats()
	writeJSON(w, http.StatusOK, data)
}

func (s *Server) handleSystemGC(w http.ResponseWriter, r *http.Request, _ *auth.SessionUser) {
	before := mem.GetStats()
	s.hitomiClient.ClearCaches()
	s.db.ShrinkMemory()
	res := mem.ReleaseMemory()
	after := mem.GetStats()
	out := map[string]any{
		"ok":     true,
		"before": before,
		"after":  after,
	}
	for k, v := range res {
		out[k] = v
	}
	writeJSON(w, http.StatusOK, out)
}

// --- Settings ---

func (s *Server) buildSettingsResponse() map[string]any {
	st := s.db.GetSettings()
	dlConc, err := strconv.Atoi(st["download_concurrency"])
	if err != nil || dlConc <= 0 {
		dlConc = s.cfg.DownloadConcurrency
	}
	zw, err := strconv.Atoi(st["zip_workers"])
	if err != nil || zw <= 0 {
		zw = s.cfg.ZipWorkers
	}
	syncInt, err := strconv.Atoi(st["index_sync_interval"])
	if err != nil || syncInt < 300 {
		syncInt = s.cfg.IndexSyncIntervalSeconds
	}
	webtoonScroll := st["webtoon_scroll_mode"]
	if webtoonScroll == "" {
		webtoonScroll = "smooth"
	}
	return map[string]any{
		"default_language":      st["default_language"],
		"include_artist_prefix": strings.ToLower(st["include_artist_prefix"]) == "true",
		"use_japanese_title":    strings.ToLower(st["use_japanese_title"]) == "true",
		"skip_duplicates":       strings.ToLower(st["skip_duplicates"]) == "true",
		"reader_mode":           st["reader_mode"],
		"webtoon_scroll_mode":   webtoonScroll,
		"view_mode":             st["view_mode"],
		"download_format":       st["download_format"],
		"lanraragi_url":         st["lanraragi_url"],
		"lanraragi_api_key_set": st["lanraragi_api_key"] != "",
		"lanraragi_api_key":     "",
		"auto_index_sync":       strings.ToLower(st["auto_index_sync"]) == "true",
		"default_exclude_tags":  st["default_exclude_tags"],
		"show_preview":          strings.ToLower(st["show_preview"]) == "true",
		"show_tags":             strings.ToLower(st["show_tags"]) == "true",
		"translate_tags":        strings.ToLower(st["translate_tags"]) == "true",
		"exclude_webtoon":       strings.ToLower(st["exclude_webtoon"]) == "true",
		"lrr_view_mode":         st["lrr_view_mode"],
		"saved_search_filters":  parseJSONDict(st["saved_search_filters"]),
		"saved_lrr_filters":     parseJSONDict(st["saved_lrr_filters"]),
		"download_concurrency":  dlConc,
		"zip_workers":           zw,
		"index_sync_interval":   syncInt,
	}
}

func (s *Server) handleGetSettings(w http.ResponseWriter, r *http.Request, _ *auth.SessionUser) {
	writeJSON(w, http.StatusOK, s.buildSettingsResponse())
}

func (s *Server) handleUpdateSettings(w http.ResponseWriter, r *http.Request, _ *auth.SessionUser) {
	var raw map[string]any
	if err := decodeJSON(r, &raw); err != nil {
		writeError(w, http.StatusBadRequest, "잘못된 요청 형식입니다.")
		return
	}
	updates := make(map[string]string)

	strFields := []string{
		"default_language", "reader_mode", "webtoon_scroll_mode", "view_mode",
		"download_format", "lanraragi_url", "default_exclude_tags", "lrr_view_mode",
	}
	for _, k := range strFields {
		if v, ok := raw[k]; ok && v != nil {
			if sv, ok := v.(string); ok {
				updates[k] = sv
			}
		}
	}
	boolFields := []string{
		"include_artist_prefix", "use_japanese_title", "skip_duplicates",
		"auto_index_sync", "show_preview", "show_tags", "translate_tags", "exclude_webtoon",
	}
	for _, k := range boolFields {
		if v, ok := raw[k]; ok && v != nil {
			switch bv := v.(type) {
			case bool:
				if bv {
					updates[k] = "true"
				} else {
					updates[k] = "false"
				}
			case string:
				updates[k] = strings.ToLower(strings.TrimSpace(bv))
			}
		}
	}
	if v, ok := raw["saved_search_filters"]; ok && v != nil {
		if b, err := json.Marshal(v); err == nil {
			updates["saved_search_filters"] = string(b)
		}
	}
	if v, ok := raw["saved_lrr_filters"]; ok && v != nil {
		if b, err := json.Marshal(v); err == nil {
			updates["saved_lrr_filters"] = string(b)
		}
	}
	if v, ok := raw["download_concurrency"]; ok && v != nil {
		if n, ok := jsonToInt(v); ok {
			if n < 1 {
				n = 1
			}
			if n > 16 {
				n = 16
			}
			updates["download_concurrency"] = strconv.Itoa(n)
		}
	}
	if v, ok := raw["zip_workers"]; ok && v != nil {
		if n, ok := jsonToInt(v); ok {
			if n < 1 {
				n = 1
			}
			if n > 16 {
				n = 16
			}
			updates["zip_workers"] = strconv.Itoa(n)
		}
	}
	if v, ok := raw["index_sync_interval"]; ok && v != nil {
		if n, ok := jsonToInt(v); ok {
			if n < 300 {
				n = 300
			}
			updates["index_sync_interval"] = strconv.Itoa(n)
		}
	}
	if v, ok := raw["lanraragi_api_key"]; ok && v != nil {
		if sv, ok := v.(string); ok && sv != "" {
			updates["lanraragi_api_key"] = strings.TrimSpace(sv)
		}
	}

	if len(updates) > 0 {
		s.db.SetSettings(updates)
	}
	writeJSON(w, http.StatusOK, s.buildSettingsResponse())
}
