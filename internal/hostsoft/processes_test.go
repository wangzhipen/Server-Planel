package hostsoft

import "testing"

func TestParseProcessDetail(t *testing.T) {
	output := `__STATUS__
Name:	nginx
State:	S (sleeping)
PPid:	1
Threads:	1
VmRSS:	  5120 kB
__CMD__
nginx: master process /usr/sbin/nginx
__EXE__
/usr/sbin/nginx
__CWD__
/
__START__
Sat Nov  8 10:00:00 2026
__USER__
root
__UNIT__
nginx.service
__ENV__
PATH=/usr/bin
DB_PASSWORD=hunter2
API_KEY=
LANG=C
__LISTEN__
tcp   LISTEN 0      511          0.0.0.0:80        0.0.0.0:*    users:(("nginx",pid=812,fd=6))
tcp   LISTEN 0      511             [::]:443          [::]:*    users:(("nginx",pid=812,fd=7))
__CONN__
0      0      10.0.0.5:80     10.0.0.9:51234 users:(("nginx",pid=812,fd=12))
__FILES__
/dev/null
socket:[1234]
/var/log/nginx/access.log
__FDCOUNT__ 3
__CHILDREN__
  813   812 www-data  0.0  0.3 nginx nginx: worker process
__END__`
	detail := parseDetail(812, output)
	if detail.Name != "nginx" || detail.PPID != 1 || detail.RSSKB != 5120 || detail.Unit != "nginx.service" || detail.Exe != "/usr/sbin/nginx" {
		t.Fatalf("%+v", detail)
	}
	if detail.Env["DB_PASSWORD"] != "••••••" || detail.Env["API_KEY"] != "" || detail.Env["PATH"] != "/usr/bin" {
		t.Fatalf("env %+v", detail.Env)
	}
	if len(detail.Listening) != 2 || detail.Listening[1].Local != "[::]:443" || len(detail.Connected) != 1 || detail.Connected[0].Peer != "10.0.0.9:51234" {
		t.Fatalf("sockets %+v %+v", detail.Listening, detail.Connected)
	}
	if detail.FileCount != 3 || len(detail.Files) != 3 || len(detail.Children) != 1 || detail.Children[0].User != "www-data" || detail.Children[0].Command != "nginx: worker process" {
		t.Fatalf("files %+v children %+v", detail.Files, detail.Children)
	}
}

func TestParseTree(t *testing.T) {
	tree := parseTree("    1     0 root      0.0  0.1 systemd /sbin/init\n  812     1 root      0.0  0.1 nginx nginx: master\nbad line\n")
	if len(tree) != 2 || tree[1].PPID != 1 || tree[1].Command != "nginx: master" {
		t.Fatalf("%+v", tree)
	}
}
