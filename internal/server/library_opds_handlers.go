package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"hitomi-docker/internal/auth"
	"hitomi-docker/internal/db"
	"hitomi-docker/internal/lrr"
)

// --- LANraragi-Compatible REST API ---

func (s *Server) handleLRRInfo(w http.ResponseWriter, r *http.Request, _ *auth.SessionUser) {
	writeJSON(w, http.StatusOK, map[string]any{
		"name":                   "Honbako Library",
		"motd":                   "Integrated Hitomi Viewer + LANraragi-compatible Server",
		"version":                "0.9.3",
		"version_name":           "Honbako LRR",
		"version_desc":           "Compatible with Mihon LANraragi extension and OPDS(PSE)",
		"total_archives":         s.db.CountLRRArchives(),
		"total_pages_read":       0,
		"has_password":           1,
		"debug_mode":             0,
		"nofun_mode":             1,
		"archives_per_page":      100,
		"server_resizes_images":  0,
		"server_tracks_progress": 1,
		"cache_last_cleared":     time.Now().Unix(),
		"excluded_namespaces":    []string{},
	})
}

func (s *Server) handleLRRSearch(w http.ResponseWriter, r *http.Request, _ *auth.SessionUser) {
	length := queryInt(r, "length", 100)
	if length == 0 {
		length = 100
	}
	res := lrr.SearchLRRArchives(s.db, lrr.SearchOptions{
		Filter:        queryStr(r, "filter", ""),
		CategoryID:    queryStr(r, "category", ""),
		Start:         queryInt(r, "start", 0),
		Length:        length,
		SortBy:        queryStr(r, "sortby", "date_added"),
		Order:         queryStr(r, "order", "desc"),
		NewOnly:       queryBool(r, "newonly"),
		UntaggedOnly:  queryBool(r, "untaggedonly"),
		HideCompleted: queryBool(r, "hidecompleted"),
	})
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleLRRSearchRandom(w http.ResponseWriter, r *http.Request, _ *auth.SessionUser) {
	count := clampInt(queryInt(r, "count", 1), 1, 200)
	res := lrr.SearchLRRArchives(s.db, lrr.SearchOptions{
		Filter:        queryStr(r, "filter", ""),
		CategoryID:    queryStr(r, "category", ""),
		NewOnly:       queryBool(r, "newonly"),
		UntaggedOnly:  queryBool(r, "untaggedonly"),
		HideCompleted: queryBool(r, "hidecompleted"),
		RandomCount:   count,
	})
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleLRRCategories(w http.ResponseWriter, r *http.Request, _ *auth.SessionUser) {
	cats := s.db.ListLRRCategories()
	favGIDs := s.db.GetFavoriteIDs()
	favArcIDs := []string{}
	if len(favGIDs) > 0 {
		for _, arcid := range s.db.GetLRRArcIDByGalleryIDs(favGIDs) {
			favArcIDs = append(favArcIDs, arcid)
		}
	}
	nowStr := strconv.FormatInt(time.Now().Unix(), 10)
	out := make([]map[string]any, 0, len(cats)+1)
	out = append(out, map[string]any{
		"id":        lrr.CatFavoritesID,
		"name":      "★ 즐겨찾기",
		"search":    "",
		"archives":  favArcIDs,
		"pinned":    "1",
		"last_used": nowStr,
	})
	for _, c := range cats {
		pinned := "0"
		if c.Pinned != 0 {
			pinned = "1"
		}
		lastUsed := nowStr
		if c.CreatedAt > 0 {
			lastUsed = strconv.FormatInt(c.CreatedAt, 10)
		}
		out = append(out, map[string]any{
			"id":        c.ID,
			"name":      c.Name,
			"search":    c.Search,
			"archives":  c.Archives,
			"pinned":    pinned,
			"last_used": lastUsed,
		})
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleLRRGetCategory(w http.ResponseWriter, r *http.Request, _ *auth.SessionUser) {
	catID := r.PathValue("cat_id")
	nowStr := strconv.FormatInt(time.Now().Unix(), 10)
	if lrr.IsFavoritesCatID(catID) {
		favGIDs := s.db.GetFavoriteIDs()
		favArcIDs := []string{}
		if len(favGIDs) > 0 {
			for _, arcid := range s.db.GetLRRArcIDByGalleryIDs(favGIDs) {
				favArcIDs = append(favArcIDs, arcid)
			}
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"id":        lrr.CatFavoritesID,
			"name":      "★ 즐겨찾기",
			"search":    "",
			"archives":  favArcIDs,
			"pinned":    "1",
			"last_used": nowStr,
		})
		return
	}
	cat := s.db.GetLRRCategory(catID)
	if cat == nil {
		writeError(w, http.StatusNotFound, "카테고리를 찾을 수 없습니다.")
		return
	}
	pinned := "0"
	if cat.Pinned != 0 {
		pinned = "1"
	}
	lastUsed := nowStr
	if cat.CreatedAt > 0 {
		lastUsed = strconv.FormatInt(cat.CreatedAt, 10)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"id":        cat.ID,
		"name":      cat.Name,
		"search":    cat.Search,
		"archives":  cat.Archives,
		"pinned":    pinned,
		"last_used": lastUsed,
	})
}

func (s *Server) handleLRRCreateCategory(w http.ResponseWriter, r *http.Request, _ *auth.SessionUser) {
	var payload struct {
		Name     string   `json:"name"`
		Search   string   `json:"search"`
		Archives []string `json:"archives"`
		Pinned   int      `json:"pinned"`
	}
	if err := decodeJSON(r, &payload); err != nil {
		writeError(w, http.StatusBadRequest, "잘못된 요청 형식입니다.")
		return
	}
	if strings.TrimSpace(payload.Name) == "" {
		writeError(w, http.StatusBadRequest, "카테고리 이름을 입력하세요.")
		return
	}
	cid := fmt.Sprintf("SET_%d", time.Now().UnixMilli())
	cat := s.db.UpsertLRRCategory(cid, payload.Name, payload.Search, payload.Archives, payload.Pinned)
	writeJSON(w, http.StatusOK, map[string]any{
		"operation":   "create_category",
		"category_id": cat.ID,
		"success":     1,
		"category":    cat,
	})
}

func (s *Server) handleLRRUpdateCategory(w http.ResponseWriter, r *http.Request, _ *auth.SessionUser) {
	catID := r.PathValue("cat_id")
	var payload struct {
		Name     string   `json:"name"`
		Search   string   `json:"search"`
		Archives []string `json:"archives"`
		Pinned   int      `json:"pinned"`
	}
	if err := decodeJSON(r, &payload); err != nil {
		writeError(w, http.StatusBadRequest, "잘못된 요청 형식입니다.")
		return
	}
	cat := s.db.UpsertLRRCategory(catID, payload.Name, payload.Search, payload.Archives, payload.Pinned)
	writeJSON(w, http.StatusOK, map[string]any{
		"operation": "update_category",
		"success":   1,
		"category":  cat,
	})
}

func (s *Server) handleLRRDeleteCategory(w http.ResponseWriter, r *http.Request, _ *auth.SessionUser) {
	s.db.DeleteLRRCategory(r.PathValue("cat_id"))
	writeJSON(w, http.StatusOK, map[string]any{"operation": "delete_category", "success": 1})
}

func (s *Server) handleLRRAllArchives(w http.ResponseWriter, r *http.Request, _ *auth.SessionUser) {
	res := lrr.SearchLRRArchives(s.db, lrr.SearchOptions{Start: 0, Length: -1})
	writeJSON(w, http.StatusOK, res.Data)
}

func (s *Server) handleLRRArchiveMetadata(w http.ResponseWriter, r *http.Request, _ *auth.SessionUser) {
	arc := s.db.GetLRRArchive(r.PathValue("arcid"))
	if arc == nil {
		writeError(w, http.StatusNotFound, "Archive not found")
		return
	}
	var toc []any
	if err := json.Unmarshal([]byte(arc.TocJSON), &toc); err != nil || toc == nil {
		toc = []any{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"arcid":        arc.ArcID,
		"title":        arc.Title,
		"tags":         arc.Tags,
		"summary":      arc.Summary,
		"isnew":        arc.IsNew != 0,
		"pagecount":    arc.PageCount,
		"progress":     arc.Progress,
		"lastreadtime": arc.LastRead,
		"extension":    "zip",
		"filename":     arc.Filename,
		"gallery_id":   arc.GalleryID,
		"toc":          toc,
	})
}

func (s *Server) handleLRRUpdateMetadata(w http.ResponseWriter, r *http.Request, _ *auth.SessionUser) {
	arcid := r.PathValue("arcid")
	var title, tags, summary *string
	ct := r.Header.Get("Content-Type")
	if strings.Contains(ct, "application/json") {
		var body map[string]any
		if err := decodeJSON(r, &body); err != nil {
			writeError(w, http.StatusBadRequest, "잘못된 요청 형식입니다.")
			return
		}
		if v, ok := body["title"]; ok && v != nil {
			sv := fmt.Sprint(v)
			title = &sv
		}
		if v, ok := body["tags"]; ok && v != nil {
			sv := fmt.Sprint(v)
			tags = &sv
		}
		if v, ok := body["summary"]; ok && v != nil {
			sv := fmt.Sprint(v)
			summary = &sv
		}
	} else {
		_ = r.ParseMultipartForm(8 << 20)
		_ = r.ParseForm()
		if _, ok := r.Form["title"]; ok {
			sv := r.FormValue("title")
			title = &sv
		}
		if _, ok := r.Form["tags"]; ok {
			sv := r.FormValue("tags")
			tags = &sv
		}
		if _, ok := r.Form["summary"]; ok {
			sv := r.FormValue("summary")
			summary = &sv
		}
	}
	if !s.db.UpdateLRRMetadata(arcid, title, tags, summary) {
		writeError(w, http.StatusNotFound, "Archive not found")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"operation": "update_metadata", "success": 1})
}

func (s *Server) handleLRRClearIsNew(w http.ResponseWriter, r *http.Request, _ *auth.SessionUser) {
	arcid := r.PathValue("arcid")
	s.db.SetLRRIsNew(arcid, 0)
	writeJSON(w, http.StatusOK, map[string]any{"operation": "clear_new", "id": arcid, "success": 1})
}

func (s *Server) handleLRRUpdateProgress(w http.ResponseWriter, r *http.Request, _ *auth.SessionUser) {
	arcid := r.PathValue("arcid")
	page, err := strconv.Atoi(r.PathValue("page"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "Invalid page")
		return
	}
	if !s.db.UpdateLRRProgress(arcid, page) {
		writeError(w, http.StatusNotFound, "Archive not found")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"operation": "update_progress", "id": arcid, "page": page, "success": 1})
}

