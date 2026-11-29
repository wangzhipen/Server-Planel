package logship

import (
	"strings"
	"testing"
	"time"
	"unicode/utf16"
)

func TestParseSyslogRecognisesAuthEvents(t *testing.T) {
	cases := []struct {
		program, message, kind, actor, origin, target, outcome string
	}{
		{"sshd", "Accepted publickey for deploy from 203.0.113.5 port 52114 ssh2: ED25519 SHA256:abc", KindLoginSuccess, "deploy", "203.0.113.5", "deploy", "success"},
		{"sshd", "Failed password for root from 198.51.100.2 port 40000 ssh2", KindLoginFailure, "root", "198.51.100.2", "root", "failure"},
		{"sshd", "Invalid user admin from 198.51.100.3 port 5555", KindLoginFailure, "admin", "198.51.100.3", "admin", "failure"},
		{"sudo", "   alice : TTY=pts/0 ; PWD=/home/alice ; USER=root ; COMMAND=/usr/bin/systemctl restart nginx", KindPrivilege, "alice", "", "root", "success"},
		{"sudo", "     bob : user NOT in sudoers ; TTY=pts/1 ; PWD=/home/bob ; USER=root ; COMMAND=/bin/bash", KindPrivilege, "bob", "", "root", "failure"},
		{"su", "pam_unix(su-l:session): session opened for user root(uid=0) by alice(uid=1000)", KindPrivilege, "alice", "", "root", "success"},
		{"useradd", "new user: name=backdoor, UID=1002, GID=1002, home=/home/backdoor, shell=/bin/bash, from=/dev/pts/0", KindAccountCreated, "", "", "backdoor", "success"},
		{"userdel", "delete user 'olduser'", KindAccountDeleted, "", "", "olduser", "success"},
		{"usermod", "add 'alice' to group 'sudo'", KindGroupChanged, "", "", "alice", "success"},
		{"passwd", "pam_unix(passwd:chauthtok): password changed for alice", KindAccountChanged, "", "", "alice", "success"},
		{"login", "ROOT LOGIN ON tty1", KindLoginSuccess, "root", "tty1", "root", "success"},
	}
	for _, item := range cases {
		event, ok := ParseSyslog(item.program, item.message)
		if !ok {
			t.Fatalf("%s %q not recognised", item.program, item.message)
		}
		if event.Kind != item.kind || event.Actor != item.actor || event.Origin != item.origin || event.Target != item.target || event.Outcome != item.outcome {
			t.Fatalf("%s %q → %+v", item.program, item.message, event)
		}
	}
	for _, noise := range [][2]string{{"sshd", "Failed password for invalid user admin from 198.51.100.3 port 5555 ssh2"}, {"sshd", "pam_unix(sshd:session): session closed for user deploy"}, {"CRON", "pam_unix(cron:session): session opened for user root"}} {
		if _, ok := ParseSyslog(noise[0], noise[1]); ok {
			t.Fatalf("%q should not be an event", noise[1])
		}
	}
	root, _ := ParseSyslog("sshd", "Accepted password for root from 203.0.113.9 port 1 ssh2")
	if root.Fields["root"] != "true" || root.Fields["method"] != "password" {
		t.Fatalf("root login fields: %+v", root.Fields)
	}
}

func TestSudoCommandsAreRedacted(t *testing.T) {
	event, ok := ParseSyslog("sudo", "alice : TTY=pts/0 ; PWD=/root ; USER=root ; COMMAND=/usr/bin/mysql --password=hunter22")
	if !ok || strings.Contains(event.Fields["command"], "hunter22") {
		t.Fatalf("command not redacted: %+v", event.Fields)
	}
}

func TestParseJournalAndCursorLoss(t *testing.T) {
	output := `{"__CURSOR":"s=1;i=1","__REALTIME_TIMESTAMP":"1763380800000000","SYSLOG_IDENTIFIER":"sshd","MESSAGE":"Accepted password for bob from 203.0.113.7 port 22 ssh2","_PID":"88"}
{"__CURSOR":"s=1;i=2","__REALTIME_TIMESTAMP":"1763380801000000","SYSLOG_IDENTIFIER":"sshd","MESSAGE":[83,101,114,118,101,114,32,108,105,115,116,101,110,105,110,103]}`
	records := ParseJournal(output)
	if len(records) != 2 || !records[0].Wanted || records[1].Wanted || records[1].Cursor != "s=1;i=2" {
		t.Fatalf("records: %+v", records)
	}
	if records[0].Event.Time != "2025-11-17T12:00:00Z" || records[0].Event.Fields["pid"] != "88" {
		t.Fatalf("journal event: %+v", records[0].Event)
	}
	if !CursorLost("Failed to seek to cursor: Invalid argument") || CursorLost("") {
		t.Fatal("cursor loss detection")
	}
	args := strings.Join(JournalArgs("c1", 500), " ")
	if !strings.Contains(args, "--after-cursor=c1") || !strings.Contains(args, "SYSLOG_FACILITY=10") {
		t.Fatalf("args: %s", args)
	}
}

