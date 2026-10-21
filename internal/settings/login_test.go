package settings

import (
	"strings"
	"testing"
)

func TestLoginPageValidation(t *testing.T) {
	value, err := normalizeLoginPage(LoginPage{Title: "  运维平台 ", Notice: "第一行\r\n第二行", ICP: "京ICP备00000000号-1"})
	if err != nil || value.Title != "运维平台" || value.Notice != "第一行\n第二行" || value.NoticeLevel != "info" {
		t.Fatalf("value=%+v err=%v", value, err)
	}
	for _, bad := range []LoginPage{
		{Title: strings.Repeat("长", 41)},
		{Contact: "a\nb"},
		{Notice: strings.Repeat("x", 501)},
		{NoticeLevel: "danger"},
	} {
		if _, err := normalizeLoginPage(bad); err == nil {
			t.Fatalf("%+v was accepted", bad)
		}
	}
}