func (s *Server) handleLRRArchiveFiles(w http.ResponseWriter, r *http.Request, _ *auth.SessionUser) {
	arcid := r.PathValue("arcid")
	arc := s.db.GetLRRArchive(arcid)
	if arc == nil {
		writeError(w, http.StatusNotFound, "Archive not found")
		return
	}
	zpath := s.resolveArchiveZipPath(*arc)
	if zpath == "" {
		writeError(w, http.StatusNotFound, "Archive ZIP file missing on disk")
		return
	}
	pages := lrr.ListZipPages(zpath, arcid)
	urls := make([]string, 0, len(pages))
	for _, p := range pages {
		urls = append(urls, "/api/archives/"+arcid+"/page?path="+url.QueryEscape(p))
	}
	writeJSON(w, http.StatusOK, map[string]any{"pages": urls, "job": nil})
}

func (s *Server) handleLRRArchivePage(w http.ResponseWriter, r *http.Request, _ *auth.SessionUser) {
	arcid := r.PathValue("arcid")
	pagePath := r.URL.Query().Get("path")
	if pagePath == "" {
		writeError(w, http.StatusBadRequest, "path query parameter required")
		return
	}
	arc := s.db.GetLRRArchive(arcid)
	if arc == nil {
		writeError(w, http.StatusNotFound, "Archive not found")
		return
	}
	zpath := s.resolveArchiveZipPath(*arc)
	if zpath == "" {
		writeError(w, http.StatusNotFound, "ZIP file missing")
		return
	}
	data, mt, err := lrr.ReadZipPage(zpath, pagePath)
	if err != nil {
		if errors.Is(err, lrr.ErrPageNotFound) {
			writeError(w, http.StatusNotFound, "Page not found inside ZIP")
		} else {
			writeError(w, http.StatusInternalServerError, err.Error())
		}
		return
	}
	w.Header().Set("Content-Type", mt)
	w.Header().Set("Cache-Control", "private, max-age=86400")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}

