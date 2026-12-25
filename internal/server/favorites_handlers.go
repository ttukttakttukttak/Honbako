package server

import (
	"encoding/json"
	"io"
	"math/rand"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"hitomi-docker/internal/auth"
	"hitomi-docker/internal/lrr"
)

func (s *Server) handleGetFavorites(w http.ResponseWriter, r *http.Request, _ *auth.SessionUser) {
	page := clampInt(queryInt(r, "page", 1), 1, 1000000)
	perPage := clampInt(queryInt(r, "per_page", 24), 1, 60)
	sortMode := queryStr(r, "sort", "latest")
	owned := queryStr(r, "owned", "all")
	seed := int64(queryInt(r, "seed", 0))

	allIDs := s.db.GetFavoriteIDs()
	ownedSet := s.lib.OwnedIDSet()
	for gid := range s.db.GetLRRArcIDByGalleryIDs(allIDs) {
		ownedSet[gid] = struct{}{}
	}
	ownedCount := 0
	for _, gid := range allIDs {
		if _, ok := ownedSet[gid]; ok {
			ownedCount++
		}
	}
	missingCount := len(allIDs) - ownedCount

	var ids []int
	switch owned {
	case "missing":
		for _, gid := range allIDs {
			if _, ok := ownedSet[gid]; !ok {
				ids = append(ids, gid)
			}
		}
	case "owned":
		for _, gid := range allIDs {
			if _, ok := ownedSet[gid]; ok {
				ids = append(ids, gid)
			}
		}
	default:
		ids = append([]int(nil), allIDs...)
	}

	switch sortMode {
	case "latest":
		sort.Sort(sort.Reverse(sort.IntSlice(ids)))
	case "oldest":
		sort.Ints(ids)
	case "random":
		if seed == 0 {
			seed = time.Now().Unix()
		}
		rng := rand.New(rand.NewSource(seed))
		rng.Shuffle(len(ids), func(i, j int) { ids[i], ids[j] = ids[j], ids[i] })
	}

	total := len(ids)
	start := (page - 1) * perPage
	var sliceIDs []int
	if start < total {
		end := start + perPage
		if end > total {
			end = total
		}
		sliceIDs = ids[start:end]
	}
	items := s.enrichGalleryIDs(r.Context(), sliceIDs, false)
	totalPages := 0
	if total > 0 {
		totalPages = (total + perPage - 1) / perPage
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"total":         total,
		"total_all":     len(allIDs),
		"owned_count":   ownedCount,
		"missing_count": missingCount,
		"page":          page,
		"per_page":      perPage,
		"total_pages":   totalPages,
		"items":         items,
	})
}

func (s *Server) handleAddFavorite(w http.ResponseWriter, r *http.Request, _ *auth.SessionUser) {
	var payload struct {
		GalleryID int `json:"gallery_id"`
	}
	if err := decodeJSON(r, &payload); err != nil || payload.GalleryID <= 0 {
		writeError(w, http.StatusBadRequest, "유효하지 않은 품번입니다.")
		return
	}
	s.db.AddFavorite(payload.GalleryID)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleClearFavorites(w http.ResponseWriter, r *http.Request, _ *auth.SessionUser) {
	removed := s.db.ClearFavorites()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "removed": removed})
}

