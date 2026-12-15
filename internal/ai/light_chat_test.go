package ai

import "testing"

func TestLightQuestion(t *testing.T) {
	for _, text := range []string{"web02 磁盘用了多少", "现在有几台主机在线？", "how much memory does web02 use"} {
		if !lightQuestion(text, 0) {
			t.Errorf("%q should be light", text)
		}
	}
	for _, text := range []string{"重启 web02 的 nginx", "为什么 web02 很慢", "继续", "好的", "delete the old backups", "web02 磁盘用了多少\n顺便看下内存"} {
		if lightQuestion(text, 0) {
			t.Errorf("%q should stay on the conversation model", text)
		}
	}
	if lightQuestion("web02 磁盘用了多少", 1) {
		t.Error("a question with a screenshot should stay")
	}
}