func (s *Server) handleLRRArchiveThumbnail(w http.ResponseWriter, r *http.Request, _ *auth.SessionUser) {
	arcid := r.PathValue("arcid")
	zpath := ""
	if arcid != strings.Repeat("0", 40) {
		if arc := s.db.GetLRRArchive(arcid); arc != nil {
			zpath = s.resolveArchiveZipPath(*arc)
		}
	}
	data, mt := lrr.GetOrCreateThumbnail(s.cfg, arcid, zpath)
	w.Header().Set("Content-Type", mt)
	w.Header().Set("Cache-Control", "private, max-age=86400")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}

func (s *Server) handleLRRArchiveDownload(w http.ResponseWriter, r *http.Request, _ *auth.SessionUser) {
	arcid := r.PathValue("arcid")
	arc := s.db.GetLRRArchive(arcid)
	if arc == nil {
		writeError(w, http.StatusNotFound, "Archive not found")
		return
	}
	zpath := s.resolveArchiveZipPath(*arc)
	if zpath == "" {
		writeError(w, http.StatusNotFound, "ZIP file missing")
		return
	}
	fname := filepath.Base(zpath)
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"; filename*=UTF-8''%s`, strings.ReplaceAll(fname, `"`, "_"), url.PathEscape(fname)))
	http.ServeFile(w, r, zpath)
}

func (s *Server) handleLRRDeleteArchive(w http.ResponseWriter, r *http.Request, _ *auth.SessionUser) {
	arcid := r.PathValue("arcid")
	arc := s.db.GetLRRArchive(arcid)
	if arc == nil {
		writeError(w, http.StatusNotFound, "Archive not found")
		return
	}
	if queryInt(r, "delete_file", 0) != 0 {
		if zpath := s.resolveArchiveZipPath(*arc); zpath != "" {
			_ = os.Remove(zpath)
		}
	}
	s.db.DeleteLRRArchive(arcid)
	s.lib.Scan(true)
	writeJSON(w, http.StatusOK, map[string]any{"operation": "delete_archive", "success": 1})
}

// --- LRR Management Helpers ---

func (s *Server) handleLRRImportBackup(w http.ResponseWriter, r *http.Request, _ *auth.SessionUser) {
	if err := r.ParseMultipartForm(128 << 20); err != nil {
		writeError(w, http.StatusBadRequest, "LANraragi 백업 JSON 파일을 업로드하세요.")
		return
	}
	file, _, err := r.FormFile("file")
	if err != nil {
		writeError(w, http.StatusBadRequest, "LANraragi 백업 JSON 파일을 업로드하세요.")
		return
	}
	defer file.Close()
	raw, err := io.ReadAll(file)
	if err != nil {
		writeError(w, http.StatusBadRequest, "파일 읽기 실패")
		return
	}
	var data map[string]any
	if err := json.Unmarshal(raw, &data); err != nil {
		writeError(w, http.StatusBadRequest, "가져오기 실패: "+err.Error())
		return
	}
	res := lrr.ImportLRRBackup(data, s.cfg.LibraryDir, s.db)
	out := map[string]any{"ok": true}
	for k, v := range res {
		out[k] = v
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleLRRExportBackup(w http.ResponseWriter, r *http.Request, _ *auth.SessionUser) {
	data := lrr.ExportLRRBackup(s.db)
	if queryBool(r, "pretty") {
		b, _ := json.MarshalIndent(data, "", "  ")
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Content-Disposition", `attachment; filename="lrr-backup-pretty.json"`)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(b)
		return
	}
	w.Header().Set("Content-Disposition", `attachment; filename="lrr-backup.json"`)
	writeJSON(w, http.StatusOK, data)
}

func (s *Server) handleLRRClearAllNew(w http.ResponseWriter, r *http.Request, _ *auth.SessionUser) {
	cleared := s.db.ClearAllLRRIsNew()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "cleared": cleared})
}

func (s *Server) handleLRRCollectUntagged(w http.ResponseWriter, r *http.Request, _ *auth.SessionUser) {
	limit := clampInt(queryInt(r, "limit", 200), 1, 2000)
	allArcs := s.db.GetAllLRRArchives()
	var targets []db.LRRArchive
	for _, a := range allArcs {
		if lrr.IsArchiveUntagged(a.Tags) {
			targets = append(targets, a)
		}
	}
	totalUntagged := len(targets)
	if len(targets) > limit {
		targets = targets[:limit]
	}

	sem := make(chan struct{}, 6)
	var mu sync.Mutex
	updated, skipped, failed := 0, 0, 0
	var wg sync.WaitGroup
	ctx := r.Context()

	for _, arc := range targets {
		wg.Add(1)
		go func(a db.LRRArchive) {
			defer wg.Done()
			var gid int
			hasGID := false
			if a.GalleryID != nil && *a.GalleryID > 0 {
				gid = *a.GalleryID
				hasGID = true
			} else if parsed, ok := lrr.ParseBackupGID(a.Filename, a.Tags); ok && parsed > 0 {
				gid = parsed
				hasGID = true
			}
			if !hasGID {
				mu.Lock()
				skipped++
				mu.Unlock()
				return
			}
			meta := s.hitomiIdx.GetGalleryMeta(gid)
			if meta == nil {
				sem <- struct{}{}
				info, err := s.hitomiClient.GetGalleryInfo(ctx, gid, false)
				<-sem
				if err != nil {
					mu.Lock()
					failed++
					mu.Unlock()
					return
				}
				meta = s.hitomiClient.SummarizeGallery(info, false)
			}
			if meta == nil {
				mu.Lock()
				failed++
				mu.Unlock()
				return
			}
			pc := a.PageCount
			if pc == 0 {
				if v, ok := meta["page_count"].(int); ok {
					pc = v
				}
			}
			da := a.DateAdded
			if da == 0 {
				da = a.FileMtime
			}
			if da == 0 {
				da = time.Now().Unix()
			}
			g := gid
			newTags := lrr.BuildLRRTagsFromMeta(s.cfg, s.tagDict, meta, &g, pc, da)
			if lrr.IsArchiveUntagged(newTags) {
				mu.Lock()
				skipped++
				mu.Unlock()
				return
			}
			s.db.UpdateLRRMetadata(a.ArcID, nil, &newTags, nil)
			mu.Lock()
			updated++
			mu.Unlock()
		}(arc)
	}
	wg.Wait()

	writeJSON(w, http.StatusOK, map[string]any{
		"ok":             true,
		"total_untagged": totalUntagged,
		"processed":      len(targets),
		"updated":        updated,
		"skipped":        skipped,
		"failed":         failed,
	})
}

func (s *Server) handleLRRRescan(w http.ResponseWriter, r *http.Request, _ *auth.SessionUser) {
	resLRR := lrr.SyncLibraryWithLRR(s.cfg, s.tagDict, s.cfg.LibraryDir, s.db, s.hitomiIdx)
	resLib := s.lib.Scan(true)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "lrr": resLRR, "library": resLib})
}

func (s *Server) handleLRRInfoWeb(w http.ResponseWriter, r *http.Request, _ *auth.SessionUser) {
	base := getBaseURL(r)
	writeJSON(w, http.StatusOK, map[string]any{
		"api_key":        s.db.GetLRRAPIKey(),
		"total_archives": s.db.CountLRRArchives(),
		"server_url":     base,
		"opds_url":       base + "/api/opds",
		"env_locked":     s.cfg.LRRAPIKey != "",
	})
}

func (s *Server) handleLRRRegenKey(w http.ResponseWriter, r *http.Request, _ *auth.SessionUser) {
	if s.cfg.LRRAPIKey != "" {
		writeError(w, http.StatusBadRequest, "LRR_API_KEY가 .env 환경 변수로 고정되어 있어 웹에서 변경할 수 없습니다.")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "api_key": s.db.RegenerateLRRAPIKey()})
}

func (s *Server) handleLRRSetKey(w http.ResponseWriter, r *http.Request, _ *auth.SessionUser) {
	if s.cfg.LRRAPIKey != "" {
		writeError(w, http.StatusBadRequest, "LRR_API_KEY가 환경 변수로 고정되어 있어 웹에서 변경할 수 없습니다.")
		return
	}
	var payload struct {
		APIKey string `json:"api_key"`
	}
	if err := decodeJSON(r, &payload); err != nil {
		writeError(w, http.StatusBadRequest, "잘못된 요청 형식입니다.")
		return
	}
	key := strings.TrimSpace(payload.APIKey)
	if len(key) < 4 {
		writeError(w, http.StatusBadRequest, "API Key는 최소 4자 이상이어야 합니다.")
		return
	}
	for _, r := range key {
		if unicode.IsSpace(r) {
			writeError(w, http.StatusBadRequest, "API Key에는 공백을 포함할 수 없습니다.")
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "api_key": s.db.SetLRRAPIKey(key)})
}

// --- Library ---

func (s *Server) handleLibraryStatus(w http.ResponseWriter, r *http.Request, _ *auth.SessionUser) {
	st := s.lib.Status()
	st["lrr_archives"] = s.db.CountLRRArchives()
	writeJSON(w, http.StatusOK, st)
}

func (s *Server) handleLibraryRescan(w http.ResponseWriter, r *http.Request, _ *auth.SessionUser) {
	res := s.lib.Scan(true)
	res["lrr_sync"] = lrr.SyncLibraryWithLRR(s.cfg, s.tagDict, s.cfg.LibraryDir, s.db, s.hitomiIdx)
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleLibraryDuplicates(w http.ResponseWriter, r *http.Request, _ *auth.SessionUser) {
	dups := s.lib.GetDuplicates()
	writeJSON(w, http.StatusOK, map[string]any{"count": len(dups), "items": dups})
}

func (s *Server) handleLibraryHashScan(w http.ResponseWriter, r *http.Request, _ *auth.SessionUser) {
	force := queryInt(r, "force", 0) != 0
	writeJSON(w, http.StatusOK, s.hashScanner.StartScan(s.cfg.LibraryDir, s.db, force, 4))
}

func (s *Server) handleLibraryHashDuplicates(w http.ResponseWriter, r *http.Request, _ *auth.SessionUser) {
	writeJSON(w, http.StatusOK, map[string]any{
		"stats": s.db.GetLRRHashStats(),
		"scan":  s.hashScanner.Status(s.db),
		"items": s.db.GetLRRHashDuplicates(),
	})
}

// --- OPDS 1.2 + PSE ---

func (s *Server) handleOPDSRoot(w http.ResponseWriter, r *http.Request, _ *auth.SessionUser) {
	base := getBaseURL(r)
	xmlStr := lrr.BuildOPDSRoot(base, s.db.ListLRRCategories())
	w.Header().Set("Content-Type", "application/atom+xml;profile=opds-catalog;kind=navigation; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(xmlStr))
}

func (s *Server) handleOPDSOpenSearch(w http.ResponseWriter, r *http.Request, _ *auth.SessionUser) {
	base := getBaseURL(r)
	xmlStr := lrr.BuildOPDSOpenSearch(base)
	w.Header().Set("Content-Type", "application/opensearchdescription+xml; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(xmlStr))
}

func (s *Server) handleOPDSFeed(w http.ResponseWriter, r *http.Request, _ *auth.SessionUser) {
	base := getBaseURL(r)
	filter := queryStr(r, "filter", "")
	category := queryStr(r, "category", "")
	start := clampInt(queryInt(r, "start", 0), 0, 10000000)
	length := clampInt(queryInt(r, "length", 50), 1, 200)
	sortby := queryStr(r, "sortby", "date_added")
	order := queryStr(r, "order", "desc")
	newonly := queryStr(r, "newonly", "false")

	res := lrr.SearchLRRArchives(s.db, lrr.SearchOptions{
		Filter:     filter,
		CategoryID: category,
		Start:      start,
		Length:     length,
		SortBy:     sortby,
		Order:      order,
		NewOnly:    strings.ToLower(newonly) == "true" || newonly == "1",
	})
	qp := map[string]string{}
	if filter != "" {
		qp["filter"] = filter
	}
	if category != "" {
		qp["category"] = category
	}
	if sortby != "" {
		qp["sortby"] = sortby
	}
	if order != "" {
		qp["order"] = order
	}
	if newonly != "" {
		qp["newonly"] = newonly
	}
	xmlStr := lrr.BuildOPDSFeed(base, res, "Honbako Library", start, length, qp)
	w.Header().Set("Content-Type", "application/atom+xml;profile=opds-catalog;kind=acquisition; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(xmlStr))
}

func (s *Server) handleOPDSPage(w http.ResponseWriter, r *http.Request, _ *auth.SessionUser) {
	arcid := r.PathValue("arcid")
	pageNum, err := strconv.Atoi(r.PathValue("page_num"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "Invalid page number")
		return
	}
	arc := s.db.GetLRRArchive(arcid)
	if arc == nil {
		writeError(w, http.StatusNotFound, "Archive not found")
		return
	}
	zpath := s.resolveArchiveZipPath(*arc)
	if zpath == "" {
		writeError(w, http.StatusNotFound, "ZIP missing")
		return
	}
	pages := lrr.ListZipPages(zpath, arcid)
	if pageNum < 0 || pageNum >= len(pages) {
		writeError(w, http.StatusNotFound, "Page out of range")
		return
	}
	newProg := pageNum + 1
	if (pageNum >= 1 || len(pages) == 1) && newProg > arc.Progress {
		s.db.UpdateLRRProgress(arcid, newProg)
	}
	data, mt, err := lrr.ReadZipPage(zpath, pages[pageNum])
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	w.Header().Set("Content-Type", mt)
	w.Header().Set("Cache-Control", "private, max-age=86400")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}