func (s *Server) handleRemoveFavorite(w http.ResponseWriter, r *http.Request, _ *auth.SessionUser) {
	gid, err := strconv.Atoi(r.PathValue("gallery_id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "유효하지 않은 품번입니다.")
		return
	}
	s.db.RemoveFavorite(gid)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleFavoritesDownloadMissing(w http.ResponseWriter, r *http.Request, _ *auth.SessionUser) {
	allIDs := s.db.GetFavoriteIDs()
	ownedSet := s.lib.OwnedIDSet()
	for gid := range s.db.GetLRRArcIDByGalleryIDs(allIDs) {
		ownedSet[gid] = struct{}{}
	}
	stagedSet := s.stagedIDSet()

	var missing []int
	for _, gid := range allIDs {
		if _, ok := ownedSet[gid]; ok {
			continue
		}
		if _, ok := stagedSet[gid]; ok {
			continue
		}
		missing = append(missing, gid)
	}
	queued := 0
	alreadyQueued := 0
	for _, gid := range missing {
		res := s.dlMgr.Enqueue(gid)
		if res["status"] == "already_queued" {
			alreadyQueued++
		} else {
			queued++
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":             true,
		"total_missing":  len(missing),
		"queued":         queued,
		"already_queued": alreadyQueued,
	})
}

func (s *Server) handleFavoritesPreviewBackup(w http.ResponseWriter, r *http.Request, _ *auth.SessionUser) {
	if err := r.ParseMultipartForm(64 << 20); err != nil {
		writeError(w, http.StatusBadRequest, "백업 파일을 업로드하세요.")
		return
	}
	file, header, err := r.FormFile("file")
	if err != nil {
		writeError(w, http.StatusBadRequest, "백업 파일을 업로드하세요.")
		return
	}
	defer file.Close()
	raw, err := io.ReadAll(file)
	if err != nil {
		writeError(w, http.StatusBadRequest, "백업 파일 읽기 실패")
		return
	}
	fname := ""
	if header != nil {
		fname = header.Filename
	}
	parsed, err := lrr.ParseAnyFavoritesBackup(fname, raw, s.db)
	if err != nil {
		writeError(w, http.StatusBadRequest, "백업 파일 파싱 실패: "+err.Error())
		return
	}

	catsOut := []map[string]any{}
	if cats, ok := parsed["categories"].([]map[string]any); ok {
		for _, c := range cats {
			catsOut = append(catsOut, map[string]any{
				"id":            c["id"],
				"name":          c["name"],
				"total_items":   c["total_items"],
				"matched_count": c["matched_count"],
			})
		}
	}
	favTagsCount := 0
	if ft, ok := parsed["favorite_tags"].([]string); ok {
		favTagsCount = len(ft)
	}
	skippedNonFav, _ := parsed["skipped_non_favorites"].(int)

	writeJSON(w, http.StatusOK, map[string]any{
		"ok":                    true,
		"format":                parsed["format"],
		"total_items":           parsed["total_items"],
		"skipped_non_favorites": skippedNonFav,
		"matched_total":         parsed["matched_total"],
		"favorite_tags_count":   favTagsCount,
		"categories":            catsOut,
	})
}

func (s *Server) handleFavoritesImportBackup(w http.ResponseWriter, r *http.Request, _ *auth.SessionUser) {
	if err := r.ParseMultipartForm(64 << 20); err != nil {
		writeError(w, http.StatusBadRequest, "백업 파일을 업로드하세요.")
		return
	}
	file, header, err := r.FormFile("file")
	if err != nil {
		writeError(w, http.StatusBadRequest, "백업 파일을 업로드하세요.")
		return
	}
	defer file.Close()
	raw, err := io.ReadAll(file)
	if err != nil {
		writeError(w, http.StatusBadRequest, "백업 파일 읽기 실패")
		return
	}
	fname := ""
	if header != nil {
		fname = header.Filename
	}
	parsed, err := lrr.ParseAnyFavoritesBackup(fname, raw, s.db)
	if err != nil {
		writeError(w, http.StatusBadRequest, "백업 파일 파싱 실패: "+err.Error())
		return
	}

	catIDsStr := strings.TrimSpace(r.FormValue("category_ids"))
	selected := make(map[string]struct{})
	if catIDsStr != "" {
		var arr []any
		if err := json.Unmarshal([]byte(catIDsStr), &arr); err == nil {
			for _, x := range arr {
				if sv, ok := x.(string); ok && sv != "" {
					selected[sv] = struct{}{}
				}
			}
		} else {
			for _, x := range strings.Split(catIDsStr, ",") {
				if xs := strings.TrimSpace(x); xs != "" {
					selected[xs] = struct{}{}
				}
			}
		}
	}

	var gidsToAdd []int
	seen := make(map[int]struct{})
	cats, _ := parsed["categories"].([]map[string]any)
	if len(selected) > 0 && len(cats) > 0 {
		for _, c := range cats {
			cid, _ := c["id"].(string)
			if _, ok := selected[cid]; !ok {
				continue
			}
			if gids, ok := c["gallery_ids"].([]int); ok {
				for _, gid := range gids {
					if _, dup := seen[gid]; !dup {
						seen[gid] = struct{}{}
						gidsToAdd = append(gidsToAdd, gid)
					}
				}
			}
		}
	} else if allGIDs, ok := parsed["all_gallery_ids"].([]int); ok {
		gidsToAdd = allGIDs
	}

	tagsToAdd, _ := parsed["favorite_tags"].([]string)
	addedFavs, addedTags := s.db.ImportPupilBackup(gidsToAdd, tagsToAdd)
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":                  true,
		"format":              parsed["format"],
		"selected_count":      len(gidsToAdd),
		"added_favorites":     addedFavs,
		"added_favorite_tags": addedTags,
	})
}

