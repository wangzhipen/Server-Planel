package database

import (
	"fmt"
	"regexp"
	"strings"
)

// An import of an uploaded .sql or .sql.gz file runs detached on the host so
// it can take longer than one host command may: ImportScript starts it and
// ImportStatusScript reads its log. The current database is dumped first
// (PreRestoreSnapshot), so a bad file can be undone.

var importFile = regexp.MustCompile(`^/var/tmp/sp-import-([a-f0-9]{16})\.sql(\.gz)?$`)

// ImportID is the id in an upload path the panel accepts, or "".
func ImportID(file string) string {
	if match := importFile.FindStringSubmatch(file); match != nil {
		return match[1]
	}
	return ""
}

// ImportFile is where an id's upload is; gz says whether it is compressed.
func ImportFile(id string, gz bool) string {
	if gz {
		return "/var/tmp/sp-import-" + id + ".sql.gz"
	}
	return "/var/tmp/sp-import-" + id + ".sql"
}

func importClients(engine string, port int, user string) (locate, client, dump string) {
	target := fmt.Sprintf(" --host=127.0.0.1 --port=%d", port)
	switch NormalizeEngine(engine) {
	case "postgresql":
		locate = locateClientShell("DBC", "psql") + "; " + locateClientShell("DBD", "pg_dump") + "; "
		client = `"$DBC" --no-password --no-psqlrc` + target + " --username=" + shellQuote(user) + " --set=ON_ERROR_STOP=1"
		dump = `"$DBD" --no-password` + target + " --username=" + shellQuote(user) + " --format=p"
	case "mariadb":
		locate = locateClientShell("DBC", "mariadb") + "; " + locateClientShell("DBD", "mariadb-dump") + "; "
	default:
		locate = locateClientShell("DBC", "mysql") + "; " + locateClientShell("DBD", "mysqldump") + "; "
	}
	if client == "" {
		client = `"$DBC" --protocol=tcp` + target + " --user=" + shellQuote(user) + " --default-character-set=utf8mb4"
		dump = `"$DBD" --protocol=tcp` + target + " --user=" + shellQuote(user) + " --single-transaction --routines --triggers --events"
	}
	return locate, client, dump
}

// ImportScript starts importing file into database and prints __STARTED__,
// or __FAILED__ and a reason. The password comes from the environment
// (MYSQL_PWD or PGPASSWORD), never the command line.
func ImportScript(engine string, port int, user, database, file string) (string, error) {
	id := ImportID(file)
	if id == "" || !SafeIdentifier(database) || !SafeIdentifier(user) || port < 1 || port > 65535 || NormalizeEngine(engine) == "" {
		return "", ErrInvalid
	}
	locate, client, dump := importClients(engine, port, user)
	run := client + " " + shellQuote(database)
	if NormalizeEngine(engine) == "postgresql" {
		run = client + " --dbname=" + shellQuote(database)
	}
	feed := `cat "$F"`
	if strings.HasSuffix(file, ".gz") {
		feed = `gzip -dc "$F"`
	}
	log := "/var/tmp/sp-import-" + id + ".log"
	worker := "/var/tmp/sp-import-" + id + ".sh"
	body := "F=" + shellQuote(file) + "\n" +
		locate + "\n" +
		"( " + PreRestoreSnapshot(dump, file, database) + ") || { echo '__EXIT__ 1'; rm -f \"$F\" \"$0\"; exit 0; }\n" +
		"(set -o pipefail) 2>/dev/null && set -o pipefail\n" +
		feed + " | " + run + " >/dev/null\n" +
		"echo \"__EXIT__ $?\"\nrm -f \"$F\" \"$0\"\n"
	return "F=" + shellQuote(file) + "; L=" + shellQuote(log) + "; W=" + shellQuote(worker) + "\n" +
		"[ -s \"$F\" ] || { echo '__FAILED__ 上传的文件不存在或是空的'; exit 0; }\n" +
		"[ -e \"$L\" ] && { echo '__FAILED__ 这个文件已经在导入'; exit 0; }\n" +
		"cat > \"$W\" <<'SP_IMPORT_EOF'\n" + body + "SP_IMPORT_EOF\n" +
		"umask 077; : > \"$L\"\n" +
		"B=$(command -v bash || echo sh); S=$(command -v setsid || true)\n" +
		"$S nohup \"$B\" \"$W\" >>\"$L\" 2>&1 </dev/null &\n" +
		"echo __STARTED__\n", nil
}

// ImportStatusScript prints the end of an import's log; a finished import
// ends with "__EXIT__ <code>", and its log is removed once read.
func ImportStatusScript(id string) string {
	log := shellQuote("/var/tmp/sp-import-" + id + ".log")
	return "L=" + log + "; [ -f \"$L\" ] || { echo __GONE__; exit 0; }; O=$(tail -c 4000 \"$L\"); printf '%s\n' \"$O\"; case \"$(printf '%s\n' \"$O\" | tail -n 1)\" in '__EXIT__ '*) rm -f \"$L\";; esac; exit 0"
}

// ImportState reads ImportStatusScript's output: running, done or failed,
// and what the database said.
func ImportState(output string) (state, detail string) {
	output = strings.TrimSpace(output)
	if output == "__GONE__" {
		return "failed", "没有找到这次导入（可能已经结束）"
	}
	lines := strings.Split(output, "\n")
	last := strings.TrimSpace(lines[len(lines)-1])
	detail = strings.TrimSpace(strings.Join(lines[:len(lines)-1], "\n"))
	if !strings.HasPrefix(last, "__EXIT__ ") {
		return "running", output
	}
	if strings.TrimSpace(strings.TrimPrefix(last, "__EXIT__ ")) == "0" {
		return "done", detail
	}
	return "failed", detail
}
