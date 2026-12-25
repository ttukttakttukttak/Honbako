package server

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"

	"hitomi-docker/internal/auth"
	"hitomi-docker/internal/hitomi"
	"hitomi-docker/internal/lrr"
)

func (s *Server) handleHitomiIndexStatus(w http.ResponseWriter, r *http.Request, _ *auth.SessionUser) {
	writeJSON(w, http.StatusOK, s.hitomiIdx.Status())
}

func (s *Server) handleHitomiIndexSync(w http.ResponseWriter, r *http.Request, _ *auth.SessionUser) {
	if queryInt(r, "bootstrap", 0) != 0 {
		go s.hitomiIdx.BootstrapFromHitomiData(true)
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "started": "bootstrap"})
		return
	}
	go s.hitomiIdx.SyncIncremental(context.Background(), s.hitomiClient, 0)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "started": "incremental"})
}

func (s *Server) handleHitomiSearch(w http.ResponseWriter, r *http.Request, _ *auth.SessionUser) {
	q := queryStr(r, "q", "")
	source := queryStr(r, "source", "normal")
	minID := queryIntPtr(r, "min_id")
	maxID := queryIntPtr(r, "max_id")
	typesRaw := queryStr(r, "types", "")
	title := queryStr(r, "title", "")
	artist := queryStr(r, "artist", "")
	group := queryStr(r, "group", "")
	series := queryStr(r, "series", "")
	character := queryStr(r, "character", "")
	tags := queryStr(r, "tags", "")
	lang := queryStr(r, "lang", "korean")
	sortMode := queryStr(r, "sort", "date_added")
	owned := queryStr(r, "owned", "all")
	excludeWebtoon := queryInt(r, "exclude_webtoon", 0) != 0
	applyDefaultExclude := queryInt(r, "apply_default_exclude", 1) != 0
	page := clampInt(queryInt(r, "page", 1), 1, 1000000)
	perPage := clampInt(queryInt(r, "per_page", 24), 1, 60)
	revalidate := queryInt(r, "revalidate", 0) != 0

	ownedIDs := s.lib.OwnedIDSet()
	favTags := s.db.GetFavoriteTags()

	var typeList []string
	for _, t := range strings.Split(typesRaw, ",") {
		if ts := strings.TrimSpace(t); ts != "" {
			typeList = append(typeList, ts)
		}
	}

	effectiveTags := tags
	effectiveQ := q
	appliedDefaultExcludes := 0
	_, qIsID := hitomi.ParseGalleryIDFromQuery(q)
	_, tIsID := hitomi.ParseGalleryIDFromQuery(title)
	if applyDefaultExclude && !qIsID && !tIsID {
		defaultExcl := s.db.GetSetting("default_exclude_tags", "")
		if strings.TrimSpace(defaultExcl) != "" {
			effectiveTags, appliedDefaultExcludes = hitomi.MergeDefaultExcludeTags(tags, defaultExcl, q)
		}
	}

	bounds := s.hitomiIdx.GetBounds(false)
	if (source == "forbidden" && bounds.ForbiddenCount > 0) || (source != "forbidden" && bounds.NormalCount > 0) {
		res := s.hitomiIdx.QueryLocal(r.Context(), hitomi.LocalQueryParams{
			Q:                  effectiveQ,
			Source:             source,
			MinID:              minID,
			MaxID:              maxID,
			Types:              typeList,
			Title:              title,
			Artist:             artist,
			Group:              group,
			Series:             series,
			Character:          character,
			Tags:               effectiveTags,
			Language:           lang,
			Sort:               sortMode,
			ExcludeWebtoon:     excludeWebtoon,
			FavoriteArtistTags: favTags,
			OwnedIDs:           ownedIDs,
			OwnedFilter:        owned,
			Page:               page,
			PerPage:            perPage,
		}, s.hitomiClient)
		if items, ok := res["items"].([]map[string]any); ok {
			res["items"] = s.decorateItems(items)
		}
		res["applied_default_excludes"] = appliedDefaultExcludes
		writeJSON(w, http.StatusOK, res)
		return
	}

	if appliedDefaultExcludes > 0 && effectiveTags != "" {
		var extraNeg []string
		for _, t := range strings.Split(effectiveTags, ",") {
			ts := strings.TrimSpace(t)
			if strings.HasPrefix(ts, "-") {
				extraNeg = append(extraNeg, strings.ReplaceAll(ts, " ", "_"))
			}
		}
		if len(extraNeg) > 0 {
			effectiveQ = strings.TrimSpace(effectiveQ + " " + strings.Join(extraNeg, " "))
		}
	}

	allIDs, err := s.hitomiClient.EvaluateSearch(r.Context(), effectiveQ, lang, sortMode, favTags, ownedIDs, owned, revalidate)
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}

	if minID != nil || maxID != nil {
		filtered := make([]int, 0, len(allIDs))
		for _, g := range allIDs {
			if minID != nil && g < *minID {
				continue
			}
			if maxID != nil && g > *maxID {
				continue
			}
			filtered = append(filtered, g)
		}
		allIDs = filtered
	}

	total := len(allIDs)
	start := (page - 1) * perPage
	var sliceIDs []int
	if start < total {
		end := start + perPage
		if end > total {
			end = total
		}
		sliceIDs = allIDs[start:end]
	}
	items := s.enrichGalleryIDs(r.Context(), sliceIDs, false)
	totalPages := 0
	if total > 0 {
		totalPages = (total + perPage - 1) / perPage
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"total":                    total,
		"page":                     page,
		"per_page":                 perPage,
		"total_pages":              totalPages,
		"items":                    items,
		"min_id_bound":             0,
		"max_id_bound":             0,
		"index_ready":              false,
		"last_sync_at":             0,
		"source":                   source,
		"applied_default_excludes": appliedDefaultExcludes,
	})
}