func (s *Server) handleGetFavoriteTags(w http.ResponseWriter, r *http.Request, _ *auth.SessionUser) {
	tags := s.db.GetFavoriteTags()
	items := make([]map[string]string, 0, len(tags))
	for _, t := range tags {
		items = append(items, map[string]string{
			"tag": t,
			"ko":  s.tagDict.Translate(t),
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) handleAddFavoriteTag(w http.ResponseWriter, r *http.Request, _ *auth.SessionUser) {
	var payload struct {
		Tag string `json:"tag"`
	}
	if err := decodeJSON(r, &payload); err != nil {
		writeError(w, http.StatusBadRequest, "잘못된 요청 형식입니다.")
		return
	}
	s.db.AddFavoriteTag(payload.Tag)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleRemoveFavoriteTag(w http.ResponseWriter, r *http.Request, _ *auth.SessionUser) {
	tag := queryStr(r, "tag", "")
	if tag == "" {
		writeError(w, http.StatusBadRequest, "태그를 지정하세요.")
		return
	}
	s.db.RemoveFavoriteTag(tag)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleImportPupil(w http.ResponseWriter, r *http.Request, _ *auth.SessionUser) {
	if err := r.ParseMultipartForm(32 << 20); err != nil {
		writeError(w, http.StatusBadRequest, "JSON 파일을 업로드하세요.")
		return
	}
	file, _, err := r.FormFile("file")
	if err != nil {
		writeError(w, http.StatusBadRequest, "JSON 파일을 업로드하세요.")
		return
	}
	defer file.Close()
	raw, err := io.ReadAll(file)
	if err != nil {
		writeError(w, http.StatusBadRequest, "파일 읽기 실패")
		return
	}
	var data struct {
		Favorites    []int    `json:"favorites"`
		FavoriteTags []string `json:"favorite_tags"`
	}
	if err := json.Unmarshal(raw, &data); err != nil {
		writeError(w, http.StatusBadRequest, "백업 파일 파싱 실패: "+err.Error())
		return
	}
	addedFavs, addedTags := s.db.ImportPupilBackup(data.Favorites, data.FavoriteTags)
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":                  true,
		"added_favorites":     addedFavs,
		"added_favorite_tags": addedTags,
	})
}

func (s *Server) handleImportPupilJSON(w http.ResponseWriter, r *http.Request, _ *auth.SessionUser) {
	var payload struct {
		Favorites    []int    `json:"favorites"`
		FavoriteTags []string `json:"favorite_tags"`
	}
	if err := decodeJSON(r, &payload); err != nil {
		writeError(w, http.StatusBadRequest, "잘못된 요청 형식입니다.")
		return
	}
	addedFavs, addedTags := s.db.ImportPupilBackup(payload.Favorites, payload.FavoriteTags)
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":                  true,
		"added_favorites":     addedFavs,
		"added_favorite_tags": addedTags,
	})
}

func (s *Server) handleExportPupil(w http.ResponseWriter, r *http.Request, _ *auth.SessionUser) {
	data := s.db.ExportPupilBackup()
	w.Header().Set("Content-Disposition", `attachment; filename="pupil-backup.json"`)
	writeJSON(w, http.StatusOK, data)
}

// --- Read Later ---

func (s *Server) handleGetReadLater(w http.ResponseWriter, r *http.Request, _ *auth.SessionUser) {
	page := clampInt(queryInt(r, "page", 1), 1, 1000000)
	perPage := clampInt(queryInt(r, "per_page", 24), 1, 60)
	ids := s.db.GetReadLaterIDs()
	total := len(ids)
	start := (page - 1) * perPage
	var sliceIDs []int
	if start < total {
		end := start + perPage
		if end > total {
			end = total
		}
		sliceIDs = ids[start:end]
	}
	items := s.enrichGalleryIDs(r.Context(), sliceIDs, false)
	totalPages := 0
	if total > 0 {
		totalPages = (total + perPage - 1) / perPage
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"total":       total,
		"page":        page,
		"per_page":    perPage,
		"total_pages": totalPages,
		"items":       items,
	})
}

