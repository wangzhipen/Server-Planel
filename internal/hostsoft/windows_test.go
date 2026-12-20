package hostsoft

import "testing"

func TestParseWindowsTreeAndDetail(t *testing.T) {
	treeRaw := "__WIN_TREE_JSON__\n" + `[{"pid":4,"ppid":0,"user":"","cpu":1.2,"memory":0.1,"name":"System","command":"System"},{"pid":512,"ppid":4,"user":"","cpu":5.5,"memory":2.3,"name":"svchost.exe","command":"C:\\Windows\\system32\\svchost.exe -k netsvcs"}]`
	tree := parseWindowsTree(treeRaw)
	if len(tree) != 2 || tree[1].PID != 512 || tree[1].PPID != 4 {
		t.Fatalf("tree = %+v", tree)
	}

	detailRaw := "__WIN_PROC_JSON__\n" + `{"pid":512,"ppid":4,"name":"svchost.exe","state":"Running","user":"NT AUTHORITY\\SYSTEM","threads":18,"rssKb":40960,"command":"svchost.exe -k netsvcs","exe":"C:\\Windows\\system32\\svchost.exe","cwd":"C:\\Windows\\system32","started":"2026-12-19 10:00:00","unit":"W32Time","listening":[{"protocol":"tcp","local":"0.0.0.0:135"}],"connections":[],"children":[]}`
	detail, err := parseWindowsDetail(512, detailRaw)
	if err != nil {
		t.Fatalf("parseWindowsDetail: %v", err)
	}
	if detail.Name != "svchost.exe" || detail.Unit != "W32Time" || len(detail.Listening) != 1 {
		t.Fatalf("detail = %+v", detail)
	}
}

func TestParseWindowsUpdates(t *testing.T) {
	raw := `PM winget
__WINGET_TABLE__
Name               Id              Version  Available Source
------------------------------------------------------------
Git                Git.Git         2.45.0   2.47.1    winget
7-Zip              7zip.7zip       24.06    24.08     winget
2 upgrades available.
__END__`
	updates := parseWindowsUpdates(raw)
	if updates.Manager != "winget" || len(updates.Items) != 2 {
		t.Fatalf("updates = %+v", updates)
	}
	if updates.Items[0].Name != "Git.Git" || updates.Items[0].Current != "2.45.0" || updates.Items[0].Candidate != "2.47.1" {
		t.Fatalf("item[0] = %+v", updates.Items[0])
	}
}
