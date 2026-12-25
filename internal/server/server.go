package server

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	"hitomi-docker/internal/auth"
	"hitomi-docker/internal/config"
	"hitomi-docker/internal/db"
	"hitomi-docker/internal/downloader"
	"hitomi-docker/internal/hitomi"
	"hitomi-docker/internal/library"
	"hitomi-docker/internal/lrr"
	"hitomi-docker/internal/packager"
)

type Server struct {
	cfg          *config.Config
	db           *db.Database
	authMgr      *auth.Manager
	tagDict      *hitomi.TagDictionary
	hitomiClient *hitomi.Client
	hitomiIdx    *hitomi.LocalIndex
	lib          *library.Index
	dlMgr        *downloader.Manager
	moveMgr      *packager.MoveJobManager
	hashScanner  *lrr.CoverHashScanner
	mux          *http.ServeMux
}

func New(
	cfg *config.Config,
	database *db.Database,
	authMgr *auth.Manager,
	td *hitomi.TagDictionary,
	hc *hitomi.Client,
	hi *hitomi.LocalIndex,
	lib *library.Index,
	dlMgr *downloader.Manager,
	moveMgr *packager.MoveJobManager,
	hashScanner *lrr.CoverHashScanner,
) *Server {
	s := &Server{
		cfg:          cfg,
		db:           database,
		authMgr:      authMgr,
		tagDict:      td,
		hitomiClient: hc,
		hitomiIdx:    hi,
		lib:          lib,
		dlMgr:        dlMgr,
		moveMgr:      moveMgr,
		hashScanner:  hashScanner,
		mux:          http.NewServeMux(),
	}
	s.registerRoutes()
	return s
}

func (s *Server) Handler() http.Handler {
	return s.mux
}

type authedHandler func(http.ResponseWriter, *http.Request, *auth.SessionUser)

func (s *Server) requireUser(h authedHandler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		u := s.authMgr.GetSessionUser(r)
		if u == nil {
			writeError(w, http.StatusUnauthorized, "로그인이 필요합니다.")
			return
		}
		h(w, r, u)
	}
}

func (s *Server) requireLRRAuth(h authedHandler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		u := s.authMgr.CheckLRRAuth(r)
		if u == nil {
			w.Header().Set("WWW-Authenticate", `Basic realm="Honbako LRR"`)
			writeError(w, http.StatusUnauthorized, "API Key 또는 로그인이 필요합니다.")
			return
		}
		h(w, r, u)
	}
}

func (s *Server) requireOPDSAuth(h authedHandler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		u := s.authMgr.CheckOPDSAuth(r)
		if u == nil {
			w.Header().Set("WWW-Authenticate", `Basic realm="Honbako OPDS"`)
			writeError(w, http.StatusUnauthorized, "OPDS 인증이 필요합니다. (아이디/비밀번호 또는 API Key)")
			return
		}
		h(w, r, u)
	}
}

