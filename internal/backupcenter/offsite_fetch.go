package backupcenter

import (
	"context"
	"os"
)

// Encrypted copies decrypt directly into one temporary plaintext file. Bound
// its actual output, rather than trusting the remote object's reported size.
type offsiteFetchWriter struct {
	ctx            context.Context
	file           *os.File
	dir            string
	free           func(string) (int64, bool)
	limit, written int64
}

func (w *offsiteFetchWriter) Write(p []byte) (int, error) {
	if err := w.ctx.Err(); err != nil {
		return 0, err
	}
	if int64(len(p)) > w.limit-w.written {
		return 0, ErrChecksum
	}
	if available, known := w.free(w.dir); !known || available < backupReserve || int64(len(p)) > available-backupReserve {
		return 0, errBackupDiskFull
	}
	n, err := w.file.Write(p)
	w.written += int64(n)
	return n, err
}
