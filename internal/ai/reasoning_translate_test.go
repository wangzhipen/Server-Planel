package ai

import (
	"context"
	"errors"
	"testing"
)

func TestTranslateReasoningSkipsChineseAndEmpty(t *testing.T) {
	service := &Service{}
	if _, err := service.TranslateReasoning(context.Background(), "u1", "", "", "  "); !errors.Is(err, ErrNothingToTranslate) {
		t.Fatalf("empty: %v", err)
	}
	chinese := "先读取 host_diagnose 的结果，再看 nginx 日志。"
	if got, err := service.TranslateReasoning(context.Background(), "u1", "", "", chinese); err != nil || got != chinese {
		t.Fatalf("chinese: %q %v", got, err)
	}
	if mostlyChinese("Checking the nginx error log before restarting the service.") {
		t.Fatal("english read as chinese")
	}
}