func (s *Server) registerRoutes() {
	m := s.mux

	// Health & Settings
	m.HandleFunc("GET /health", s.handleHealth)
	m.HandleFunc("GET /api/ad-hashes", s.requireUser(s.handleListAdHashes))
	m.HandleFunc("POST /api/ad-hashes", s.requireUser(s.handleAddAdHash))
	m.HandleFunc("POST /api/ad-hashes/upload", s.requireUser(s.handleUploadAdHash))
	m.HandleFunc("DELETE /api/ad-hashes/{md5}", s.requireUser(s.handleDeleteAdHash))
	m.HandleFunc("GET /api/stats", s.requireUser(s.handleStats))
	m.HandleFunc("POST /api/system/gc", s.requireUser(s.handleSystemGC))
	m.HandleFunc("GET /api/settings", s.requireUser(s.handleGetSettings))
	m.HandleFunc("PUT /api/settings", s.requireUser(s.handleUpdateSettings))

	// Auth
	m.HandleFunc("POST /api/auth/login", s.handleLogin)
	m.HandleFunc("POST /api/auth/logout", s.handleLogout)
	m.HandleFunc("GET /api/auth/me", s.handleMe)
	m.HandleFunc("POST /api/auth/setup", s.handleSetup)
	m.HandleFunc("POST /api/auth/password", s.requireUser(s.handleChangePassword))

	// Hitomi, Presets & Image Proxy
	m.HandleFunc("GET /api/hitomi/index/status", s.requireUser(s.handleHitomiIndexStatus))
	m.HandleFunc("POST /api/hitomi/index/sync", s.requireUser(s.handleHitomiIndexSync))
	m.HandleFunc("GET /api/hitomi/search", s.requireUser(s.handleHitomiSearch))
	m.HandleFunc("GET /api/hitomi/gallery/{gallery_id}", s.requireUser(s.handleHitomiGalleryDetail))
	m.HandleFunc("GET /api/hitomi/suggest", s.requireUser(s.handleHitomiSuggest))
	m.HandleFunc("GET /api/hitomi/tags/ko", s.requireUser(s.handleHitomiTagsKo))
	m.HandleFunc("GET /api/presets", s.requireUser(s.handleListPresets))
	m.HandleFunc("POST /api/presets", s.requireUser(s.handleAddPreset))
	m.HandleFunc("DELETE /api/presets/{preset_id}", s.requireUser(s.handleDeletePreset))
	m.HandleFunc("GET /api/proxy/gallery/{gallery_id}/cover", s.requireUser(s.handleProxyCover))
	m.HandleFunc("GET /api/proxy/gallery/{gallery_id}/thumb/{page}", s.requireUser(s.handleProxyThumb))
	m.HandleFunc("GET /api/proxy/gallery/{gallery_id}/page/{page}", s.requireUser(s.handleProxyPage))

	// Downloads & Staging
	m.HandleFunc("GET /api/downloads", s.requireUser(s.handleListDownloads))
	m.HandleFunc("POST /api/downloads", s.requireUser(s.handleEnqueueDownloads))
	m.HandleFunc("POST /api/downloads/retry-failed", s.requireUser(s.handleRetryFailedDownloads))
	m.HandleFunc("DELETE /api/downloads/completed", s.requireUser(s.handleClearCompletedDownloads))
	m.HandleFunc("DELETE /api/downloads/{gallery_id}", s.requireUser(s.handleDeleteDownload))
	m.HandleFunc("GET /api/staging", s.requireUser(s.handleListStaging))
	m.HandleFunc("POST /api/staging/move", s.requireUser(s.handleStagingMove))
	m.HandleFunc("GET /api/staging/move-logs", s.requireUser(s.handleStagingMoveLogs))
	m.HandleFunc("DELETE /api/staging/move-logs", s.requireUser(s.handleClearMoveLogs))
	m.HandleFunc("GET /api/staging/{seg1}/{seg2}", s.requireUser(s.handleStagingTwoSeg))
	m.HandleFunc("GET /api/staging/{folder_name}/image/{filename}", s.requireUser(s.handleStagingImage))
	m.HandleFunc("DELETE /api/staging/{folder_name}", s.requireUser(s.handleDeleteStagingFolder))
	m.HandleFunc("DELETE /api/staging/{folder_name}/file/{filename}", s.requireUser(s.handleDeleteStagingFile))
	m.HandleFunc("POST /api/staging/{folder_name}/file/{filename}/mark-ad", s.requireUser(s.handleMarkStagingFileAd))

	// Favorites, Read Later & History
	m.HandleFunc("GET /api/favorites", s.requireUser(s.handleGetFavorites))
	m.HandleFunc("POST /api/favorites", s.requireUser(s.handleAddFavorite))
	m.HandleFunc("DELETE /api/favorites", s.requireUser(s.handleClearFavorites))
	m.HandleFunc("DELETE /api/favorites/{gallery_id}", s.requireUser(s.handleRemoveFavorite))
	m.HandleFunc("POST /api/favorites/download-missing", s.requireUser(s.handleFavoritesDownloadMissing))
	m.HandleFunc("POST /api/favorites/preview-backup", s.requireUser(s.handleFavoritesPreviewBackup))
	m.HandleFunc("POST /api/favorites/import-backup", s.requireUser(s.handleFavoritesImportBackup))
	m.HandleFunc("POST /api/favorites/import-pupil", s.requireUser(s.handleImportPupil))
	m.HandleFunc("POST /api/favorites/import-pupil-json", s.requireUser(s.handleImportPupilJSON))
	m.HandleFunc("GET /api/favorites/export-pupil", s.requireUser(s.handleExportPupil))
	m.HandleFunc("GET /api/favorite-tags", s.requireUser(s.handleGetFavoriteTags))
	m.HandleFunc("POST /api/favorite-tags", s.requireUser(s.handleAddFavoriteTag))
	m.HandleFunc("DELETE /api/favorite-tags", s.requireUser(s.handleRemoveFavoriteTag))
	m.HandleFunc("GET /api/read-later", s.requireUser(s.handleGetReadLater))
	m.HandleFunc("POST /api/read-later", s.requireUser(s.handleAddReadLater))
	m.HandleFunc("DELETE /api/read-later/{gallery_id}", s.requireUser(s.handleRemoveReadLater))
	m.HandleFunc("GET /api/history", s.requireUser(s.handleGetHistory))
	m.HandleFunc("POST /api/history", s.requireUser(s.handleRecordHistory))
	m.HandleFunc("DELETE /api/history", s.requireUser(s.handleClearHistory))
	m.HandleFunc("DELETE /api/history/{gallery_id}", s.requireUser(s.handleRemoveHistory))

	// LANraragi & Library
	m.HandleFunc("GET /api/info", s.requireLRRAuth(s.handleLRRInfo))
	m.HandleFunc("GET /api/search", s.requireLRRAuth(s.handleLRRSearch))
	m.HandleFunc("GET /api/search/random", s.requireLRRAuth(s.handleLRRSearchRandom))
	m.HandleFunc("GET /api/categories", s.requireLRRAuth(s.handleLRRCategories))
	m.HandleFunc("POST /api/categories", s.requireUser(s.handleLRRCreateCategory))
	m.HandleFunc("GET /api/categories/{cat_id}", s.requireLRRAuth(s.handleLRRGetCategory))
	m.HandleFunc("PUT /api/categories/{cat_id}", s.requireUser(s.handleLRRUpdateCategory))
	m.HandleFunc("DELETE /api/categories/{cat_id}", s.requireUser(s.handleLRRDeleteCategory))
	m.HandleFunc("GET /api/archives", s.requireLRRAuth(s.handleLRRAllArchives))
	m.HandleFunc("GET /api/archives/{arcid}/metadata", s.requireLRRAuth(s.handleLRRArchiveMetadata))
	m.HandleFunc("PUT /api/archives/{arcid}/metadata", s.requireUser(s.handleLRRUpdateMetadata))
	m.HandleFunc("DELETE /api/archives/{arcid}/isnew", s.requireLRRAuth(s.handleLRRClearIsNew))
	m.HandleFunc("PUT /api/archives/{arcid}/progress/{page}", s.requireLRRAuth(s.handleLRRUpdateProgress))
	m.HandleFunc("GET /api/archives/{arcid}/files", s.requireLRRAuth(s.handleLRRArchiveFiles))
	m.HandleFunc("GET /api/archives/{arcid}/page", s.requireLRRAuth(s.handleLRRArchivePage))
	m.HandleFunc("GET /api/archives/{arcid}/thumbnail", s.requireLRRAuth(s.handleLRRArchiveThumbnail))
	m.HandleFunc("GET /api/archives/{arcid}/download", s.requireLRRAuth(s.handleLRRArchiveDownload))
	m.HandleFunc("DELETE /api/archives/{arcid}", s.requireUser(s.handleLRRDeleteArchive))
	m.HandleFunc("POST /api/lrr/import-backup", s.requireUser(s.handleLRRImportBackup))
	m.HandleFunc("GET /api/lrr/export-backup", s.requireUser(s.handleLRRExportBackup))
	m.HandleFunc("DELETE /api/lrr/clear-all-new", s.requireUser(s.handleLRRClearAllNew))
	m.HandleFunc("POST /api/lrr/collect-untagged", s.requireUser(s.handleLRRCollectUntagged))
	m.HandleFunc("POST /api/lrr/rescan", s.requireUser(s.handleLRRRescan))
	m.HandleFunc("GET /api/lrr/info-web", s.requireUser(s.handleLRRInfoWeb))
	m.HandleFunc("POST /api/lrr/regenerate-key", s.requireUser(s.handleLRRRegenKey))
	m.HandleFunc("PUT /api/lrr/api-key", s.requireUser(s.handleLRRSetKey))
	m.HandleFunc("GET /api/library/status", s.requireUser(s.handleLibraryStatus))
	m.HandleFunc("POST /api/library/rescan", s.requireUser(s.handleLibraryRescan))
	m.HandleFunc("GET /api/library/duplicates", s.requireUser(s.handleLibraryDuplicates))
	m.HandleFunc("POST /api/library/hash-scan", s.requireUser(s.handleLibraryHashScan))
	m.HandleFunc("GET /api/library/hash-duplicates", s.requireUser(s.handleLibraryHashDuplicates))

	// OPDS 1.2 + PSE
	m.HandleFunc("GET /opds", s.requireOPDSAuth(s.handleOPDSRoot))
	m.HandleFunc("GET /api/opds", s.requireOPDSAuth(s.handleOPDSRoot))
	m.HandleFunc("GET /opds/opensearch.xml", s.requireOPDSAuth(s.handleOPDSOpenSearch))
	m.HandleFunc("GET /api/opds/opensearch.xml", s.requireOPDSAuth(s.handleOPDSOpenSearch))
	m.HandleFunc("GET /api/opds/feed", s.requireOPDSAuth(s.handleOPDSFeed))
	m.HandleFunc("GET /api/opds/{arcid}/page/{page_num}", s.requireOPDSAuth(s.handleOPDSPage))

	// Static & SPA Fallback
	if st, err := os.Stat(s.cfg.StaticDir); err == nil && st.IsDir() {
		fs := http.FileServer(http.Dir(s.cfg.StaticDir))
		m.Handle("GET /static/", http.StripPrefix("/static/", fs))
	}
	m.HandleFunc("GET /favicon.ico", s.handleFavicon)
	m.HandleFunc("GET /", s.handleSPAFallback)
}