func (s *Server) handleHitomiGalleryDetail(w http.ResponseWriter, r *http.Request, _ *auth.SessionUser) {
	gid, err := strconv.Atoi(r.PathValue("gallery_id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "유효하지 않은 갤러리 ID입니다.")
		return
	}

	localArcMap := s.db.GetLRRArchivesByGalleryIDs([]int{gid})
	if localArc, ok := localArcMap[gid]; ok {
		zpath := s.resolveArchiveZipPath(localArc)
		if zpath != "" {
			if st, err := os.Stat(zpath); err == nil && !st.IsDir() {
				arcid := localArc.ArcID
				zipPages := lrr.ListZipPages(zpath, arcid)
				localMeta := s.hitomiIdx.GetGalleryMeta(gid)
				var item map[string]any
				if localMeta != nil {
					item = make(map[string]any, len(localMeta)+8)
					for k, v := range localMeta {
						item[k] = v
					}
				} else {
					item = lrr.LRRArchiveToGalleryCard(s.tagDict, localArc)
				}
				item["id"] = gid
				pc := len(zipPages)
				if pc == 0 {
					pc = localArc.PageCount
				}
				if pc == 0 {
					if v, ok := item["page_count"].(int); ok {
						pc = v
					}
				}
				item["page_count"] = pc
				item["cover_url"] = "/api/archives/" + arcid + "/thumbnail"
				pagesOut := make([]map[string]any, 0, len(zipPages))
				for idx, p := range zipPages {
					pu := "/api/archives/" + arcid + "/page?path=" + url.QueryEscape(p)
					pagesOut = append(pagesOut, map[string]any{
						"index":     idx,
						"name":      p,
						"page_url":  pu,
						"thumb_url": pu,
					})
				}
				item["pages"] = pagesOut
				item["local_source"] = true
				item["related_items"] = []map[string]any{}
				s.decorateItems([]map[string]any{item})
				writeJSON(w, http.StatusOK, item)
				return
			}
		}
	}

	info, err := s.hitomiClient.GetGalleryInfo(r.Context(), gid, false)
	if err != nil {
		code := http.StatusBadGateway
		var he *hitomi.HitomiError
		if errors.As(err, &he) && he.StatusCode == 404 {
			code = http.StatusNotFound
		}
		writeError(w, code, err.Error())
		return
	}

	item := s.hitomiClient.SummarizeGallery(info, true)
	s.decorateItems([]map[string]any{item})

	relatedItems := []map[string]any{}
	if relIDs, ok := item["related"].([]int); ok && len(relIDs) > 0 {
		if len(relIDs) > 12 {
			relIDs = relIDs[:12]
		}
		relatedItems = s.enrichGalleryIDs(r.Context(), relIDs, false)
	}
	item["related_items"] = relatedItems
	writeJSON(w, http.StatusOK, item)
}

func (s *Server) handleHitomiSuggest(w http.ResponseWriter, r *http.Request, _ *auth.SessionUser) {
	q := queryStr(r, "q", "")
	limit := clampInt(queryInt(r, "limit", 20), 1, 50)
	items := s.hitomiClient.SuggestTags(r.Context(), q, limit)
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) handleHitomiTagsKo(w http.ResponseWriter, r *http.Request, _ *auth.SessionUser) {
	writeJSON(w, http.StatusOK, s.tagDict.Mapping())
}

// --- Presets ---

func (s *Server) handleListPresets(w http.ResponseWriter, r *http.Request, _ *auth.SessionUser) {
	field := queryStr(r, "field", "")
	writeJSON(w, http.StatusOK, map[string]any{"items": s.db.ListPresets(field)})
}

func (s *Server) handleAddPreset(w http.ResponseWriter, r *http.Request, _ *auth.SessionUser) {
	var payload struct {
		Field     string `json:"field"`
		Name      string `json:"name"`
		Value     string `json:"value"`
		IsDefault bool   `json:"is_default"`
	}
	if err := decodeJSON(r, &payload); err != nil {
		writeError(w, http.StatusBadRequest, "잘못된 요청 형식입니다.")
		return
	}
	if strings.TrimSpace(payload.Name) == "" || strings.TrimSpace(payload.Value) == "" {
		writeError(w, http.StatusBadRequest, "이름과 값을 모두 입력하세요.")
		return
	}
	item := s.db.AddPreset(payload.Field, payload.Name, payload.Value, payload.IsDefault)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "item": item})
}