func TestParseSyslogLineFormats(t *testing.T) {
	now := time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)
	program, pid, message, at, ok := ParseSyslogLine("Dec 31 23:59:58 web1 sshd[123]: Accepted publickey for a from 1.2.3.4 port 1 ssh2", now, time.UTC)
	if !ok || program != "sshd" || pid != "123" || !strings.HasPrefix(message, "Accepted") || at.Year() != 2025 {
		t.Fatalf("classic line: %s %s %s %v %v", program, pid, message, at, ok)
	}
	program, _, _, at, ok = ParseSyslogLine("2026-01-01T10:00:00.5+08:00 web1 sudo: alice : TTY=pts/0 ; PWD=/ ; USER=root ; COMMAND=/bin/ls", now, time.UTC)
	if !ok || program != "sudo" || at.Hour() != 2 {
		t.Fatalf("iso line: %s %v %v", program, at, ok)
	}
}

func TestParsePackageLines(t *testing.T) {
	event, stamp, ok := ParsePackageLine("2026-11-17 10:00:01 install nginx:amd64 <none> 1.24.0-2")
	if !ok || event.Target != "nginx:amd64" || event.Fields["action"] != "install" || event.Fields["version"] != "1.24.0-2" || stamp != "2026-11-17 10:00:01" {
		t.Fatalf("dpkg: %+v %s", event, stamp)
	}
	event, _, ok = ParsePackageLine("2026-11-17T10:00:01+0800 SUBDEBUG Erase: telnet-0.17-85.el9.x86_64")
	if !ok || event.Fields["action"] != "remove" || event.Target != "telnet-0.17-85.el9.x86_64" {
		t.Fatalf("dnf: %+v", event)
	}
	if _, _, ok = ParsePackageLine("2026-11-17 10:00:01 status installed nginx:amd64 1.24"); ok {
		t.Fatal("status lines are not changes")
	}
}

func TestWinEventsOfAChineseSystem(t *testing.T) {
	event := func(id, name string) string {
		return `<Event xmlns='http://schemas.microsoft.com/win/2004/08/events/event'><System><EventID Qualifiers='16384'>7045</EventID><TimeCreated SystemTime='2026-11-17T04:00:00Z'/><EventRecordID>` + id + `</EventRecordID><Channel>System</Channel></System><EventData><Data Name='ServiceName'>` + name + `</Data></EventData></Event>` + "\r\n"
	}
	encoded := []byte{0xff, 0xfe}
	for _, unit := range utf16.Encode([]rune(event("1", "后台服务"))) {
		encoded = append(encoded, byte(unit), byte(unit>>8))
	}
	records, err := ParseWinEvents(decodeWinOutput(string(encoded)))
	if err != nil || len(records) != 1 || records[0].Event.Target != "后台服务" {
		t.Fatalf("UTF-16: %+v %v", records, err)
	}
	// The system code page is still read, and one unreadable record is passed.
	output := decodeWinOutput(event("2", "\xba\xf3\xcc\xa8") + event("3", "a&#x1;b") + event("4", "ok") + "<Event xmlns='x'><System>")
	records, err = ParseWinEvents(output)
	if len(records) != 3 || records[1].RecordID != 3 || records[1].Wanted || records[2].Event.Target != "ok" || err == nil {
		t.Fatalf("bad records: %+v %v", records, err)
	}
}

