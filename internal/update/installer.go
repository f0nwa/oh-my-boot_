package update

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

const (
	maxStderrCapture = 4096
	maxDetailRunes   = 300
)

// CommandError wraps a failed installer command with the last error line from stderr.
type CommandError struct {
	Err    error
	Detail string
}

func (e *CommandError) Error() string {
	if e.Detail != "" {
		return fmt.Sprintf("%s (%v)", e.Detail, e.Err)
	}
	return e.Err.Error()
}

func (e *CommandError) Unwrap() error { return e.Err }

// ErrorDetail returns a concise single-line failure detail if available.
func ErrorDetail(err error) string {
	if err == nil {
		return ""
	}
	var ce *CommandError
	if errors.As(err, &ce) {
		return ce.Detail
	}
	return ""
}

type tailBuffer struct {
	buf bytes.Buffer
	max int
}

func (b *tailBuffer) Write(p []byte) (int, error) {
	n := len(p)
	if len(p) >= b.max {
		b.buf.Reset()
		b.buf.Write(p[len(p)-b.max:])
		return n, nil
	}
	if b.buf.Len()+len(p) > b.max {
		drop := b.buf.Len() + len(p) - b.max
		b.buf.Next(drop)
	}
	b.buf.Write(p)
	return n, nil
}

func lastErrorLine(raw string) string {
	lines := strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		line := strings.TrimSpace(lines[i])
		if line == "" {
			continue
		}
		line = strings.Join(strings.Fields(line), " ")
		runes := []rune(line)
		if len(runes) > maxDetailRunes {
			line = string(runes[:maxDetailRunes-1]) + "…"
		}
		return line
	}
	return ""
}

type LocalInstaller struct {
	Script        string
	PublicKey     string
	Address       string
	DeploymentDir string
}

func (i LocalInstaller) Check(ctx context.Context, repo string) (Release, error) {
	cmd := exec.CommandContext(ctx, i.Script, "check-update", repo, i.PublicKey, i.Address)
	stderr := &tailBuffer{max: maxStderrCapture}
	cmd.Stderr = io.MultiWriter(os.Stderr, stderr)
	out, err := cmd.Output()
	if err != nil {
		return Release{}, &CommandError{Err: err, Detail: lastErrorLine(stderr.buf.String())}
	}
	fields := strings.Split(strings.TrimSpace(string(out)), "\t")
	if len(fields) != 6 {
		return Release{}, errors.New("unexpected preflight output")
	}
	return Release{
		Current: fields[0], Target: fields[1], Channel: fields[2],
		Commit: fields[3], Services: fields[4], CurrentCommit: fields[5],
	}, nil
}

func (i LocalInstaller) Apply(repo string, release Release, progress func(string)) error {
	cmd := exec.Command(i.Script, "update", repo, i.PublicKey, i.Address)
	cmd.Env = append(os.Environ(),
		"OMB_UPDATE_PROGRESS=1",
		"OMB_UPDATE_EXPECT_CURRENT_VERSION="+release.Current,
		"OMB_UPDATE_EXPECT_CURRENT_COMMIT="+release.CurrentCommit,
	)
	stderr := &tailBuffer{max: maxStderrCapture}
	cmd.Stderr = io.MultiWriter(os.Stderr, stderr)
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	scanner := bufio.NewScanner(out)
	scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	for scanner.Scan() {
		line := scanner.Text()
		if phase, ok := strings.CutPrefix(line, "OMB_UPDATE_PHASE="); ok {
			switch phase {
			case "backup", "apply", "verify", "rollback", "rolled_back":
				progress(phase)
			}
		} else {
			fmt.Fprintln(os.Stdout, line)
		}
	}
	if scanner.Err() != nil {
		_ = out.Close()
	}
	waitErr := errors.Join(scanner.Err(), cmd.Wait())
	if waitErr != nil {
		return &CommandError{Err: waitErr, Detail: lastErrorLine(stderr.buf.String())}
	}
	return nil
}

func (i LocalInstaller) Pending() (bool, error) {
	_, err := os.Stat(filepath.Join(i.DeploymentDir, "PENDING"))
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}

func (i LocalInstaller) Committed(release Release) bool {
	version, versionErr := os.ReadFile(filepath.Join(i.DeploymentDir, "PACKAGE"))
	commit, commitErr := os.ReadFile(filepath.Join(i.DeploymentDir, "COMMIT"))
	return versionErr == nil && commitErr == nil &&
		strings.TrimSpace(string(version)) == release.Target &&
		strings.TrimSpace(string(commit)) == release.Commit
}
