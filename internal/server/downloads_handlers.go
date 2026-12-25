package server

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"hitomi-docker/internal/auth"
	"hitomi-docker/internal/packager"
)

func (s *Server) handleListDownloads(w http.ResponseWriter, r *http.Request, _ *auth.SessionUser) {
	writeJSON(w, http.StatusOK, s.dlMgr.ListStatus())
}

func (s *Server) handleEnqueueDownloads(w http.ResponseWriter, r *http.Request, _ *auth.SessionUser) {
	var payload struct {
		GalleryID  *int  `json:"gallery_id"`
		GalleryIDs []int `json:"gallery_ids"`
		Force      bool  `json:"force"`
	}
	if err := decodeJSON(r, &payload); err != nil {
		writeError(w, http.StatusBadRequest, "잘못된 요청 형식입니다.")
		return
	}
	seen := make(map[int]struct{})
	var ids []int
	if payload.GalleryID != nil && *payload.GalleryID > 0 {
		seen[*payload.GalleryID] = struct{}{}
		ids = append(ids, *payload.GalleryID)
	}
	for _, x := range payload.GalleryIDs {
		if x > 0 {
			if _, ok := seen[x]; !ok {
				seen[x] = struct{}{}
				ids = append(ids, x)
			}
		}
	}
	if len(ids) == 0 {
		writeError(w, http.StatusBadRequest, "다운로드할 품번이 없습니다.")
		return
	}

	skipDup := strings.ToLower(s.db.GetSetting("skip_duplicates", "true")) == "true"
	results := make([]map[string]any, 0, len(ids))
	for _, gid := range ids {
		if !payload.Force && skipDup && s.lib.IsOwned(gid) {
			results = append(results, map[string]any{"gallery_id": gid, "status": "already_owned"})
			continue
		}
		results = append(results, s.dlMgr.Enqueue(gid))
	}
	writeJSON(w, http.StatusOK, map[string]any{"results": results})
}

func (s *Server) handleRetryFailedDownloads(w http.ResponseWriter, r *http.Request, _ *auth.SessionUser) {
	retried := s.dlMgr.RetryFailed()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "count": len(retried), "gallery_ids": retried})
}

func (s *Server) handleClearCompletedDownloads(w http.ResponseWriter, r *http.Request, _ *auth.SessionUser) {
	removed := s.db.ClearFinishedDownloads([]string{"completed", "moved"})
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "removed": removed})
}

func (s *Server) handleDeleteDownload(w http.ResponseWriter, r *http.Request, _ *auth.SessionUser) {
	gid, err := strconv.Atoi(r.PathValue("gallery_id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "유효하지 않은 품번입니다.")
		return
	}
	if queryInt(r, "remove_record", 0) != 0 {
		s.db.DeleteDownload(gid)
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
		return
	}
	s.dlMgr.Cancel(gid)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// --- Staging & Move ---

func (s *Server) handleListStaging(w http.ResponseWriter, r *http.Request, _ *auth.SessionUser) {
	items := packager.ListStagingFolders(s.cfg.StagingDir, s.db, s.lib, true)
	byFolder := make(map[string]map[string]any, len(items))
	byGID := make(map[int]map[string]any, len(items))
	for _, it := range items {
		if fn, ok := it["folder_name"].(string); ok {
			byFolder[fn] = it
		}
		if g, ok := it["gallery_id"].(int); ok {
			byGID[g] = it
		}
	}

	var virtualItems []map[string]any
	for _, d := range s.db.ListDownloads(200) {
		if d.Status != "queued" && d.Status != "downloading" {
			continue
		}
		var matched map[string]any
		if d.FolderName != "" {
			matched = byFolder[d.FolderName]
		}
		if matched == nil && d.GalleryID > 0 {
			matched = byGID[d.GalleryID]
		}
		if matched != nil {
			matched["download_status"] = d.Status
			matched["done_files"] = d.DoneFiles
			matched["total_files"] = d.TotalFiles
			matched["is_virtual"] = false
		} else {
			label := d.FolderName
			if label == "" {
				label = d.Title
			}
			if label == "" {
				label = "gallery_" + strconv.Itoa(d.GalleryID)
			}
			modAt := d.UpdatedAt
			if modAt == 0 {
				modAt = d.CreatedAt
			}
			virtualItems = append(virtualItems, map[string]any{
				"folder_name":          label,
				"gallery_id":           d.GalleryID,
				"file_count":           d.DoneFiles,
				"total_bytes":          0,
				"ad_count":             0,
				"already_owned":        false,
				"existing_files":       []string{},
				"hash_duplicate":       false,
				"hash_duplicate_files": []string{},
				"first_image":          "",
				"preview_url":          "",
				"predicted_zip_name":   "",
				"modified_at":          modAt,
				"download_status":      d.Status,
				"done_files":           d.DoneFiles,
				"total_files":          d.TotalFiles,
				"is_virtual":           true,
			})
		}
	}
	merged := make([]map[string]any, 0, len(virtualItems)+len(items))
	merged = append(merged, virtualItems...)
	merged = append(merged, items...)
	writeJSON(w, http.StatusOK, map[string]any{
		"staging_dir": s.cfg.StagingDir,
		"library_dir": s.cfg.LibraryDir,
		"count":       len(merged),
		"items":       merged,
	})
}

func (s *Server) handleStagingMove(w http.ResponseWriter, r *http.Request, _ *auth.SessionUser) {
	var payload struct {
		Folders            []string `json:"folders"`
		All                bool     `json:"all"`
		SkipDuplicates     *bool    `json:"skip_duplicates"`
		SkipHashDuplicates *bool    `json:"skip_hash_duplicates"`
	}
	if err := decodeJSON(r, &payload); err != nil {
		writeError(w, http.StatusBadRequest, "잘못된 요청 형식입니다.")
		return
	}

	activeGIDs := make(map[int]struct{})
	activeFolders := make(map[string]struct{})
	for _, d := range s.db.ListDownloads(200) {
		if d.Status == "queued" || d.Status == "downloading" {
			if d.GalleryID > 0 {
				activeGIDs[d.GalleryID] = struct{}{}
			}
			if d.FolderName != "" {
				activeFolders[d.FolderName] = struct{}{}
			}
		}
	}

	var folders []string
	if payload.All {
		items := packager.ListStagingFolders(s.cfg.StagingDir, s.db, s.lib, false)
		for _, it := range items {
			fn, _ := it["folder_name"].(string)
			if fn == "" {
				continue
			}
			if _, busy := activeFolders[fn]; busy {
				continue
			}
			if g, ok := it["gallery_id"].(int); ok {
				if _, busy := activeGIDs[g]; busy {
					continue
				}
			}
			folders = append(folders, fn)
		}
	} else {
		for _, f := range payload.Folders {
			if f != "" {
				folders = append(folders, f)
			}
		}
	}
	if len(folders) == 0 {
		writeError(w, http.StatusBadRequest, "이동할 폴더가 없습니다.")
		return
	}

	skipDup := strings.ToLower(s.db.GetSetting("skip_duplicates", "true")) == "true"
	if payload.SkipDuplicates != nil {
		skipDup = *payload.SkipDuplicates
	}
	job := s.moveMgr.StartJob(folders, skipDup, payload.SkipHashDuplicates)
	writeJSON(w, http.StatusOK, job)
}

func (s *Server) handleStagingMoveLogs(w http.ResponseWriter, r *http.Request, _ *auth.SessionUser) {
	writeJSON(w, http.StatusOK, map[string]any{"items": s.db.ListMoveLogs(100)})
}

func (s *Server) handleClearMoveLogs(w http.ResponseWriter, r *http.Request, _ *auth.SessionUser) {
	removed := s.db.ClearMoveLogs()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "removed": removed})
}