func TestParseWinEvents(t *testing.T) {
	output := `<Event xmlns='http://schemas.microsoft.com/win/2004/08/events/event'><System><Provider Name='Microsoft-Windows-Security-Auditing'/><EventID>4625</EventID><TimeCreated SystemTime='2026-11-17T04:00:00.1234567Z'/><EventRecordID>101</EventRecordID><Channel>Security</Channel></System><EventData><Data Name='TargetUserName'>Administrator</Data><Data Name='TargetDomainName'>WIN1</Data><Data Name='LogonType'>10</Data><Data Name='IpAddress'>198.51.100.9</Data><Data Name='SubStatus'>0xc000006a</Data></EventData></Event>
<Event xmlns='http://schemas.microsoft.com/win/2004/08/events/event'><System><EventID>4624</EventID><TimeCreated SystemTime='2026-11-17T04:00:01Z'/><EventRecordID>102</EventRecordID><Channel>Security</Channel></System><EventData><Data Name='TargetUserName'>WIN1$</Data><Data Name='LogonType'>5</Data></EventData></Event>
<Event xmlns='http://schemas.microsoft.com/win/2004/08/events/event'><System><EventID>1102</EventID><TimeCreated SystemTime='2026-11-17T04:00:02Z'/><EventRecordID>103</EventRecordID><Channel>Security</Channel></System><UserData><LogFileCleared xmlns='http://manifests.microsoft.com/win/2004/08/windows/eventlog'><SubjectUserName>eve</SubjectUserName><SubjectDomainName>WIN1</SubjectDomainName></LogFileCleared></UserData></Event>
<Event xmlns='http://schemas.microsoft.com/win/2004/08/events/event'><System><EventID>4732</EventID><TimeCreated SystemTime='2026-11-17T04:00:03Z'/><EventRecordID>104</EventRecordID><Channel>Security</Channel></System><EventData><Data Name='MemberName'>-</Data><Data Name='MemberSid'>S-1-5-21-1-2-3-1001</Data><Data Name='TargetUserName'>Administrators</Data><Data Name='SubjectUserName'>admin</Data><Data Name='SubjectDomainName'>WIN1</Data></EventData></Event>`
	records, err := ParseWinEvents(output)
	if err != nil || len(records) != 4 {
		t.Fatalf("records %d: %v", len(records), err)
	}
	failed := records[0].Event
	if !records[0].Wanted || failed.Kind != KindLoginFailure || failed.Actor != `WIN1\Administrator` || failed.Origin != "198.51.100.9" || failed.Fields["method"] != "rdp" || failed.Fields["root"] != "true" {
		t.Fatalf("4625: %+v", failed)
	}
	if records[1].Wanted || records[1].RecordID != 102 {
		t.Fatalf("machine logon should be skipped but counted: %+v", records[1])
	}
	cleared := records[2].Event
	if cleared.Kind != KindLogCleared || cleared.Actor != `WIN1\eve` || cleared.Target != "Security" {
		t.Fatalf("1102: %+v", cleared)
	}
	group := records[3].Event
	if group.Kind != KindGroupChanged || group.Target != "S-1-5-21-1-2-3-1001" || group.Fields["group"] != "Administrators" {
		t.Fatalf("4732: %+v", group)
	}
	if query := WinQuery([]int{4624, 4625}, 100); query != "*[System[(EventID=4624 or EventID=4625) and EventRecordID>100]]" {
		t.Fatalf("query: %s", query)
	}
}

func TestParseDockerEvents(t *testing.T) {
	output := `{"Type":"container","Action":"exec_start: sh -c export TOKEN=abcd1234efgh5678 && ls","Actor":{"ID":"0123456789abcdef","Attributes":{"name":"web","image":"nginx"}},"timeNano":1763380800000000000}
{"Type":"container","Action":"die","Actor":{"ID":"0123456789abcdef","Attributes":{"name":"web"}},"timeNano":1763380801000000000}
{"Type":"volume","Action":"destroy","Actor":{"ID":"dbdata","Attributes":{"driver":"local"}},"timeNano":1763380802000000000}
{"Type":"container","Action":"destroy","Actor":{"ID":"0123456789abcdef","Attributes":{"name":"web","com.docker.compose.project":"shop"}},"timeNano":1763380803000000000}`
	records := ParseDockerEvents(output)
	if len(records) != 4 || records[1].Wanted {
		t.Fatalf("records: %+v", records)
	}
	exec := records[0].Event
	if exec.Kind != KindContainerExec || exec.Target != "web" || strings.Contains(exec.Fields["command"], "abcd1234efgh5678") {
		t.Fatalf("exec: %+v", exec)
	}
	if records[2].Event.Kind != KindVolumeRemoved || records[3].Event.Fields["compose"] != "shop" || records[3].Event.Fields["action"] != "destroy" {
		t.Fatalf("volume/destroy: %+v %+v", records[2].Event, records[3].Event)
	}
}
