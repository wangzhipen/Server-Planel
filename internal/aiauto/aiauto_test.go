package aiauto

import (
	"strings"
	"testing"
	"time"
)

func TestSplitFacts(t *testing.T) {
	content, facts := splitFacts("## 结论\n磁盘写满\n\n```json\n{\"summary\":\"/var 写满\",\"cause\":\"日志未轮转\",\"solution\":\"配置 logrotate\",\"score\":72}\n```")
	if content != "## 结论\n磁盘写满" {
		t.Fatalf("content = %q", content)
	}
	if facts["summary"] != "/var 写满" || facts["cause"] != "日志未轮转" || facts["solution"] != "配置 logrotate" || facts["score"] != "72" {
		t.Fatalf("facts = %#v", facts)
	}
	plain, none := splitFacts("没有结构化块")
	if plain != "没有结构化块" || len(none) != 0 {
		t.Fatalf("plain = %q %#v", plain, none)
	}
}

func TestDue(t *testing.T) {
	location := time.FixedZone("CST", 8*3600)
	at := time.Date(2026, 10, 15, 8, 3, 0, 0, location) // Thursday
	daily := Settings{Inspection: true, Schedule: "daily", Hour: 8}
	if !due(daily, at) {
		t.Fatal("daily slot at 08:03 should be due")
	}
	ran := time.Date(2026, 10, 15, 8, 1, 0, 0, location)
	daily.LastRunAt = &ran
	if due(daily, at) {
		t.Fatal("a slot that already ran is not due again")
	}
	yesterday := ran.AddDate(0, 0, -1)
	daily.LastRunAt = &yesterday
	if !due(daily, at) {
		t.Fatal("yesterday's run does not cover today")
	}
	if due(Settings{Schedule: "daily", Hour: 9}, at) {
		t.Fatal("09:00 slot is not due at 08:03")
	}
	if due(Settings{Schedule: "weekly", Hour: 8, Weekday: 1}, at) || !due(Settings{Schedule: "weekly", Hour: 8, Weekday: 4}, at) {
		t.Fatal("weekly slot follows the weekday")
	}
}

func TestClaimCooldownAndConcurrency(t *testing.T) {
	service := &Service{}
	if !service.claim("probe:a", time.Hour) {
		t.Fatal("first claim")
	}
	if service.claim("probe:a", time.Hour) {
		t.Fatal("repeat within cooldown")
	}
	if !service.claim("probe:b", time.Hour) {
		t.Fatal("second key")
	}
	if service.claim("probe:c", time.Hour) {
		t.Fatal("at most two analyses at a time")
	}
	service.release()
	if !service.claim("probe:c", time.Hour) {
		t.Fatal("slot freed")
	}
}

func TestLevelFilter(t *testing.T) {
	if levelRank("critical") < levelRank("warning") || levelRank("resolved") != 0 || levelRank("down") != 2 {
		t.Fatal("level ranks")
	}
}

func TestSplitFactsWithTextAfterTheBlock(t *testing.T) {
	// The inspection on 2026-11-14 ended "…```\n\n需要我做哪一项的处置…": the
	// summary, score and findings were all lost and the json stayed in the body.
	answer := "## 总体结论\n两台主机证书快到期\n\n```json\n{\"summary\":\"证书快到期\",\"score\":80,\"findings\":[{\"title\":\"证书 7 天后到期\",\"severity\":\"warning\",\"hostId\":\"h1\"}]}\n```\n\n需要我做哪一项的处置，告诉我即可。"
	content, facts := splitFacts(answer)
	if facts["summary"] != "证书快到期" || facts["score"] != "80" {
		t.Fatalf("facts: %+v", facts)
	}
	if strings.Contains(content, "```") || strings.Contains(content, "需要我做") || !strings.Contains(content, "两台主机证书快到期") {
		t.Fatalf("body: %q", content)
	}
	if found := findingsFrom(answer); len(found) != 1 || found[0].Title != "证书 7 天后到期" {
		t.Fatalf("findings: %+v", found)
	}
	// An example block early in the text does not win over the real one.
	_, facts = splitFacts("例如：\n```json\n{\"summary\":\"示例\"}\n```\n正文\n```json\n{\"summary\":\"真的\"}\n```")
	if facts["summary"] != "真的" {
		t.Fatalf("last block: %+v", facts)
	}
}
