package packager

import (
	"archive/zip"
	"crypto/md5"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"hitomi-docker/internal/config"
	"hitomi-docker/internal/db"
	"hitomi-docker/internal/hitomi"
	"hitomi-docker/internal/library"
	"hitomi-docker/internal/lrr"
	"hitomi-docker/internal/mem"
)

var (
	renamePattern = regexp.MustCompile(`\((\d{4,})\)\.zip$`)
	imageExts     = []string{".jpg", ".jpeg", ".png", ".gif", ".bmp", ".webp", ".avif"}
	extRank       = map[string]int{".webp": 0, ".png": 1, ".jpg": 2, ".jpeg": 3, ".gif": 4, ".avif": 5}
)

var (
	ErrInvalidPath = errors.New("유효하지 않은 경로입니다.")
	ErrNotFound    = errors.New("대상 파일 또는 폴더를 찾을 수 없습니다.")
)

func isImageFile(name string) bool {
	low := strings.ToLower(name)
	for _, ext := range imageExts {
		if strings.HasSuffix(low, ext) {
			return true
		}
	}
	return false
}

func GetFileMD5(filePath string) (string, error) {
	f, err := os.Open(filePath)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := md5.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func BuildFinalZipName(folderName string, fileCount int) string {
	zipName := fmt.Sprintf("p%04d %s.zip", fileCount, folderName)
	if m := renamePattern.FindStringSubmatch(zipName); len(m) >= 2 {
		num := m[1]
		title := strings.TrimSpace(strings.Replace(zipName, fmt.Sprintf(" (%s).zip", num), "", 1))
		return fmt.Sprintf("{%s} %s.zip", num, title)
	}
	return zipName
}

func safeChildDir(baseDir, folderName string) (string, error) {
	if folderName == "" || strings.Contains(folderName, "/") || strings.Contains(folderName, `\`) || folderName == "." || folderName == ".." {
		return "", ErrInvalidPath
	}
	baseAbs, err := filepath.Abs(baseDir)
	if err != nil {
		return "", ErrInvalidPath
	}
	target := filepath.Join(baseAbs, folderName)
	if filepath.Dir(target) != baseAbs {
		return "", ErrInvalidPath
	}
	return target, nil
}

func safeChildFile(folderPath, filename string) (string, error) {
	if filename == "" || strings.Contains(filename, "/") || strings.Contains(filename, `\`) || filename == "." || filename == ".." {
		return "", ErrInvalidPath
	}
	folderAbs, err := filepath.Abs(folderPath)
	if err != nil {
		return "", ErrInvalidPath
	}
	target := filepath.Join(folderAbs, filename)
	if filepath.Dir(target) != folderAbs {
		return "", ErrInvalidPath
	}
	return target, nil
}

func ListStagingFolders(stagingDir string, database *db.Database, lib *library.Index, computeAdCounts bool) []map[string]any {
	entries, err := os.ReadDir(stagingDir)
	if err != nil {
		return []map[string]any{}
	}
	type dirItem struct {
		name  string
		path  string
		mtime int64
	}
	var dirs []dirItem
	for _, e := range entries {
		name := e.Name()
		if !e.IsDir() || strings.HasPrefix(name, ".") || name == "@eaDir" {
			continue
		}
		var mt int64
		if info, err := e.Info(); err == nil {
			mt = info.ModTime().Unix()
		}
		dirs = append(dirs, dirItem{name: name, path: filepath.Join(stagingDir, name), mtime: mt})
	}
	sort.Slice(dirs, func(i, j int) bool { return dirs[i].mtime > dirs[j].mtime })

	var adHashes map[string]struct{}
	if computeAdCounts {
		adHashes = database.GetAdHashSet()
	}

	out := make([]map[string]any, 0, len(dirs))
	for _, d := range dirs {
		fentries, err := os.ReadDir(d.path)
		if err != nil {
			continue
		}
		type fileEntry struct {
			name string
			path string
			size int64
		}
		var files []fileEntry
		for _, fe := range fentries {
			if fe.IsDir() || strings.HasPrefix(fe.Name(), ".") {
				continue
			}
			var sz int64
			if info, err := fe.Info(); err == nil {
				sz = info.Size()
			}
			files = append(files, fileEntry{name: fe.Name(), path: filepath.Join(d.path, fe.Name()), size: sz})
		}
		sort.Slice(files, func(i, j int) bool { return strings.ToLower(files[i].name) < strings.ToLower(files[j].name) })

		var totalBytes int64
		adCount := 0
		firstImage := ""
		for _, f := range files {
			totalBytes += f.size
			if firstImage == "" && isImageFile(f.name) {
				firstImage = f.name
			}
			if computeAdCounts && len(adHashes) > 0 {
				if h, err := GetFileMD5(f.path); err == nil {
					if _, isAd := adHashes[h]; isAd {
						adCount++
					}
				}
			}
		}

		var gidVal any
		existingFiles := []string{}
		if gid, ok := library.ExtractGalleryIDFromFolder(d.name); ok {
			gidVal = gid
			existingFiles = lib.GetFiles(gid)
		}

		hashDupFiles := []string{}
		if firstImage != "" {
			if sha, err := lrr.ComputeFileSHA512(filepath.Join(d.path, firstImage)); err == nil {
				for _, m := range database.FindLRRArchivesBySHA512(sha) {
					if fn, ok := m["filename"].(string); ok {
						hashDupFiles = append(hashDupFiles, fn)
					}
				}
			}
		}

		previewURL := ""
		if firstImage != "" {
			previewURL = fmt.Sprintf("/api/staging/%s/image/%s", d.name, firstImage)
		}
		predCount := len(files) - adCount
		if predCount < 0 {
			predCount = 0
		}

		out = append(out, map[string]any{
			"folder_name":          d.name,
			"gallery_id":           gidVal,
			"file_count":           len(files),
			"total_bytes":          totalBytes,
			"ad_count":             adCount,
			"already_owned":        len(existingFiles) > 0,
			"existing_files":       existingFiles,
			"hash_duplicate":       len(hashDupFiles) > 0,
			"hash_duplicate_files": hashDupFiles,
			"first_image":          firstImage,
			"preview_url":          previewURL,
			"predicted_zip_name":   BuildFinalZipName(d.name, predCount),
			"modified_at":          d.mtime,
		})
	}
	return out
}

func ListStagingFiles(folderName, stagingDir string, database *db.Database) ([]map[string]any, error) {
	folderPath, err := safeChildDir(stagingDir, folderName)
	if err != nil {
		return nil, err
	}
	st, err := os.Stat(folderPath)
	if err != nil || !st.IsDir() {
		return nil, ErrNotFound
	}
	entries, err := os.ReadDir(folderPath)
	if err != nil {
		return nil, err
	}
	sort.Slice(entries, func(i, j int) bool { return strings.ToLower(entries[i].Name()) < strings.ToLower(entries[j].Name()) })
	adHashes := database.GetAdHashSet()
	out := make([]map[string]any, 0, len(entries))
	for _, e := range entries {
		if e.IsDir() || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		fpath := filepath.Join(folderPath, e.Name())
		var sz int64
		if info, err := e.Info(); err == nil {
			sz = info.Size()
		}
		h, _ := GetFileMD5(fpath)
		_, isAd := adHashes[h]
		out = append(out, map[string]any{
			"filename": e.Name(),
			"size":     sz,
			"md5":      h,
			"is_ad":    isAd,
			"is_image": isImageFile(e.Name()),
		})
	}
	return out, nil
}

func ResolveStagingImagePath(folderName, filename, stagingDir string) (string, error) {
	folderPath, err := safeChildDir(stagingDir, folderName)
	if err != nil {
		return "", err
	}
	filePath, err := safeChildFile(folderPath, filename)
	if err != nil {
		return "", err
	}
	st, err := os.Stat(filePath)
	if err != nil || st.IsDir() {
		return "", ErrNotFound
	}
	return filePath, nil
}

func DeleteStagingFile(folderName, filename, stagingDir string) error {
	p, err := ResolveStagingImagePath(folderName, filename, stagingDir)
	if err != nil {
		return err
	}
	return os.Remove(p)
}

func DeleteStagingFolder(folderName, stagingDir string) error {
	folderPath, err := safeChildDir(stagingDir, folderName)
	if err != nil {
		return err
	}
	if _, err := os.Stat(folderPath); err != nil {
		return ErrNotFound
	}
	return os.RemoveAll(folderPath)
}

func PackageSingleFolder(
	cfg *config.Config,
	td *hitomi.TagDictionary,
	hitomiIdx *hitomi.LocalIndex,
	folderName string,
	stagingDir string,
	libraryDir string,
	adHashes map[string]struct{},
	skipDuplicates bool,
	skipHashDuplicates *bool,
	database *db.Database,
	lib *library.Index,
) map[string]any {
	var gidPtr *int
	var gidVal any
	if gid, ok := library.ExtractGalleryIDFromFolder(folderName); ok {
		g := gid
		gidPtr = &g
		gidVal = g
	}

	makeRes := func(status, msg, zipName string, fcnt, ads int) map[string]any {
		return map[string]any{
			"folder_name":    folderName,
			"gallery_id":     gidVal,
			"status":         status,
			"message":        msg,
			"final_zip_name": zipName,
			"file_count":     fcnt,
			"removed_ads":    ads,
		}
	}

	folderPath, err := safeChildDir(stagingDir, folderName)
	if err != nil {
		return makeRes("failed", err.Error(), "", 0, 0)
	}
	if st, err := os.Stat(folderPath); err != nil || !st.IsDir() {
		return makeRes("failed", "폴더가 존재하지 않습니다.", "", 0, 0)
	}

	if skipDuplicates && gidPtr != nil && lib.IsOwned(*gidPtr) {
		existing := lib.GetFiles(*gidPtr)
		msg := "이미 보유중"
		if len(existing) > 0 {
			msg = fmt.Sprintf("이미 보유중 (%s)", existing[0])
		}
		database.AddMoveLog(folderName, gidPtr, "", 0, 0, "skipped_duplicate", msg)
		return makeRes("skipped_duplicate", msg, "", 0, 0)
	}

	entries, err := os.ReadDir(folderPath)
	if err != nil {
		return makeRes("failed", err.Error(), "", 0, 0)
	}
	var nonEmpty []string
	for _, e := range entries {
		if e.IsDir() || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		fp := filepath.Join(folderPath, e.Name())
		if info, err := e.Info(); err == nil && info.Size() == 0 {
			_ = os.Remove(fp)
			continue
		}
		nonEmpty = append(nonEmpty, fp)
	}
	sort.Slice(nonEmpty, func(i, j int) bool { return strings.ToLower(filepath.Base(nonEmpty[i])) < strings.ToLower(filepath.Base(nonEmpty[j])) })

	var validFiles []string
	removedAds := 0
	for _, fp := range nonEmpty {
		h, err := GetFileMD5(fp)
		if err != nil {
			return makeRes("failed", fmt.Sprintf("해시 계산 실패: %v", err), "", 0, removedAds)
		}
		if _, isAd := adHashes[h]; isAd {
			if err := os.Remove(fp); err == nil {
				removedAds++
			}
		} else {
			validFiles = append(validFiles, fp)
		}
	}

	// Deduplicate same-stem files with different extensions
	byStem := make(map[string][]string)
	for _, fp := range validFiles {
		base := filepath.Base(fp)
		ext := filepath.Ext(base)
		stem := strings.ToLower(strings.TrimSuffix(base, ext))
		byStem[stem] = append(byStem[stem], fp)
	}
	var deduped []string
	for _, grp := range byStem {
		if len(grp) == 1 {
			deduped = append(deduped, grp[0])
			continue
		}
		sort.Slice(grp, func(i, j int) bool {
			ei := strings.ToLower(filepath.Ext(grp[i]))
			ej := strings.ToLower(filepath.Ext(grp[j]))
			ri, ok := extRank[ei]
			if !ok {
				ri = 99
			}
			rj, ok := extRank[ej]
			if !ok {
				rj = 99
			}
			if ri != rj {
				return ri < rj
			}
			return strings.ToLower(filepath.Base(grp[i])) < strings.ToLower(filepath.Base(grp[j]))
		})
		deduped = append(deduped, grp[0])
		for _, dup := range grp[1:] {
			_ = os.Remove(dup)
		}
	}
	sort.Slice(deduped, func(i, j int) bool { return strings.ToLower(filepath.Base(deduped[i])) < strings.ToLower(filepath.Base(deduped[j])) })
	validFiles = deduped

	fileCount := len(validFiles)
	if fileCount == 0 {
		msg := "처리할 유효 파일이 없습니다."
		database.AddMoveLog(folderName, gidPtr, "", 0, removedAds, "empty", msg)
		return makeRes("empty", msg, "", 0, removedAds)
	}

	checkHashDup := skipDuplicates
	if skipHashDuplicates != nil {
		checkHashDup = *skipHashDuplicates
	}
	if checkHashDup {
		if sha, err := lrr.ComputeFileSHA512(validFiles[0]); err == nil {
			matches := database.FindLRRArchivesBySHA512(sha)
			if len(matches) > 0 {
				fn, _ := matches[0]["filename"].(string)
				msg := fmt.Sprintf("표지 해시 중복 (%s)", fn)
				database.AddMoveLog(folderName, gidPtr, "", 0, removedAds, "skipped_duplicate", msg)
				return makeRes("skipped_duplicate", msg, "", 0, removedAds)
			}
		}
	}

	finalZipName := BuildFinalZipName(folderName, fileCount)
	_ = os.MkdirAll(libraryDir, 0o755)
	finalZipPath := filepath.Join(libraryDir, finalZipName)
	tmpZipPath := filepath.Join(libraryDir, ".tmp_"+db.RandomHex(12)+".zip")

	if err := writeZipAtomic(tmpZipPath, finalZipPath, folderName, validFiles); err != nil {
		_ = os.Remove(tmpZipPath)
		msg := fmt.Sprintf("ZIP 생성/이동 실패: %v", err)
		database.AddMoveLog(folderName, gidPtr, finalZipName, fileCount, removedAds, "failed", msg)
		return makeRes("failed", msg, finalZipName, fileCount, removedAds)
	}

	if err := os.RemoveAll(folderPath); err != nil {
		lib.AddFile(finalZipName)
		msg := fmt.Sprintf("이동 완료했으나 원본 폴더 삭제 실패: %v", err)
		database.AddMoveLog(folderName, gidPtr, finalZipName, fileCount, removedAds, "moved", msg)
		return makeRes("moved", msg, finalZipName, fileCount, removedAds)
	}

	lib.AddFile(finalZipName)
	_, _ = lrr.RegisterMovedZipInLRR(cfg, td, finalZipPath, gidPtr, fileCount, database, hitomiIdx)
	if gidPtr != nil {
		database.UpsertDownload(*gidPtr, "", folderName, "moved", fileCount, fileCount, "")
	}
	msg := "완료"
	if removedAds > 0 {
		msg = fmt.Sprintf("완료 (광고 %d장 제거)", removedAds)
	}
	database.AddMoveLog(folderName, gidPtr, finalZipName, fileCount, removedAds, "moved", msg)
	return makeRes("moved", msg, finalZipName, fileCount, removedAds)
}

func writeZipAtomic(tmpZipPath, finalZipPath, folderName string, validFiles []string) error {
	f, err := os.Create(tmpZipPath)
	if err != nil {
		return err
	}
	zw := zip.NewWriter(f)
	for _, fp := range validFiles {
		info, err := os.Stat(fp)
		if err != nil {
			_ = zw.Close()
			_ = f.Close()
			return err
		}
		hdr, err := zip.FileInfoHeader(info)
		if err != nil {
			_ = zw.Close()
			_ = f.Close()
			return err
		}
		hdr.Name = folderName + "/" + filepath.Base(fp)
		hdr.Method = zip.Deflate
		w, err := zw.CreateHeader(hdr)
		if err != nil {
			_ = zw.Close()
			_ = f.Close()
			return err
		}
		src, err := os.Open(fp)
		if err != nil {
			_ = zw.Close()
			_ = f.Close()
			return err
		}
		_, copyErr := io.Copy(w, src)
		_ = src.Close()
		if copyErr != nil {
			_ = zw.Close()
			_ = f.Close()
			return copyErr
		}
	}
	if err := zw.Close(); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(tmpZipPath, finalZipPath)
}

func triggerLANraragiScan(database *db.Database) {
	settings := database.GetSettings()
	baseURL := strings.TrimRight(strings.TrimSpace(settings["lanraragi_url"]), "/")
	apiKey := strings.TrimSpace(settings["lanraragi_api_key"])
	if baseURL == "" || apiKey == "" {
		return
	}
	req, err := http.NewRequest(http.MethodPost, baseURL+"/api/minion/shinobu/rescan", nil)
	if err != nil {
		return
	}
	req.Header.Set("Authorization", "Bearer "+apiKey)
	client := &http.Client{Timeout: 10 * time.Second}
	resp, err := client.Do(req)
	if err == nil {
		_, _ = io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
	}
}

type MoveJob struct {
	JobID      string           `json:"job_id"`
	Status     string           `json:"status"`
	Total      int              `json:"total"`
	Done       int              `json:"done"`
	Moved      int              `json:"moved"`
	Skipped    int              `json:"skipped"`
	Failed     int              `json:"failed"`
	RemovedAds int              `json:"removed_ads"`
	Results    []map[string]any `json:"results"`
	StartedAt  int64            `json:"started_at"`
	FinishedAt int64            `json:"finished_at"`
}

type MoveJobManager struct {
	cfg       *config.Config
	db        *db.Database
	lib       *library.Index
	td        *hitomi.TagDictionary
	hitomiIdx *hitomi.LocalIndex

	mu   sync.Mutex
	jobs map[string]*MoveJob
}

func NewMoveJobManager(cfg *config.Config, database *db.Database, lib *library.Index, td *hitomi.TagDictionary, hitomiIdx *hitomi.LocalIndex) *MoveJobManager {
	return &MoveJobManager{
		cfg:       cfg,
		db:        database,
		lib:       lib,
		td:        td,
		hitomiIdx: hitomiIdx,
		jobs:      make(map[string]*MoveJob),
	}
}

func (m *MoveJobManager) StartJob(folders []string, skipDuplicates bool, skipHashDuplicates *bool) MoveJob {
	jobID := db.RandomHex(6)
	job := &MoveJob{
		JobID:     jobID,
		Status:    "running",
		Total:     len(folders),
		Results:   []map[string]any{},
		StartedAt: time.Now().Unix(),
	}
	m.mu.Lock()
	m.jobs[jobID] = job
	if len(m.jobs) > 30 {
		type kv struct {
			id string
			ts int64
		}
		var arr []kv
		for k, v := range m.jobs {
			arr = append(arr, kv{id: k, ts: v.StartedAt})
		}
		sort.Slice(arr, func(i, j int) bool { return arr[i].ts < arr[j].ts })
		for i := 0; i < len(arr)-30; i++ {
			delete(m.jobs, arr[i].id)
		}
	}
	cp := *job
	m.mu.Unlock()

	folderCopy := append([]string(nil), folders...)
	go m.runJob(jobID, folderCopy, skipDuplicates, skipHashDuplicates)
	return cp
}

func (m *MoveJobManager) runJob(jobID string, folders []string, skipDuplicates bool, skipHashDuplicates *bool) {
	adHashes := m.db.GetAdHashSet()
	m.lib.EnsureFresh()

	zipWorkers := m.cfg.ZipWorkers
	if v, err := strconv.Atoi(m.db.GetSetting("zip_workers", strconv.Itoa(m.cfg.ZipWorkers))); err == nil {
		if v < 1 {
			v = 1
		}
		if v > 16 {
			v = 16
		}
		zipWorkers = v
	}

	ch := make(chan string, len(folders))
	for _, fn := range folders {
		ch <- fn
	}
	close(ch)

	var movedAny bool
	var wg sync.WaitGroup
	for i := 0; i < zipWorkers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for fname := range ch {
				res := PackageSingleFolder(
					m.cfg, m.td, m.hitomiIdx,
					fname, m.cfg.StagingDir, m.cfg.LibraryDir,
					adHashes, skipDuplicates, skipHashDuplicates,
					m.db, m.lib,
				)
				m.mu.Lock()
				if job, ok := m.jobs[jobID]; ok {
					job.Done++
					if ads, ok := res["removed_ads"].(int); ok {
						job.RemovedAds += ads
					}
					switch res["status"] {
					case "moved":
						job.Moved++
						movedAny = true
					case "skipped_duplicate":
						job.Skipped++
					default:
						job.Failed++
					}
					job.Results = append(job.Results, res)
				}
				m.mu.Unlock()
			}
		}()
	}
	wg.Wait()

	m.mu.Lock()
	if job, ok := m.jobs[jobID]; ok {
		job.Status = "completed"
		job.FinishedAt = time.Now().Unix()
	}
	m.mu.Unlock()

	if movedAny {
		triggerLANraragiScan(m.db)
	}
	mem.ReleaseMemory()
}

func (m *MoveJobManager) GetJob(jobID string) (*MoveJob, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	job, ok := m.jobs[jobID]
	if !ok {
		return nil, false
	}
	cp := *job
	cp.Results = append([]map[string]any(nil), job.Results...)
	return &cp, true
}
