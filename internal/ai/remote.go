package ai

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

const (
	maxOutput       = 30 * 1024
	maxFile         = 256 * 1024
	defaultTimeout  = 2 * time.Minute
	longestTimeout  = 10 * time.Minute
	sudoCheckWithin = 15 * time.Second
)

// Target is the open SSH session an assistant works on.
type Target interface {
	Run(ctx context.Context, script string) (output string, exit int, err error)
	ReadFile(p string) (string, error)
	// Stat reports whether a path is a folder, and whether it is a file with
	// anything in it. A path that does not exist is neither.
	Stat(p string) (dir, full bool, err error)
	// Resolve follows links, so that what is checked is what gets touched.
	Resolve(p string) (string, error)
	// WriteFile replaces a file, first copying an existing one aside, and
	// returns where the copy went.
	WriteFile(p, content string) (backup string, err error)
}

type sshTarget struct {
	client func() *ssh.Client
	files  func() (*sftp.Client, error)
}

// SSHTarget works over an existing session, apart from the user's terminal.
func SSHTarget(client func() *ssh.Client, files func() (*sftp.Client, error)) Target {
	return sshTarget{client, files}
}

// capped keeps the start and the end of long output.
type capped struct {
	mu         sync.Mutex
	head, tail []byte
	dropped    int
}

func (c *capped) Write(p []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	n := len(p)
	if room := maxOutput/2 - len(c.head); room > 0 {
		k := min(room, len(p))
		c.head, p = append(c.head, p[:k]...), p[k:]
	}
	c.tail = append(c.tail, p...)
	if over := len(c.tail) - maxOutput/2; over > 0 {
		c.dropped += over
		c.tail = c.tail[over:]
	}
	return n, nil
}

func (c *capped) String() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	s := string(c.head)
	if c.dropped > 0 {
		s += fmt.Sprintf("\n[... %d bytes left out ...]\n", c.dropped)
	}
	return strings.ToValidUTF8(s+string(c.tail), "�")
}

// Run hands the script to sh on its input, so the user's login shell never
// parses it and it does not show in the server's process list.
func (t sshTarget) Run(ctx context.Context, script string) (string, int, error) {
	client := t.client()
	if client == nil {
		return "", -1, errors.New("the SSH session has ended")
	}
	sess, err := client.NewSession()
	if err != nil {
		return "", -1, err
	}
	defer sess.Close()
	var out capped
	sess.Stdout, sess.Stderr = &out, &out
	sess.Stdin = strings.NewReader(script)
	if err := sess.Start("sh -s"); err != nil {
		return "", -1, err
	}
	done := make(chan error, 1)
	go func() { done <- sess.Wait() }()
	select {
	case err = <-done:
	case <-ctx.Done():
		_ = sess.Signal(ssh.SIGKILL)
		_ = sess.Close()
		return out.String(), -1, ctx.Err()
	}
	var exit *ssh.ExitError
	switch {
	case err == nil:
		return out.String(), 0, nil
	case errors.As(err, &exit):
		return out.String(), exit.ExitStatus(), nil
	}
	return out.String(), -1, err
}

func (t sshTarget) ReadFile(p string) (string, error) {
	c, err := t.files()
	if err != nil {
		return "", err
	}
	f, err := c.Open(p)
	if err != nil {
		return "", err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, maxFile+1))
	if err != nil {
		return "", err
	}
	if len(b) > maxFile {
		return "", fmt.Errorf("file is larger than %d KB; read part of it with a command", maxFile/1024)
	}
	if !utf8.Valid(b) {
		return "", errors.New("not a text file")
	}
	return string(b), nil
}

// Stat takes a relative path from the home folder, where commands start.
func (t sshTarget) Stat(p string) (bool, bool, error) {
	c, err := t.files()
	if err != nil {
		return false, false, err
	}
	if rest, ok := strings.CutPrefix(p, "~/"); ok {
		p = rest
	}
	info, err := c.Stat(p)
	if errors.Is(err, os.ErrNotExist) {
		return false, false, nil
	}
	if err != nil {
		return false, false, err
	}
	return info.IsDir(), info.Mode().IsRegular() && info.Size() > 0, nil
}

func (t sshTarget) Resolve(p string) (string, error) {
	c, err := t.files()
	if err != nil {
		return "", err
	}
	for range 16 {
		info, err := c.Lstat(p)
		if errors.Is(err, os.ErrNotExist) || err == nil && info.Mode()&os.ModeSymlink == 0 {
			if dir, err := c.RealPath(path.Dir(p)); err == nil {
				return path.Join(dir, path.Base(p)), nil
			}
			return p, nil
		}
		if err != nil {
			return "", err
		}
		to, err := c.ReadLink(p)
		if err != nil {
			return "", err
		}
		if !path.IsAbs(to) {
			to = path.Join(path.Dir(p), to)
		}
		p = path.Clean(to)
	}
	return "", errors.New("too many links")
}

func (t sshTarget) WriteFile(p, content string) (string, error) {
	c, err := t.files()
	if err != nil {
		return "", err
	}
	mode := os.FileMode(0)
	backup := ""
	if info, err := c.Stat(p); err == nil {
		if !info.Mode().IsRegular() {
			return "", errors.New("not a regular file")
		}
		mode = info.Mode().Perm()
		backup = fmt.Sprintf("%s.vantage-%s.bak", p, time.Now().Format("20060102-150405"))
		if err := copyRemote(c, p, backup, mode); err != nil {
			return "", fmt.Errorf("could not back the file up, so it was not changed: %w", err)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	f, err := c.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_TRUNC)
	if err != nil {
		return backup, err
	}
	if _, err := f.Write([]byte(content)); err != nil {
		_ = f.Close()
		return backup, err
	}
	return backup, f.Close()
}

func copyRemote(c *sftp.Client, from, to string, mode os.FileMode) error {
	src, err := c.Open(from)
	if err != nil {
		return err
	}
	defer src.Close()
	// The copy is restricted before it has any contents.
	dst, err := c.OpenFile(to, os.O_WRONLY|os.O_CREATE|os.O_EXCL)
	if err != nil {
		return err
	}
	if err := c.Chmod(to, mode); err != nil {
		_ = dst.Close()
		return err
	}
	if _, err := io.Copy(dst, src); err != nil {
		_ = dst.Close()
		return err
	}
	return dst.Close()
}

// cleanPath accepts only a full path, so approval shows exactly what is touched.
func cleanPath(p string) (string, error) {
	if !path.IsAbs(p) || strings.ContainsAny(p, "\x00\n") {
		return "", errors.New("path must be absolute")
	}
	return path.Clean(p), nil
}

const sudoRefused = "vantage: sudo did not accept the password"

// sudoScript signs in to sudo before the command runs, so the command's own
// sudo calls need no password. The password is never held in a variable or fed
// to anything the command starts, so the command cannot read it. The sign-in is
// dropped again as the script ends.
func sudoScript(command, password string) string {
	quoted := "'" + strings.ReplaceAll(password, "'", `'\''`) + "'"
	return "printf '%s\\n' " + quoted + " | command sudo -S -p '' -v || { echo '" + sudoRefused + "'; exit 1; }\n" +
		"trap 'command sudo -k' EXIT\n" +
		wrapScript(command)
}

// wrapScript stops a command from reading the rest of the script.
func wrapScript(command string) string {
	return "{\n" + command + "\n} </dev/null\n"
}
