package lrr

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"

	"hitomi-docker/internal/db"
	"hitomi-docker/internal/library"
)

type pbField struct {
	fieldNo  int
	wireType int
	varint   uint64
	bytes    []byte
}

func pbReadVarint(buf []byte, pos int) (uint64, int, error) {
	var result uint64
	var shift uint
	n := len(buf)
	for pos < n {
		b := buf[pos]
		pos++
		result |= uint64(b&0x7F) << shift
		if b&0x80 == 0 {
			return result, pos, nil
		}
		shift += 7
		if shift > 70 {
			return 0, pos, errors.New("malformed protobuf varint")
		}
	}
	return 0, pos, errors.New("unexpected EOF in protobuf varint")
}

func pbIterFields(buf []byte) []pbField {
	var out []pbField
	pos := 0
	n := len(buf)
	for pos < n {
		key, nextPos, err := pbReadVarint(buf, pos)
		if err != nil {
			break
		}
		pos = nextPos
		fno := int(key >> 3)
		wt := int(key & 0x07)
		switch wt {
		case 0:
			val, np, err := pbReadVarint(buf, pos)
			if err != nil {
				return out
			}
			pos = np
			out = append(out, pbField{fieldNo: fno, wireType: wt, varint: val})
		case 1:
			if pos+8 > n {
				return out
			}
			out = append(out, pbField{fieldNo: fno, wireType: wt, bytes: buf[pos : pos+8]})
			pos += 8
		case 2:
			length, np, err := pbReadVarint(buf, pos)
			if err != nil {
				return out
			}
			pos = np
			l := int(length)
			if l < 0 || pos+l > n {
				return out
			}
			out = append(out, pbField{fieldNo: fno, wireType: wt, bytes: buf[pos : pos+l]})
			pos += l
		case 5:
			if pos+4 > n {
				return out
			}
			out = append(out, pbField{fieldNo: fno, wireType: wt, bytes: buf[pos : pos+4]})
			pos += 4
		default:
			return out
		}
	}
	return out
}

type tachibkCategory struct {
	name  string
	order int
}

type tachibkManga struct {
	url         string
	title       string
	description string
	genres      []string
	categories  []int
	favorite    bool
}

func parseTachibkCategory(buf []byte) tachibkCategory {
	c := tachibkCategory{}
	for _, f := range pbIterFields(buf) {
		if f.fieldNo == 1 && f.wireType == 2 {
			c.name = string(f.bytes)
		} else if f.fieldNo == 2 && f.wireType == 0 {
			c.order = int(f.varint)
		}
	}
	return c
}

func parseTachibkManga(buf []byte) tachibkManga {
	m := tachibkManga{favorite: true}
	for _, f := range pbIterFields(buf) {
		switch f.fieldNo {
		case 2:
			if f.wireType == 2 {
				m.url = string(f.bytes)
			}
		case 3:
			if f.wireType == 2 {
				m.title = string(f.bytes)
			}
		case 6:
			if f.wireType == 2 {
				m.description = string(f.bytes)
			}
		case 7:
			if f.wireType == 2 {
				m.genres = append(m.genres, string(f.bytes))
			}
		case 17:
			if f.wireType == 0 {
				m.categories = append(m.categories, int(f.varint))
			} else if f.wireType == 2 {
				p := 0
				for p < len(f.bytes) {
					v, np, err := pbReadVarint(f.bytes, p)
					if err != nil {
						break
					}
					p = np
					m.categories = append(m.categories, int(v))
				}
			}
		case 100:
			if f.wireType == 0 {
				m.favorite = f.varint != 0
			}
		}
	}
	return m
}