func (s *Server) handleFavicon(w http.ResponseWriter, r *http.Request) {
	icon := filepath.Join(s.cfg.StaticDir, "favicon.svg")
	if _, err := os.Stat(icon); err == nil {
		w.Header().Set("Content-Type", "image/svg+xml")
		http.ServeFile(w, r, icon)
		return
	}
	http.NotFound(w, r)
}

func (s *Server) handleSPAFallback(w http.ResponseWriter, r *http.Request) {
	if strings.HasPrefix(r.URL.Path, "/api/") {
		writeError(w, http.StatusNotFound, "API endpoint not found")
		return
	}
	idx := filepath.Join(s.cfg.StaticDir, "index.html")
	if _, err := os.Stat(idx); err == nil {
		http.ServeFile(w, r, idx)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "ok", "message": "Honbako API running"})
}

// --- Shared Helpers ---

func (s *Server) stagedIDSet() map[int]struct{} {
	ids := make(map[int]struct{})
	entries, err := os.ReadDir(s.cfg.StagingDir)
	if err != nil {
		return ids
	}
	for _, e := range entries {
		if e.IsDir() && !strings.HasPrefix(e.Name(), ".") {
			if gid, ok := library.ExtractGalleryIDFromFolder(e.Name()); ok {
				ids[gid] = struct{}{}
			}
		}
	}
	return ids
}

