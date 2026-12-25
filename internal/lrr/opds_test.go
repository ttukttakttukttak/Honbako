package lrr

import (
	"encoding/xml"
	"strings"
	"testing"

	"hitomi-docker/internal/db"
)

func TestBuildOPDSRootAndOpenSearchValidXML(t *testing.T) {
	base := "http://localhost:8530"
	cats := []db.LRRCategory{
		{ID: "CAT_1", Name: "Test & Special <Cat>", Search: "tag:demo"},
	}

	rootXML := BuildOPDSRoot(base, cats)
	var doc any
	if err := xml.Unmarshal([]byte(rootXML), &doc); err != nil {
		t.Fatalf("BuildOPDSRoot returned invalid XML: %v", err)
	}
	if !strings.Contains(rootXML, "Test &amp; Special &lt;Cat&gt;") {
		t.Errorf("expected XML-escaped category name in OPDS root")
	}

	osXML := BuildOPDSOpenSearch(base)
	if err := xml.Unmarshal([]byte(osXML), &doc); err != nil {
		t.Fatalf("BuildOPDSOpenSearch returned invalid XML: %v", err)
	}
}
