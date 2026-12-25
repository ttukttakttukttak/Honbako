package lrr

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"net/url"
	"strconv"
	"time"

	"hitomi-docker/internal/db"
)

func isoUTC(ts int64) string {
	if ts <= 0 {
		ts = time.Now().Unix()
	}
	return time.Unix(ts, 0).UTC().Format("2006-01-02T15:04:05Z")
}

func xmlEsc(s string) string {
	var buf bytes.Buffer
	_ = xml.EscapeText(&buf, []byte(s))
	return buf.String()
}

func BuildOPDSRoot(baseURL string, categories []db.LRRCategory) string {
	now := isoUTC(0)
	var b bytes.Buffer
	b.WriteString(`<?xml version="1.0" encoding="UTF-8"?>` + "\n")
	b.WriteString(`<feed xmlns="http://www.w3.org/2005/Atom" xmlns:opds="http://opds-spec.org/2010/catalog" xmlns:pse="http://vaemendis.net/opds-pse/ns">`)
	fmt.Fprintf(&b, `<id>%s/api/opds</id>`, xmlEsc(baseURL))
	b.WriteString(`<title>Honbako Library (LRR)</title>`)
	fmt.Fprintf(&b, `<updated>%s</updated>`, now)
	fmt.Fprintf(&b, `<link rel="self" href="%s/api/opds" type="application/atom+xml;profile=opds-catalog;kind=navigation"/>`, xmlEsc(baseURL))
	fmt.Fprintf(&b, `<link rel="start" href="%s/api/opds" type="application/atom+xml;profile=opds-catalog;kind=navigation"/>`, xmlEsc(baseURL))
	fmt.Fprintf(&b, `<link rel="search" href="%s/api/opds/opensearch.xml" type="application/opensearchdescription+xml"/>`, xmlEsc(baseURL))

	addNav := func(entryID, title, href, content string) {
		b.WriteString(`<entry>`)
		fmt.Fprintf(&b, `<id>%s</id>`, xmlEsc(entryID))
		fmt.Fprintf(&b, `<title>%s</title>`, xmlEsc(title))
		fmt.Fprintf(&b, `<updated>%s</updated>`, now)
		fmt.Fprintf(&b, `<content type="text">%s</content>`, xmlEsc(content))
		fmt.Fprintf(&b, `<link rel="subsection" href="%s" type="application/atom+xml;profile=opds-catalog;kind=acquisition"/>`, xmlEsc(href))
		b.WriteString(`</entry>`)
	}

	addNav("all", "전체 아카이브 (최신순)", baseURL+"/api/opds/feed?sortby=date_added&order=desc", "전체 라이브러리")
	addNav("favorites", "★ 즐겨찾기", baseURL+"/api/opds/feed?category="+CatFavoritesID+"&sortby=date_added&order=desc", "즐겨찾기한 보유 작품")
	addNav("new", "새로운 아카이브", baseURL+"/api/opds/feed?newonly=true", "읽지 않은 신규 작품")
	addNav("title", "전체 아카이브 (제목순)", baseURL+"/api/opds/feed?sortby=title&order=asc", "제목 가나다/알파벳순")
	for _, c := range categories {
		content := c.Search
		if content == "" {
			content = c.Name
		}
		addNav("cat:"+c.ID, "카테고리: "+c.Name, baseURL+"/api/opds/feed?category="+url.QueryEscape(c.ID), content)
	}
	b.WriteString(`</feed>`)
	return b.String()
}

func BuildOPDSOpenSearch(baseURL string) string {
	return fmt.Sprintf(
		"<?xml version=\"1.0\" encoding=\"UTF-8\"?>\n"+
			"<OpenSearchDescription xmlns=\"http://a9.com/-/spec/opensearch/1.1/\">"+
			"<ShortName>Honbako LRR</ShortName>"+
			"<Description>Search local manga library</Description>"+
			"<Url type=\"application/atom+xml;profile=opds-catalog;kind=acquisition\" template=\"%s/api/opds/feed?filter={searchTerms}\"/>"+
			"</OpenSearchDescription>",
		xmlEsc(baseURL),
	)
}

func BuildOPDSFeed(baseURL string, result SearchResult, title string, start, length int, queryParams map[string]string) string {
	if title == "" {
		title = "Honbako Library"
	}
	now := isoUTC(0)
	var b bytes.Buffer
	b.WriteString(`<?xml version="1.0" encoding="UTF-8"?>` + "\n")
	b.WriteString(`<feed xmlns="http://www.w3.org/2005/Atom" xmlns:opds="http://opds-spec.org/2010/catalog" xmlns:pse="http://vaemendis.net/opds-pse/ns" xmlns:dc="http://purl.org/dc/terms/">`)
	fmt.Fprintf(&b, `<id>%s/api/opds/feed</id>`, xmlEsc(baseURL))
	fmt.Fprintf(&b, `<title>%s</title>`, xmlEsc(title))
	fmt.Fprintf(&b, `<updated>%s</updated>`, now)

	encodeQP := func(st, ln int) string {
		vals := url.Values{}
		for k, v := range queryParams {
			vals.Set(k, v)
		}
		vals.Set("start", strconv.Itoa(st))
		vals.Set("length", strconv.Itoa(ln))
		return vals.Encode()
	}

	if start+length < result.RecordsFiltered {
		href := baseURL + "/api/opds/feed?" + encodeQP(start+length, length)
		fmt.Fprintf(&b, `<link rel="next" href="%s" type="application/atom+xml;profile=opds-catalog;kind=acquisition"/>`, xmlEsc(href))
	}
	if start > 0 {
		prev := start - length
		if prev < 0 {
			prev = 0
		}
		href := baseURL + "/api/opds/feed?" + encodeQP(prev, length)
		fmt.Fprintf(&b, `<link rel="previous" href="%s" type="application/atom+xml;profile=opds-catalog;kind=acquisition"/>`, xmlEsc(href))
	}

	for _, a := range result.Data {
		arcid := a.ArcID
		b.WriteString(`<entry>`)
		fmt.Fprintf(&b, `<id>urn:lrr:%s</id>`, xmlEsc(arcid))
		fmt.Fprintf(&b, `<title>%s</title>`, xmlEsc(a.Title))
		fmt.Fprintf(&b, `<updated>%s</updated>`, isoUTC(a.DateAdded))
		if a.Artist != "" {
			fmt.Fprintf(&b, `<author><name>%s</name></author>`, xmlEsc(a.Artist))
		}
		fmt.Fprintf(&b, `<summary type="text">%s</summary>`, xmlEsc(a.Tags))
		thumbURL := baseURL + "/api/archives/" + arcid + "/thumbnail"
		fmt.Fprintf(&b, `<link rel="http://opds-spec.org/image/thumbnail" href="%s" type="image/jpeg"/>`, xmlEsc(thumbURL))
		fmt.Fprintf(&b, `<link rel="http://opds-spec.org/image" href="%s" type="image/jpeg"/>`, xmlEsc(thumbURL))
		streamURL := baseURL + "/api/opds/" + arcid + "/page/{pageNumber}"
		fmt.Fprintf(&b, `<link rel="http://vaemendis.net/opds-pse/stream" href="%s" type="image/webp" pse:count="%d"/>`, xmlEsc(streamURL), a.PageCount)
		dlURL := baseURL + "/api/archives/" + arcid + "/download"
		fmt.Fprintf(&b, `<link rel="http://opds-spec.org/acquisition" href="%s" type="application/zip"/>`, xmlEsc(dlURL))
		b.WriteString(`</entry>`)
	}
	b.WriteString(`</feed>`)
	return b.String()
}