func (s *Server) decorateItems(items []map[string]any) []map[string]any {
	ownedIDs := s.lib.OwnedIDSet()
	favIDs := s.db.GetFavoriteIDSet()
	rlIDs := s.db.GetReadLaterSet()
	dlMap := s.db.GetDownloadMap()
	stagedIDs := s.stagedIDSet()

	gids := make([]int, 0, len(items))
	for _, it := range items {
		if gid, ok := jsonToInt(it["id"]); ok {
			gids = append(gids, gid)
		}
	}
	arcidMap := s.db.GetLRRArcIDByGalleryIDs(gids)

	for _, item := range items {
		gid, _ := jsonToInt(item["id"])
		arcid := arcidMap[gid]
		_, inLib := ownedIDs[gid]
		isOwned := inLib || arcid != ""
		item["is_owned"] = isOwned
		item["owned_arcid"] = arcid
		if inLib {
			item["owned_files"] = s.lib.GetFiles(gid)
		} else {
			item["owned_files"] = []string{}
		}
		if arcid != "" {
			item["cover_url"] = "/api/archives/" + arcid + "/thumbnail"
		}
		_, isFav := favIDs[gid]
		_, isRL := rlIDs[gid]
		_, isStaged := stagedIDs[gid]
		item["is_favorite"] = isFav
		item["is_read_later"] = isRL
		item["is_staged"] = isStaged
		item["download_status"] = dlMap[gid]
	}
	return items
}