func buildLRRLookupMaps(database *db.Database) (map[string]int, map[string]int) {
	arcidToGID := make(map[string]int)
	titleToGID := make(map[string]int)
	for _, a := range database.GetAllLRRArchives() {
		var gid int
		hasGID := false
		if a.GalleryID != nil {
			gid = *a.GalleryID
			hasGID = true
		} else if parsed, ok := ParseBackupGID(a.Filename, a.Tags); ok {
			gid = parsed
			hasGID = true
		}
		if hasGID {
			arcidToGID[strings.ToLower(a.ArcID)] = gid
			tkey := strings.ToLower(normalizeStem(a.Title))
			if tkey != "" {
				if _, exists := titleToGID[tkey]; !exists {
					titleToGID[tkey] = gid
				}
			}
		}
	}
	return arcidToGID, titleToGID
}

func resolveTachibkMangaGID(m tachibkManga, arcidToGID, titleToGID map[string]int) (int, bool) {
	haystacks := make([]string, 0, 2+len(m.genres))
	haystacks = append(haystacks, m.url, m.description)
	haystacks = append(haystacks, m.genres...)
	for _, text := range haystacks {
		if text == "" {
			continue
		}
		if sm := sourceIDRe.FindStringSubmatch(text); len(sm) >= 2 {
			if v, err := strconv.Atoi(sm[1]); err == nil {
				return v, true
			}
		}
		if sm := genericGIDURLRe.FindStringSubmatch(text); len(sm) >= 2 {
			if v, err := strconv.Atoi(sm[1]); err == nil {
				return v, true
			}
		}
		if sm := arcID40Re.FindStringSubmatch(text); len(sm) >= 2 {
			if gid, ok := arcidToGID[strings.ToLower(sm[1])]; ok && gid > 0 {
				return gid, true
			}
		}
	}
	if m.title != "" {
		if gid, ok := library.ExtractGalleryIDFromZip(m.title); ok && gid > 0 {
			return gid, true
		}
		tkey := strings.ToLower(normalizeStem(m.title))
		if gid, ok := titleToGID[tkey]; ok && gid > 0 {
			return gid, true
		}
	}
	return 0, false
}

func ParseTachibkBackup(rawBytes []byte, database *db.Database) (map[string]any, error) {
	data := rawBytes
	if len(data) >= 2 && data[0] == 0x1f && data[1] == 0x8b {
		gr, err := gzip.NewReader(bytes.NewReader(data))
		if err != nil {
			return nil, err
		}
		decompressed, err := io.ReadAll(gr)
		_ = gr.Close()
		if err != nil {
			return nil, err
		}
		data = decompressed
	}

	var rawCats []tachibkCategory
	var rawMangas []tachibkManga
	for _, f := range pbIterFields(data) {
		if f.fieldNo == 1 && f.wireType == 2 {
			rawMangas = append(rawMangas, parseTachibkManga(f.bytes))
		} else if f.fieldNo == 2 && f.wireType == 2 {
			rawCats = append(rawCats, parseTachibkCategory(f.bytes))
		}
	}

	arcidToGID, titleToGID := buildLRRLookupMaps(database)

	type catBucket struct {
		id         string
		name       string
		totalItems int
		gids       []int
		seen       map[int]struct{}
	}
	catByOrder := make(map[int]*catBucket)
	for idx, c := range rawCats {
		order := c.order
		if _, exists := catByOrder[order]; exists {
			order = idx
		}
		name := c.name
		if name == "" {
			name = fmt.Sprintf("카테고리 %d", order)
		}
		catByOrder[order] = &catBucket{
			id:   fmt.Sprintf("cat:%d", order),
			name: name,
			gids: []int{},
			seen: make(map[int]struct{}),
		}
	}
	uncat := &catBucket{
		id:   "cat:default",
		name: "기본 / 미분류",
		gids: []int{},
		seen: make(map[int]struct{}),
	}

	allGIDs := []int{}
	allSeen := make(map[int]struct{})
	skippedNonFav := 0

	for _, m := range rawMangas {
		if !m.favorite {
			skippedNonFav++
			continue
		}
		gid, hasGID := resolveTachibkMangaGID(m, arcidToGID, titleToGID)
		if hasGID && gid > 0 {
			if _, ok := allSeen[gid]; !ok {
				allSeen[gid] = struct{}{}
				allGIDs = append(allGIDs, gid)
			}
		}
		matchedAnyCat := false
		for _, order := range m.categories {
			bucket, ok := catByOrder[order]
			if !ok {
				continue
			}
			matchedAnyCat = true
			bucket.totalItems++
			if hasGID && gid > 0 {
				if _, seen := bucket.seen[gid]; !seen {
					bucket.seen[gid] = struct{}{}
					bucket.gids = append(bucket.gids, gid)
				}
			}
		}
		if !matchedAnyCat {
			uncat.totalItems++
			if hasGID && gid > 0 {
				if _, seen := uncat.seen[gid]; !seen {
					uncat.seen[gid] = struct{}{}
					uncat.gids = append(uncat.gids, gid)
				}
			}
		}
	}

	orders := make([]int, 0, len(catByOrder))
	for o := range catByOrder {
		orders = append(orders, o)
	}
	sort.Ints(orders)

	catsOut := make([]map[string]any, 0, len(orders)+1)
	for _, o := range orders {
		b := catByOrder[o]
		catsOut = append(catsOut, map[string]any{
			"id":            b.id,
			"name":          b.name,
			"total_items":   b.totalItems,
			"matched_count": len(b.gids),
			"gallery_ids":   b.gids,
		})
	}
	if uncat.totalItems > 0 {
		catsOut = append(catsOut, map[string]any{
			"id":            uncat.id,
			"name":          uncat.name,
			"total_items":   uncat.totalItems,
			"matched_count": len(uncat.gids),
			"gallery_ids":   uncat.gids,
		})
	}

	return map[string]any{
		"format":                "tachibk",
		"total_items":           len(rawMangas) - skippedNonFav,
		"skipped_non_favorites": skippedNonFav,
		"matched_total":         len(allGIDs),
		"all_gallery_ids":       allGIDs,
		"categories":            catsOut,
	}, nil
}

