// Package sitemove moves a panel website to another host: its files, nginx
// configuration and extras, certificate and, when named, its MySQL/MariaDB
// database with the accounts that use it. The source packs one archive, the
// Agents copy it host to host, and the target unpacks it, checks nginx and
// rolls everything back if anything fails. The source site stays as it is
// unless the operator asks to switch it off afterwards.
package sitemove

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/shellquote"
)

var ErrInvalid = errors.New("invalid site move")

// Problem is an input the operator can correct.
type Problem struct{ Text string }

func (p Problem) Error() string { return p.Text }
func (p Problem) Unwrap() error { return ErrInvalid }

// Request says what moves where.
type Request struct {
	SourceHost string `json:"sourceHost"`
	TargetHost string `json:"targetHost"`
	Domain     string `json:"domain"`
	// Database is the MySQL/MariaDB database of the site, if any.
	Database string `json:"database,omitempty"`
	// DisableSource switches the source site off once the target serves it.
	DisableSource bool `json:"disableSource"`
	// UserID is who moves it: the copy runs as them.
	UserID string `json:"-"`
}

// Step is one stage of a move, for the progress list.
type Step struct {
	Name   string `json:"name"` // pack | copy | unpack | certificate | source | cleanup
	State  string `json:"state"`
	Detail string `json:"detail,omitempty"`
}

// Job is a move in progress or finished.
type Job struct {
	ID       string    `json:"id"`
	Request  Request   `json:"request"`
	State    string    `json:"state"` // running | done | failed
	Error    string    `json:"error,omitempty"`
	Steps    []Step    `json:"steps"`
	Warnings []string  `json:"warnings,omitempty"`
	Started  time.Time `json:"started"`
	Finished time.Time `json:"finished,omitzero"`
}

// Service runs moves. Exec runs a script as root and returns its output;
// Copy moves a file between two hosts and waits for it; Adopt records the
// moved certificate for the target.
type Service struct {
	Exec  func(ctx context.Context, hostID, script string, timeout time.Duration) (string, error)
	Copy  func(ctx context.Context, userID, sourceHost, sourcePath, targetHost, targetPath string, size int64, checksum string) error
	Adopt func(ctx context.Context, sourceHost, targetHost, domain string) error

	mu   sync.Mutex
	jobs map[string]*Job
}