// handleStagingTwoSeg dispatches both:
//   GET /api/staging/move/{job_id}
//   GET /api/staging/{folder_name}/files
// avoiding Go 1.22 ServeMux wildcard pattern conflict.
func (s *Server) handleStagingTwoSeg(w http.ResponseWriter, r *http.Request, _ *auth.SessionUser) {
	seg1 := r.PathValue("seg1")
	seg2 := r.PathValue("seg2")
	if seg1 == "move" {
		job, ok := s.moveMgr.GetJob(seg2)
		if !ok {
			writeError(w, http.StatusNotFound, "작업을 찾을 수 없습니다.")
			return
		}
		writeJSON(w, http.StatusOK, job)
		return
	}
	if seg2 == "files" {
		files, err := packager.ListStagingFiles(seg1, s.cfg.StagingDir, s.db)
		if err != nil {
			if errors.Is(err, packager.ErrInvalidPath) {
				writeError(w, http.StatusBadRequest, err.Error())
			} else {
				writeError(w, http.StatusNotFound, err.Error())
			}
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"folder_name": seg1, "files": files})
		return
	}
	writeError(w, http.StatusNotFound, "API endpoint not found")
}

func (s *Server) handleStagingImage(w http.ResponseWriter, r *http.Request, _ *auth.SessionUser) {
	p, err := packager.ResolveStagingImagePath(r.PathValue("folder_name"), r.PathValue("filename"), s.cfg.StagingDir)
	if err != nil {
		if errors.Is(err, packager.ErrInvalidPath) {
			writeError(w, http.StatusBadRequest, err.Error())
		} else {
			writeError(w, http.StatusNotFound, err.Error())
		}
		return
	}
	http.ServeFile(w, r, p)
}

func (s *Server) handleDeleteStagingFolder(w http.ResponseWriter, r *http.Request, _ *auth.SessionUser) {
	if err := packager.DeleteStagingFolder(r.PathValue("folder_name"), s.cfg.StagingDir); err != nil {
		if errors.Is(err, packager.ErrInvalidPath) {
			writeError(w, http.StatusBadRequest, err.Error())
		} else {
			writeError(w, http.StatusNotFound, err.Error())
		}
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleDeleteStagingFile(w http.ResponseWriter, r *http.Request, _ *auth.SessionUser) {
	if err := packager.DeleteStagingFile(r.PathValue("folder_name"), r.PathValue("filename"), s.cfg.StagingDir); err != nil {
		if errors.Is(err, packager.ErrInvalidPath) {
			writeError(w, http.StatusBadRequest, err.Error())
		} else {
			writeError(w, http.StatusNotFound, err.Error())
		}
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleMarkStagingFileAd(w http.ResponseWriter, r *http.Request, _ *auth.SessionUser) {
	folderName := r.PathValue("folder_name")
	filename := r.PathValue("filename")
	p, err := packager.ResolveStagingImagePath(folderName, filename, s.cfg.StagingDir)
	if err != nil {
		if errors.Is(err, packager.ErrInvalidPath) {
			writeError(w, http.StatusBadRequest, err.Error())
		} else {
			writeError(w, http.StatusNotFound, err.Error())
		}
		return
	}
	h, err := packager.GetFileMD5(p)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	item := s.db.AddAdHash(h, "스테이징 등록: "+filename)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "item": item})
}