func (s *Server) handleAddReadLater(w http.ResponseWriter, r *http.Request, _ *auth.SessionUser) {
	var payload struct {
		GalleryID int `json:"gallery_id"`
	}
	if err := decodeJSON(r, &payload); err != nil || payload.GalleryID <= 0 {
		writeError(w, http.StatusBadRequest, "유효하지 않은 품번입니다.")
		return
	}
	s.db.AddReadLater(payload.GalleryID)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleRemoveReadLater(w http.ResponseWriter, r *http.Request, _ *auth.SessionUser) {
	gid, err := strconv.Atoi(r.PathValue("gallery_id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "유효하지 않은 품번입니다.")
		return
	}
	s.db.RemoveReadLater(gid)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// --- History ---

func (s *Server) handleGetHistory(w http.ResponseWriter, r *http.Request, _ *auth.SessionUser) {
	page := clampInt(queryInt(r, "page", 1), 1, 1000000)
	perPage := clampInt(queryInt(r, "per_page", 24), 1, 60)
	rows := s.db.GetHistory(500)
	total := len(rows)
	start := (page - 1) * perPage
	var sliceRows []int
	metaMap := make(map[int][2]int64)
	if start < total {
		end := start + perPage
		if end > total {
			end = total
		}
		for _, hr := range rows[start:end] {
			sliceRows = append(sliceRows, hr.GalleryID)
			metaMap[hr.GalleryID] = [2]int64{int64(hr.LastPage), hr.ViewedAt}
		}
	}
	items := s.enrichGalleryIDs(r.Context(), sliceRows, false)
	for _, item := range items {
		if id, ok := item["id"].(int); ok {
			if m, exists := metaMap[id]; exists {
				item["last_page"] = int(m[0])
				item["viewed_at"] = m[1]
			}
		}
	}
	totalPages := 0
	if total > 0 {
		totalPages = (total + perPage - 1) / perPage
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"total":       total,
		"page":        page,
		"per_page":    perPage,
		"total_pages": totalPages,
		"items":       items,
	})
}

func (s *Server) handleRecordHistory(w http.ResponseWriter, r *http.Request, _ *auth.SessionUser) {
	var payload struct {
		GalleryID  int `json:"gallery_id"`
		LastPage   int `json:"last_page"`
		TotalPages int `json:"total_pages"`
	}
	if err := decodeJSON(r, &payload); err != nil || payload.GalleryID <= 0 {
		writeError(w, http.StatusBadRequest, "유효하지 않은 요청입니다.")
		return
	}
	s.db.RecordHistory(payload.GalleryID, payload.LastPage, payload.TotalPages)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleRemoveHistory(w http.ResponseWriter, r *http.Request, _ *auth.SessionUser) {
	gid, err := strconv.Atoi(r.PathValue("gallery_id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "유효하지 않은 품번입니다.")
		return
	}
	s.db.RemoveHistory(gid)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleClearHistory(w http.ResponseWriter, r *http.Request, _ *auth.SessionUser) {
	s.db.ClearHistory()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}