func ParseLRRBackupForFavorites(backupData map[string]any, database *db.Database) map[string]any {
	arcidToGID, _ := buildLRRLookupMaps(database)

	type backupArc struct {
		arcid string
		title string
		tags  string
		gid   int
	}
	allGIDs := []int{}
	allSeen := make(map[int]struct{})
	var backupArcs []backupArc

	if rawList, ok := backupData["archives"].([]any); ok {
		for _, item := range rawList {
			a, ok := item.(map[string]any)
			if !ok {
				continue
			}
			arcid := strings.TrimSpace(strVal(a["arcid"]))
			if arcid == "" {
				continue
			}
			fname := strVal(a["filename"])
			tags := strVal(a["tags"])
			gid, hasGID := ParseBackupGID(fname, tags)
			if !hasGID {
				if mapped, ok := arcidToGID[strings.ToLower(arcid)]; ok {
					gid = mapped
					hasGID = true
				}
			}
			if hasGID && gid > 0 {
				arcidToGID[strings.ToLower(arcid)] = gid
				if _, seen := allSeen[gid]; !seen {
					allSeen[gid] = struct{}{}
					allGIDs = append(allGIDs, gid)
				}
			}
			backupArcs = append(backupArcs, backupArc{
				arcid: arcid,
				title: strVal(a["title"]),
				tags:  tags,
				gid:   gid,
			})
		}
	}

	catsOut := []map[string]any{}
	if rawCats, ok := backupData["categories"].([]any); ok {
		for _, item := range rawCats {
			c, ok := item.(map[string]any)
			if !ok {
				continue
			}
			cid := strings.TrimSpace(strVal(c["catid"]))
			if cid == "" {
				cid = strings.TrimSpace(strVal(c["id"]))
			}
			name := strings.TrimSpace(strVal(c["name"]))
			if cid == "" || name == "" {
				continue
			}
			catArcSet := make(map[string]struct{})
			var catArcList []string
			if arr, ok := c["archives"].([]any); ok {
				for _, x := range arr {
					s := strings.ToLower(strVal(x))
					if s != "" {
						catArcSet[s] = struct{}{}
						catArcList = append(catArcList, s)
					}
				}
			}
			catSearch := strings.TrimSpace(strVal(c["search"]))
			gids := []int{}
			seen := make(map[int]struct{})
			totalItems := 0
			if catSearch != "" {
				tokens := parseLRRFilterTokens(catSearch)
				for _, ba := range backupArcs {
					_, inSet := catArcSet[strings.ToLower(ba.arcid)]
					arcObj := db.LRRArchive{ArcID: ba.arcid, Title: ba.title, Tags: ba.tags}
					if inSet || matchesLRRTokens(arcObj, tokens) {
						totalItems++
						if ba.gid > 0 {
							if _, ok := seen[ba.gid]; !ok {
								seen[ba.gid] = struct{}{}
								gids = append(gids, ba.gid)
							}
						}
					}
				}
			} else {
				totalItems = len(catArcSet)
				for _, aid := range catArcList {
					if gid, ok := arcidToGID[aid]; ok && gid > 0 {
						if _, s := seen[gid]; !s {
							seen[gid] = struct{}{}
							gids = append(gids, gid)
						}
					}
				}
			}
			catsOut = append(catsOut, map[string]any{
				"id":            cid,
				"name":          name,
				"total_items":   totalItems,
				"matched_count": len(gids),
				"gallery_ids":   gids,
			})
		}
	}

	return map[string]any{
		"format":          "lanraragi",
		"total_items":     len(backupArcs),
		"matched_total":   len(allGIDs),
		"all_gallery_ids": allGIDs,
		"categories":      catsOut,
	}
}

