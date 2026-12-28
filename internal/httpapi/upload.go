package httpapi

import (
	"errors"
	"io"
	"net/http"
	"os"
	"path"
	"strings"

	"github.com/jdbnet/vantage/internal/explorer"
)

func (s *Server) handleLocalUpload(w http.ResponseWriter, r *http.Request) {
	s.receiveUpload(w, r, fileEnd{System: "local"})
}

func (s *Server) handleRemoteUpload(w http.ResponseWriter, r *http.Request) {
	s.receiveUpload(w, r, fileEnd{System: "remote", ConnID: r.PathValue("id")})
}

// receiveUpload streams a file from the sender's computer into a folder on this
// node or a remote. The "path" field names the folder and must come first.
func (s *Server) receiveUpload(w http.ResponseWriter, r *http.Request, dest fileEnd) {
	mr, err := r.MultipartReader()
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	var haveDir bool
	for {
		part, err := mr.NextPart()
		if errors.Is(err, io.EOF) {
			writeErr(w, 400, "file required")
			return
		}
		if err != nil {
			writeErr(w, 400, err.Error())
			return
		}
		switch part.FormName() {
		case "path":
			b, err := io.ReadAll(io.LimitReader(part, 64<<10))
			if err != nil {
				writeErr(w, 400, err.Error())
				return
			}
			dest.Path, haveDir = string(b), true
		case "file":
			name := path.Base(part.FileName())
			if !haveDir || strings.TrimSpace(dest.Path) == "" {
				writeErr(w, 400, "path required before the file")
				return
			}
			if name == "." || name == ".." || name == "/" {
				writeErr(w, 400, "file name required")
				return
			}
			if err := checkEnd(&dest); err != nil {
				writeErr(w, 400, err.Error())
				return
			}
			s.writeUpload(w, dest, joinEnd(dest, name), part)
			return
		}
	}
}

// writeUpload writes src to target. A file it created is removed again if the
// copy fails part way.
func (s *Server) writeUpload(w http.ResponseWriter, dest fileEnd, target string, src io.Reader) {
	fs, release, statErr, err := s.openForUpload(dest, target)
	if err != nil {
		s.writeRemoteErr(w, err)
		return
	}
	defer release()
	if err := fs.WriteFile(target, src, 0); err != nil {
		if os.IsNotExist(statErr) {
			_ = fs.Delete(target)
		}
		s.writeRemoteErr(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}

// openForUpload checks the connection before any of the body is read, because a
// stream cannot be replayed: a stale pooled remote is redialled here. statErr
// says whether the target was already there.
func (s *Server) openForUpload(dest fileEnd, target string) (fs explorer.Explorer, release func(), statErr, err error) {
	for attempt := 0; ; attempt++ {
		fs, release, err = s.openFS(dest, true)
		if err != nil {
			return nil, nil, nil, err
		}
		_, statErr = fs.Stat(target)
		stale := statErr != nil && !os.IsNotExist(statErr)
		if !stale || attempt > 0 || dest.System != "remote" || s.remotes == nil {
			return fs, release, statErr, nil
		}
		s.remotes.drop(dest.ConnID)
		release()
	}
}