var (
	domainPattern   = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]*[a-z0-9])?(\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)+$`)
	databasePattern = regexp.MustCompile(`^[A-Za-z0-9_]{1,64}$`)
	archivePattern  = regexp.MustCompile(`^/var/tmp/sp-move-[a-z0-9-]+-[0-9]+\.tar$`)
	sumPattern      = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

// Slug is the file name of a site's configuration (as the website module
// writes it).
func Slug(domain string) string { return strings.ReplaceAll(domain, ".", "-") }

func normalize(r Request) (Request, error) {
	r.Domain = strings.ToLower(strings.TrimSpace(r.Domain))
	r.Database = strings.TrimSpace(r.Database)
	if !domainPattern.MatchString(r.Domain) || len(r.Domain) > 253 {
		return r, Problem{"网站域名不正确"}
	}
	if r.SourceHost == "" || r.TargetHost == "" {
		return r, Problem{"请选择源主机和目标主机"}
	}
	if r.SourceHost == r.TargetHost {
		return r, Problem{"目标主机不能是网站现在所在的主机"}
	}
	if r.Database != "" && (!databasePattern.MatchString(r.Database) || r.Database == "mysql" || r.Database == "sys" || strings.HasSuffix(r.Database, "_schema")) {
		return r, Problem{"数据库名不正确"}
	}
	return r, nil
}

// Start begins a move and returns at once; Job reports how it goes.
func (s *Service) Start(r Request) (Job, error) {
	if s == nil || s.Exec == nil || s.Copy == nil {
		return Job{}, errors.New("site moves are unavailable")
	}
	r, err := normalize(r)
	if err != nil {
		return Job{}, err
	}
	s.mu.Lock()
	if s.jobs == nil {
		s.jobs = map[string]*Job{}
	}
	for _, job := range s.jobs {
		if job.State == "running" && job.Request.Domain == r.Domain {
			s.mu.Unlock()
			return Job{}, Problem{"这个网站正在迁移"}
		}
	}
	raw := make([]byte, 8)
	_, _ = rand.Read(raw)
	job := &Job{ID: hex.EncodeToString(raw), Request: r, State: "running", Started: time.Now().UTC()}
	for _, name := range []string{"pack", "copy", "unpack", "certificate", "source", "cleanup"} {
		if name == "source" && !r.DisableSource {
			continue
		}
		job.Steps = append(job.Steps, Step{Name: name, State: "waiting"})
	}
	s.jobs[job.ID] = job
	// Finished moves are kept for a day.
	for id, old := range s.jobs {
		if !old.Finished.IsZero() && time.Since(old.Finished) > 24*time.Hour {
			delete(s.jobs, id)
		}
	}
	copied := *job
	s.mu.Unlock()
	go s.run(job)
	return copied, nil
}

// Get returns a copy of a job.
func (s *Service) Get(id string) (Job, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	job, ok := s.jobs[id]
	if !ok {
		return Job{}, false
	}
	copied := *job
	copied.Steps = append([]Step(nil), job.Steps...)
	copied.Warnings = append([]string(nil), job.Warnings...)
	return copied, true
}

func (s *Service) step(job *Job, name, state, detail string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for index := range job.Steps {
		if job.Steps[index].Name == name {
			job.Steps[index].State, job.Steps[index].Detail = state, detail
		}
	}
}

func (s *Service) finish(job *Job, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	job.Finished, job.State = time.Now().UTC(), "done"
	if err != nil {
		job.State, job.Error = "failed", err.Error()
	}
}

func (s *Service) warn(job *Job, text string) {
	s.mu.Lock()
	job.Warnings = append(job.Warnings, text)
	s.mu.Unlock()
}

func (s *Service) run(job *Job) {
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Hour)
	defer cancel()
	r := job.Request
	archive := ""
	cleanup := func() {
		if archive == "" {
			return
		}
		s.step(job, "cleanup", "running", "")
		quiet, stop := context.WithTimeout(context.Background(), 2*time.Minute)
		defer stop()
		_, errSource := s.Exec(quiet, r.SourceHost, "rm -f -- "+shellquote.Quote(archive), time.Minute)
		_, errTarget := s.Exec(quiet, r.TargetHost, "rm -f -- "+shellquote.Quote(archive), time.Minute)
		if errSource != nil || errTarget != nil {
			s.step(job, "cleanup", "failed", archive)
			return
		}
		s.step(job, "cleanup", "done", "")
	}
	fail := func(name string, err error) {
		s.step(job, name, "failed", err.Error())
		cleanup()
		s.finish(job, err)
	}

	s.step(job, "pack", "running", "")
	output, err := s.Exec(ctx, r.SourceHost, PackScript(r), 2*time.Hour)
	if err == nil {
		err = failure(output)
	}
	var size int64
	var sum string
	if err == nil {
		archive, size, sum, err = parsePack(output)
	}
	if err != nil {
		fail("pack", err)
		return
	}
	s.step(job, "pack", "done", fmt.Sprintf("%d", size))
	for _, line := range strings.Split(output, "\n") {
		if text, ok := strings.CutPrefix(strings.TrimSpace(line), "__WARN__ "); ok {
			s.warn(job, text)
		}
	}

	s.step(job, "copy", "running", "")
	if err = s.Copy(ctx, r.UserID, r.SourceHost, archive, r.TargetHost, archive, size, sum); err != nil {
		fail("copy", fmt.Errorf("复制到目标主机失败：%w", err))
		return
	}
	s.step(job, "copy", "done", "")

	s.step(job, "unpack", "running", "")
	output, err = s.Exec(ctx, r.TargetHost, UnpackScript(r, archive, sum), 2*time.Hour)
	if err == nil {
		err = failure(output)
	}
	if err == nil && !strings.Contains(output, "__DONE__") {
		err = errors.New("目标主机没有确认网站已就绪")
	}
	if err != nil {
		fail("unpack", err)
		return
	}
	for _, line := range strings.Split(output, "\n") {
		if text, ok := strings.CutPrefix(strings.TrimSpace(line), "__WARN__ "); ok {
			s.warn(job, text)
		}
	}
	s.step(job, "unpack", "done", "")

	s.step(job, "certificate", "running", "")
	if !strings.Contains(output, "__SSL__") || s.Adopt == nil {
		s.step(job, "certificate", "skipped", "")
	} else if err = s.Adopt(ctx, r.SourceHost, r.TargetHost, r.Domain); err != nil {
		s.step(job, "certificate", "failed", err.Error())
		s.warn(job, "证书文件已复制，但没能在面板里登记："+err.Error())
	} else {
		s.step(job, "certificate", "done", "")
	}

	if r.DisableSource {
		s.step(job, "source", "running", "")
		if output, err = s.Exec(ctx, r.SourceHost, DisableScript(r.Domain), 2*time.Minute); err == nil {
			err = failure(output)
		}
		if err != nil {
			s.step(job, "source", "failed", err.Error())
			s.warn(job, "源网站没能停用："+err.Error())
		} else {
			s.step(job, "source", "done", "")
		}
	}
	cleanup()
	s.finish(job, nil)
}

// failure turns a script's "__FAILED__ reason" into an error.
func failure(output string) error {
	index := strings.Index(output, "__FAILED__")
	if index < 0 {
		return nil
	}
	reason := strings.TrimSpace(strings.SplitN(output[index+len("__FAILED__"):], "\n", 2)[0])
	if reason == "" {
		reason = "失败"
	}
	return errors.New(reason)
}

func parsePack(output string) (string, int64, string, error) {
	for _, line := range strings.Split(output, "\n") {
		fields := strings.Fields(line)
		if len(fields) == 4 && fields[0] == "__PACK__" && archivePattern.MatchString(fields[1]) && sumPattern.MatchString(fields[3]) {
			size, err := strconv.ParseInt(fields[2], 10, 64)
			if err == nil && size > 0 {
				return fields[1], size, fields[3], nil
			}
		}
	}
	return "", 0, "", errors.New("源主机没有返回打包结果")
}