func (s *Server) enrichGalleryIDs(ctx context.Context, ids []int, includePages bool) []map[string]any {
	if len(ids) == 0 {
		return []map[string]any{}
	}
	var localArcs map[int]db.LRRArchive
	if !includePages {
		localArcs = s.db.GetLRRArchivesByGalleryIDs(ids)
	}

	results := make([]map[string]any, len(ids))
	sem := make(chan struct{}, 12)
	var wg sync.WaitGroup

	for i, gid := range ids {
		wg.Add(1)
		go func(idx, g int) {
			defer wg.Done()
			if !includePages {
				if local := s.hitomiIdx.GetGalleryMeta(g); local != nil {
					results[idx] = local
					return
				}
				if arc, ok := localArcs[g]; ok {
					results[idx] = lrr.LRRArchiveToGalleryCard(s.tagDict, arc)
					return
				}
			}
			sem <- struct{}{}
			info, err := s.hitomiClient.GetGalleryInfo(ctx, g, false)
			<-sem
			if err == nil && info != nil {
				results[idx] = s.hitomiClient.SummarizeGallery(info, includePages)
				return
			}
			if arc, ok := localArcs[g]; ok {
				results[idx] = lrr.LRRArchiveToGalleryCard(s.tagDict, arc)
			}
		}(i, gid)
	}
	wg.Wait()

	out := make([]map[string]any, 0, len(results))
	for _, r := range results {
		if r != nil {
			out = append(out, r)
		}
	}
	return s.decorateItems(out)
}

func (s *Server) resolveArchiveZipPath(arc db.LRRArchive) string {
	fname := arc.Filename
	if fname == "" {
		return ""
	}
	p := filepath.Join(s.cfg.LibraryDir, fname)
	if st, err := os.Stat(p); err == nil && !st.IsDir() {
		return p
	}
	if !strings.HasSuffix(strings.ToLower(fname), ".zip") {
		p2 := filepath.Join(s.cfg.LibraryDir, fname+".zip")
		if st, err := os.Stat(p2); err == nil && !st.IsDir() {
			return p2
		}
	}
	return ""
}

func getBaseURL(r *http.Request) string {
	proto := strings.TrimSpace(strings.Split(r.Header.Get("X-Forwarded-Proto"), ",")[0])
	if proto == "" {
		if r.TLS != nil {
			proto = "https"
		} else {
			proto = "http"
		}
	}
	host := strings.TrimSpace(strings.Split(r.Header.Get("X-Forwarded-Host"), ",")[0])
	if host == "" {
		host = r.Host
	}
	if host == "" {
		host = "localhost"
	}
	return strings.TrimRight(proto+"://"+host, "/")
}

// --- JSON & Query Helpers ---

func writeJSON(w http.ResponseWriter, status int, data any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(data)
}

func writeError(w http.ResponseWriter, status int, detail string) {
	writeJSON(w, status, map[string]any{"detail": detail})
}

func decodeJSON(r *http.Request, dst any) error {
	defer r.Body.Close()
	dec := json.NewDecoder(r.Body)
	return dec.Decode(dst)
}

func queryStr(r *http.Request, key, def string) string {
	if !r.URL.Query().Has(key) {
		return def
	}
	return r.URL.Query().Get(key)
}

func queryInt(r *http.Request, key string, def int) int {
	v := strings.TrimSpace(r.URL.Query().Get(key))
	if v == "" {
		return def
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return def
	}
	return n
}

func queryIntPtr(r *http.Request, key string) *int {
	v := strings.TrimSpace(r.URL.Query().Get(key))
	if v == "" {
		return nil
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return nil
	}
	return &n
}

func queryBool(r *http.Request, key string) bool {
	v := strings.ToLower(strings.TrimSpace(r.URL.Query().Get(key)))
	return v == "true" || v == "1"
}

func clampInt(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func jsonToInt(v any) (int, bool) {
	switch x := v.(type) {
	case int:
		return x, true
	case int64:
		return int(x), true
	case float64:
		return int(x), true
	case string:
		n, err := strconv.Atoi(strings.TrimSpace(x))
		if err == nil {
			return n, true
		}
	}
	return 0, false
}