func ParseAnyFavoritesBackup(filename string, rawBytes []byte, database *db.Database) (map[string]any, error) {
	fname := strings.ToLower(filename)
	isGz := len(rawBytes) >= 2 && rawBytes[0] == 0x1f && rawBytes[1] == 0x8b
	if isGz || strings.HasSuffix(fname, ".tachibk") || strings.HasSuffix(fname, ".proto.gz") || strings.HasSuffix(fname, ".proto") {
		return ParseTachibkBackup(rawBytes, database)
	}
	var data map[string]any
	if err := json.Unmarshal(rawBytes, &data); err != nil {
		return nil, fmt.Errorf("JSON 파싱 실패: %w", err)
	}
	if _, hasCats := data["categories"]; hasCats {
		return ParseLRRBackupForFavorites(data, database), nil
	}
	if _, hasArcs := data["archives"]; hasArcs {
		return ParseLRRBackupForFavorites(data, database), nil
	}
	_, hasFavs := data["favorites"]
	_, hasFavTags := data["favorite_tags"]
	if hasFavs || hasFavTags {
		favs := []int{}
		if arr, ok := data["favorites"].([]any); ok {
			for _, x := range arr {
				if v, ok := intVal(x); ok && v > 0 {
					favs = append(favs, v)
				}
			}
		}
		tags := []string{}
		if arr, ok := data["favorite_tags"].([]any); ok {
			for _, x := range arr {
				if s, ok := x.(string); ok && strings.TrimSpace(s) != "" {
					tags = append(tags, strings.TrimSpace(s))
				}
			}
		}
		return map[string]any{
			"format":          "pupil",
			"total_items":     len(favs),
			"matched_total":   len(favs),
			"all_gallery_ids": favs,
			"favorite_tags":   tags,
			"categories":      []map[string]any{},
		}, nil
	}
	return nil, errors.New("지원하지 않는 백업 형식입니다. (.tachibk, LANraragi backup.json, pupil-backup.json 지원)")
}

func strVal(v any) string {
	if v == nil {
		return ""
	}
	if s, ok := v.(string); ok {
		return s
	}
	return fmt.Sprint(v)
}

func intVal(v any) (int, bool) {
	switch x := v.(type) {
	case float64:
		return int(x), true
	case int:
		return x, true
	case int64:
		return int(x), true
	case string:
		n, err := strconv.Atoi(strings.TrimSpace(x))
		if err == nil {
			return n, true
		}
	}
	return 0, false
}
