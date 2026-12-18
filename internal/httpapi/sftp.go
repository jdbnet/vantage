package httpapi

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path"
	"strings"

	"github.com/pkg/sftp"
)

func (s *Server) sftpClient(w http.ResponseWriter, r *http.Request) (*sftp.Client, bool) {
	sess := s.d.Conns.Get(r.PathValue("cid"))
	if sess == nil {
		writeErr(w, 404, "unknown connection")
		return nil, false
	}
	c, err := sess.GetSFTP()
	if err != nil {
		writeErr(w, 500, err.Error())
		return nil, false
	}
	return c, true
}

func (s *Server) resetSFTP(connID string) {
	if s.d.Conns == nil {
		return
	}
	sess := s.d.Conns.Get(connID)
	if sess != nil {
		sess.ResetSFTP()
	}
}

func isSFTPDead(err error) bool {
	return errors.Is(err, io.EOF) || errors.Is(err, sftp.ErrSSHFxConnectionLost)
}

func (s *Server) handleSftpList(w http.ResponseWriter, r *http.Request) {
	c, ok := s.sftpClient(w, r)
	if !ok {
		return
	}
	var body struct {
		Path string `json:"path"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	p, err := sftpListPath(c, body.Path)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	fis, err := c.ReadDir(p)
	if err != nil && isSFTPDead(err) {
		s.resetSFTP(r.PathValue("cid"))
		c, ok = s.sftpClient(w, r)
		if !ok {
			return
		}
		fis, err = c.ReadDir(p)
	}
	if err != nil && strings.TrimSpace(body.Path) == "" && p != "/" {
		p = "/"
		fis, err = c.ReadDir(p)
	}
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	entries := make([]map[string]any, 0, len(fis))
	for _, fi := range fis {
		mode := uint32(fi.Mode())
		if st, ok := fi.Sys().(*sftp.FileStat); ok {
			mode = st.Mode
		}
		entries = append(entries, map[string]any{
			"filename": fi.Name(),
			"st_mode":  mode,
			"st_size":  fi.Size(),
			"st_mtime": fi.ModTime().Unix(),
		})
	}
	writeJSON(w, 200, map[string]any{"path": p, "entries": entries})
}

func (s *Server) handleSftpMkdir(w http.ResponseWriter, r *http.Request) {
	c, ok := s.sftpClient(w, r)
	if !ok {
		return
	}
	var body struct {
		Path string `json:"path"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	p, err := sanitizePath(body.Path)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	if err := c.Mkdir(p); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}

func (s *Server) handleSftpRemove(w http.ResponseWriter, r *http.Request) {
	c, ok := s.sftpClient(w, r)
	if !ok {
		return
	}
	var body struct {
		Path      string `json:"path"`
		Recursive bool   `json:"recursive"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	p, err := sanitizePath(body.Path)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	var rmErr error
	if body.Recursive {
		rmErr = removeSFTPTree(c, p)
	} else {
		fi, err := c.Lstat(p)
		if err != nil {
			writeErr(w, 400, err.Error())
			return
		}
		if fi.IsDir() {
			rmErr = c.RemoveDirectory(p)
		} else {
			rmErr = c.Remove(p)
		}
	}
	if rmErr != nil {
		writeErr(w, 400, rmErr.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}

func (s *Server) handleSftpRename(w http.ResponseWriter, r *http.Request) {
	c, ok := s.sftpClient(w, r)
	if !ok {
		return
	}
	var body struct {
		OldPath string `json:"old_path"`
		NewPath string `json:"new_path"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	oldP, err := sanitizePath(body.OldPath)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	newP, err := sanitizePath(body.NewPath)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	if err := c.Rename(oldP, newP); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}

// handleSftpUpload streams the file into SFTP as it arrives, so the sender's
// upload progress follows the remote write. A "path" field sent after the file
// is still honoured, by spooling the file first.
func (s *Server) handleSftpUpload(w http.ResponseWriter, r *http.Request) {
	c, ok := s.sftpClient(w, r)
	if !ok {
		return
	}
	receiveSFTPUpload(w, r, c)
}

func receiveSFTPUpload(w http.ResponseWriter, r *http.Request, c *sftp.Client) {
	mr, err := r.MultipartReader()
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	var dir, name string
	var haveDir bool
	var spool *os.File
	defer func() {
		if spool != nil {
			_ = spool.Close()
			_ = os.Remove(spool.Name())
		}
	}()
	for {
		part, err := mr.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			writeErr(w, 400, err.Error())
			return
		}
		switch {
		case part.FormName() == "path":
			b, err := io.ReadAll(io.LimitReader(part, 64<<10))
			if err != nil {
				writeErr(w, 400, err.Error())
				return
			}
			dir, haveDir = string(b), true
		case part.FormName() == "file" && part.FileName() != "" && name == "":
			name = part.FileName()
			if haveDir {
				writeSFTPFile(w, c, dir, name, part)
				return
			}
			if spool, err = os.CreateTemp("", "vantage-upload-*"); err != nil {
				writeErr(w, 500, err.Error())
				return
			}
			if _, err := io.Copy(spool, part); err != nil {
				writeErr(w, 500, err.Error())
				return
			}
		}
	}
	if spool == nil {
		writeErr(w, 400, "file required")
		return
	}
	if _, err := spool.Seek(0, io.SeekStart); err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	writeSFTPFile(w, c, dir, name, spool)
}

// writeSFTPFile writes src to dir/name. A file it created is removed again if
// the copy fails part way.
func writeSFTPFile(w http.ResponseWriter, c *sftp.Client, dir, name string, src io.Reader) {
	pdir, err := sanitizePath(dir)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	dest := path.Join(pdir, path.Base(name))
	_, statErr := c.Lstat(dest)
	dst, err := c.Create(dest)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	_, err = io.Copy(dst, src)
	if closeErr := dst.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		if errors.Is(statErr, os.ErrNotExist) {
			_ = c.Remove(dest)
		}
		writeErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}

func (s *Server) handleSftpDownload(w http.ResponseWriter, r *http.Request) {
	c, ok := s.sftpClient(w, r)
	if !ok {
		return
	}
	p, err := sanitizePath(r.URL.Query().Get("path"))
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	f, err := c.Open(p)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	defer f.Close()
	w.Header().Set("Content-Disposition", "attachment; filename=\""+path.Base(p)+"\"")
	w.Header().Set("Content-Type", "application/octet-stream")
	_, _ = io.Copy(w, f)
}

func (s *Server) handleSftpStream(w http.ResponseWriter, r *http.Request) {
	c, ok := s.sftpClient(w, r)
	if !ok {
		return
	}
	p, err := sanitizePath(r.URL.Query().Get("path"))
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	f, err := c.Open(p)
	if err != nil && isSFTPDead(err) {
		s.resetSFTP(r.PathValue("cid"))
		c, ok = s.sftpClient(w, r)
		if !ok {
			return
		}
		f, err = c.Open(p)
	}
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	if info.IsDir() {
		writeErr(w, 400, "not a file")
		return
	}
	serveStream(w, r, path.Base(p), info.Size(), f)
}

func removeSFTPTree(c *sftp.Client, p string) error {
	fi, err := c.Lstat(p)
	if err != nil {
		return err
	}
	if !fi.IsDir() {
		return c.Remove(p)
	}
	entries, err := c.ReadDir(p)
	if err != nil {
		return err
	}
	for _, e := range entries {
		if err := removeSFTPTree(c, path.Join(p, e.Name())); err != nil {
			return err
		}
	}
	return c.RemoveDirectory(p)
}

func sftpListPath(c *sftp.Client, requested string) (string, error) {
	if strings.TrimSpace(requested) != "" {
		return sanitizePath(requested)
	}
	wd, err := c.Getwd()
	if err != nil || strings.TrimSpace(wd) == "" {
		return "/", nil
	}
	p, err := sanitizePath(wd)
	if err != nil {
		return "/", nil
	}
	return p, nil
}

func sanitizePath(p string) (string, error) {
	if p == "" {
		p = "/"
	}
	clean := path.Clean(p)
	if clean == ".." || strings.HasPrefix(clean, "../") {
		return "", os.ErrInvalid
	}
	if !strings.HasPrefix(clean, "/") {
		clean = "/" + clean
	}
	return clean, nil
}