func (s *Server) handleDeletePreset(w http.ResponseWriter, r *http.Request, _ *auth.SessionUser) {
	pid, err := strconv.ParseInt(r.PathValue("preset_id"), 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "유효하지 않은 프리셋 ID입니다.")
		return
	}
	s.db.DeletePreset(pid)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// --- Image Proxy ---

func (s *Server) serveProxyImage(w http.ResponseWriter, r *http.Request, gid, page int, kind, cacheControl string) {
	data, ctype, err := s.hitomiClient.FetchImage(r.Context(), gid, page, kind)
	if err != nil {
		code := http.StatusBadGateway
		var he *hitomi.HitomiError
		if errors.As(err, &he) && he.StatusCode > 0 {
			code = he.StatusCode
		}
		writeError(w, code, err.Error())
		return
	}
	w.Header().Set("Content-Type", ctype)
	w.Header().Set("Cache-Control", cacheControl)
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}

func (s *Server) handleProxyCover(w http.ResponseWriter, r *http.Request, _ *auth.SessionUser) {
	gid, err := strconv.Atoi(r.PathValue("gallery_id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "유효하지 않은 갤러리 ID입니다.")
		return
	}
	s.serveProxyImage(w, r, gid, 0, "cover", "private, max-age=86400")
}

func (s *Server) handleProxyThumb(w http.ResponseWriter, r *http.Request, _ *auth.SessionUser) {
	gid, err := strconv.Atoi(r.PathValue("gallery_id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "유효하지 않은 갤러리 ID입니다.")
		return
	}
	page, err := strconv.Atoi(r.PathValue("page"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "유효하지 않은 페이지 번호입니다.")
		return
	}
	s.serveProxyImage(w, r, gid, page, "thumb", "private, max-age=86400")
}

func (s *Server) handleProxyPage(w http.ResponseWriter, r *http.Request, _ *auth.SessionUser) {
	gid, err := strconv.Atoi(r.PathValue("gallery_id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "유효하지 않은 갤러리 ID입니다.")
		return
	}
	page, err := strconv.Atoi(r.PathValue("page"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "유효하지 않은 페이지 번호입니다.")
		return
	}
	s.serveProxyImage(w, r, gid, page, "page", "private, max-age=3600")
}
