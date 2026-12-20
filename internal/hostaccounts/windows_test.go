package hostaccounts

import "testing"

func TestParseWindowsAccounts(t *testing.T) {
	raw := "__WIN_ACCOUNTS_JSON__\n" + `{"users":[{"name":"Administrator","description":"Built-in admin","enabled":true,"sid":"S-1-5-21-1-500"},{"name":"ops","description":"Ops user","enabled":true,"sid":"S-1-5-21-1-1001"},{"name":"disabled_user","description":"","enabled":false,"sid":"S-1-5-21-1-1002"}],"groups":[{"name":"Administrators","members":["PC\\Administrator","PC\\ops"]},{"name":"Remote Desktop Users","members":["PC\\ops"]},{"name":"DevTeam","members":[]}]}`
	acc, err := parseWindowsAccounts(raw)
	if err != nil {
		t.Fatalf("parseWindowsAccounts: %v", err)
	}
	if acc.SudoGroup != "Administrators" || !acc.SudoReady {
		t.Fatalf("sudo metadata = %+v", acc)
	}
	if len(acc.Users) != 3 {
		t.Fatalf("users count = %d", len(acc.Users))
	}
	if !acc.Users[0].System || acc.Users[0].Sudo != SudoRoot {
		t.Fatalf("Administrator = %+v", acc.Users[0])
	}
	if acc.Users[1].System || acc.Users[1].Sudo != SudoGroup || acc.Users[1].Locked {
		t.Fatalf("ops = %+v", acc.Users[1])
	}
	if !acc.Users[2].Locked || acc.Users[2].Sudo != SudoNone {
		t.Fatalf("disabled_user = %+v", acc.Users[2])
	}
	if len(acc.Groups) != 3 || !acc.Groups[0].System || acc.Groups[2].System {
		t.Fatalf("groups = %+v", acc.Groups)
	}
}
