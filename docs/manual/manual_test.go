package manual

import (
	"regexp"
	"strings"
	"testing"
)

func TestSectionsCoverEveryChapter(t *testing.T) {
	sections := Sections()
	chapters := map[string]bool{}
	anchor := regexp.MustCompile(`^[a-z0-9-]+$`)
	seen := map[string]bool{}
	for _, section := range sections {
		chapters[section.Chapter] = true
		if !anchor.MatchString(section.Anchor) || section.Title == "" {
			t.Errorf("bad section %+v", section)
		}
		key := section.Chapter + "#" + section.Anchor
		if seen[key] {
			t.Errorf("duplicate anchor %s", key)
		}
		seen[key] = true
	}
	for _, chapter := range []string{"ai", "hosts", "apps", "monitoring", "security", "settings"} {
		if !chapters[chapter] {
			t.Errorf("chapter %s has no sections", chapter)
		}
	}
	if chapters["README"] {
		t.Error("README is not a chapter")
	}
}

func TestSearchFindsTheRightSection(t *testing.T) {
	for query, want := range map[string]string{
		"怎么在终端里用 AI":  "hosts#terminal",
		"SSH 终端 广播输入": "hosts#terminal",
		"AI 填写":       "ai#ai",
	} {
		hits := Search(query, 3)
		found := false
		for _, hit := range hits {
			if hit.Chapter+"#"+hit.Anchor == want {
				found = true
			}
		}
		if !found {
			titles := make([]string, 0, len(hits))
			for _, hit := range hits {
				titles = append(titles, hit.Chapter+"#"+hit.Anchor)
			}
			t.Errorf("%q: want %s in %s", query, want, strings.Join(titles, ", "))
		}
	}
	if len(Search("怎么", 3)) != 0 || len(Search("", 3)) != 0 {
		t.Error("an empty query matched")
	}
	if got := searchTerms("网站伪静态 nginx"); strings.Join(got, ",") != "网站,站伪,伪静,静态,nginx" {
		t.Errorf("terms: %v", got)
	}
}
