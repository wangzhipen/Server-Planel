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
	body := "F=" + shellQuote(file) + "; L=" + shellQuote(log) + "\n" +
		locate + "\n" +
		"( " + PreRestoreSnapshot(dump, file, database) + ") || { echo '__EXIT__ 1'; rm -f \"$F\" \"$0\"; exit 0; }\n" +
		"(set -o pipefail) 2>/dev/null && set -o pipefail\n" +
		feed + " | " + run + " >/dev/null\n" +
		"RC=$?\n" +
		// The client names the line it stopped at (MySQL "at line N",
		// psql "<stdin>:N:"); show the start of that line.
		"if [ $RC -ne 0 ]; then N=$(grep -oE '(at line |<stdin>:)[0-9]+' \"$L\" | head -n 1 | grep -oE '[0-9]+$'); " +
		"[ -n \"$N\" ] && { echo \"__LINE__ $N\"; " + feed + " 2>/dev/null | sed -n \"${N}{p;q;}\" | cut -c1-300 | sed 's/^/__SQL__ /'; }; fi\n" +
		"echo \"__EXIT__ $RC\"\nrm -f \"$F\" \"$0\"\n"
	return "F=" + shellQuote(file) + "; L=" + shellQuote(log) + "; W=" + shellQuote(worker) + "\n" +
		"[ -s \"$F\" ] || { echo '__FAILED__ 上传的文件不存在或是空的'; exit 0; }\n" +
		"[ -e \"$L\" ] && { echo '__FAILED__ 这个文件已经在导入'; exit 0; }\n" +
		importSpaceCheck(engine, feed) +
		"cat > \"$W\" <<'SP_IMPORT_EOF'\n" + body + "SP_IMPORT_EOF\n" +
		"umask 077; : > \"$L\"\n" +
		"B=$(command -v bash || echo sh); S=$(command -v setsid || true)\n" +
		"$S nohup \"$B\" \"$W\" >>\"$L\" 2>&1 </dev/null &\n" +
		"echo __STARTED__\n", nil
}

// importSpaceCheck refuses an import the disk cannot hold: the SQL (a
// compressed file's unpacked size) twice over, for the data it becomes and
// the snapshot taken first, against the free space where the database keeps
// its data. Prints __FAILED__ with the numbers.
func importSpaceCheck(engine, feed string) string {
	dirs := "/var/lib/mysql /var/lib/mariadb"
	if NormalizeEngine(engine) == "postgresql" {
		dirs = "/var/lib/postgresql /var/lib/pgsql"
	}
	size := "Z=$(wc -c < \"$F\")"
	if strings.HasPrefix(feed, "gzip") {
		// gzip -l gives the size mod 4 GiB; never count less than five
		// times the compressed file.
		size = "Z=$(wc -c < \"$F\"); U=$(gzip -l \"$F\" 2>/dev/null | awk 'NR==2{print $2}'); if [ -n \"$U\" ] && [ \"$U\" -gt $((Z * 5)) ]; then Z=$U; else Z=$((Z * 5)); fi"
	}
	return size + "\n" +
		"D=/var/lib; for d in " + dirs + "; do [ -d \"$d\" ] && { D=$d; break; }; done\n" +
		"FREE=$(df -Pk \"$D\" 2>/dev/null | awk 'NR==2{print $4}'); NEED=$((Z * 2 / 1024))\n" +
		"if [ -n \"$FREE\" ] && [ \"$FREE\" -lt \"$NEED\" ]; then echo \"__FAILED__ 磁盘空间不够：导入大约需要 $((NEED / 1024)) MB（SQL 的两倍：数据本身和导入前的快照），$D 所在磁盘只剩 $((FREE / 1024)) MB / Not enough disk space: about $((NEED / 1024)) MB needed, $((FREE / 1024)) MB free\"; exit 0; fi\n"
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
	return "failed", importFailure(lines[:len(lines)-1])
}

// importFailure is the database's message followed by where it stopped:
// the line number and the start of that line.
func importFailure(lines []string) string {
	var message []string
	line, statement := "", ""
	for _, raw := range lines {
		text := strings.TrimSpace(raw)
		switch {
		case strings.HasPrefix(text, "__LINE__ "):
			line = strings.TrimSpace(strings.TrimPrefix(text, "__LINE__ "))
		case strings.HasPrefix(text, "__SQL__"):
			statement = strings.TrimSpace(strings.TrimPrefix(text, "__SQL__"))
		default:
			message = append(message, raw)
		}
	}
	detail := strings.TrimSpace(strings.Join(message, "\n"))
	if line != "" {
		detail += "\n出错位置 / Stopped at: 第 " + line + " 行 / line " + line
		if statement != "" {
			detail += "\n" + statement
		}
	}
	return strings.TrimSpace(detail)
}
