package httpapi

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/jdbnet/vantage/internal/guacx"
	"github.com/jdbnet/vantage/internal/model"
)

// Settings checks try values from the Settings form before they are saved, and
// say what is wrong with them in words the person can act on.

type checkStatus string

const (
	checkPass checkStatus = "pass"
	checkWarn checkStatus = "warn"
	checkFail checkStatus = "fail"
)

type settingsCheck struct {
	ID     string      `json:"id"`
	Label  string      `json:"label"`
	Status checkStatus `json:"status"`
	Detail string      `json:"detail"`
}

type checkReport struct {
	OK     bool            `json:"ok"`
	Checks []settingsCheck `json:"checks"`
}

func (r *checkReport) add(id, label string, status checkStatus, detail string) {
	r.Checks = append(r.Checks, settingsCheck{ID: id, Label: label, Status: status, Detail: detail})
}

func (r *checkReport) write(w http.ResponseWriter) {
	r.OK = true
	for _, c := range r.Checks {
		if c.Status == checkFail {
			r.OK = false
		}
	}
	writeJSON(w, 200, r)
}

// draftSettings is the saved settings with the form's unsaved values on top.
func (s *Server) draftSettings(r *http.Request) (model.Settings, error) {
	st, err := s.d.Store.LoadSettings()
	if err != nil {
		return st, err
	}
	var body struct {
		GuacdAddr      *string `json:"guacd_addr"`
		SharedFilesDir *string `json:"shared_files_dir"`
		GuacdDrivePath *string `json:"guacd_drive_path"`
	}
	if err := readJSON(r, &body); err != nil {
		return st, errors.New("invalid json")
	}
	if body.GuacdAddr != nil {
		st.GuacdAddr = strings.TrimSpace(*body.GuacdAddr)
	}
	if s.d.Mode != "desktop" {
		if body.SharedFilesDir != nil {
			st.SharedFilesDir = strings.TrimSpace(*body.SharedFilesDir)
		}
		if body.GuacdDrivePath != nil {
			st.GuacdDrivePath = strings.TrimSpace(*body.GuacdDrivePath)
		}
	}
	return st, nil
}

func (s *Server) handleTestGuacd(w http.ResponseWriter, r *http.Request) {
	st, err := s.draftSettings(r)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	report := &checkReport{}
	checkGuacd(report, st.GuacdAddr)
	report.write(w)
}

// checkGuacd reports whether guacd answers at addr, and reports true if it can
// be used for RDP.
func checkGuacd(report *checkReport, addr string) bool {
	if addr == "" {
		report.add("guacd", "guacd", checkFail, "Enter the address guacd listens on, such as 127.0.0.1:4822.")
		return false
	}
	info, err := guacx.Probe(addr)
	if err != nil {
		report.add("guacd", "guacd", checkFail, fmt.Sprintf("No guacd at %s: %v.", addr, err))
		return false
	}
	detail := fmt.Sprintf("Answered in %d ms", info.Latency.Round(time.Millisecond).Milliseconds()+1)
	if info.Version != "" {
		detail += ", protocol " + info.Version
	}
	report.add("guacd", "guacd", checkPass, detail+".")
	for _, p := range []struct {
		id, label string
		ok        bool
	}{{"rdp", "RDP support", info.RDP}, {"vnc", "VNC support", info.VNC}} {
		if p.ok {
			report.add(p.id, p.label, checkPass, "Loaded.")
		} else {
			report.add(p.id, p.label, checkWarn, "This guacd has no plug-in for it.")
		}
	}
	return info.RDP
}

func (s *Server) handleTestShared(w http.ResponseWriter, r *http.Request) {
	st, err := s.draftSettings(r)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	report := &checkReport{}
	s.checkShared(report, st)
	report.write(w)
}

func (s *Server) checkShared(report *checkReport, st model.Settings) {
	dir, err := filepath.Abs(s.sharedFilesDir(st))
	if err != nil {
		report.add("folder", "Shared folder", checkFail, err.Error())
		return
	}
	// Only the folder already in use is created. A path still being typed is
	// left alone.
	saved, _ := s.d.Store.LoadSettings()
	if current, err := filepath.Abs(s.sharedFilesDir(saved)); err == nil && current == dir {
		if err := ensureSharedDir(dir); err != nil {
			report.add("folder", "Shared folder", checkFail, fmt.Sprintf("%s cannot be created: %v.", dir, err))
			return
		}
	}
	fi, err := os.Stat(dir)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		report.add("folder", "Shared folder", checkFail, dir+" does not exist. Create it, or save and test again.")
		return
	case err != nil:
		report.add("folder", "Shared folder", checkFail, err.Error()+".")
		return
	case !fi.IsDir():
		report.add("folder", "Shared folder", checkFail, dir+" is a file, not a folder.")
		return
	}
	report.add("folder", "Shared folder", checkPass, dir)

	probe, content := probeName("check"), []byte("vantage\n")
	reply := probeName("reply")
	probePath, replyPath := filepath.Join(dir, probe), filepath.Join(dir, reply)
	if err := os.WriteFile(probePath, content, 0o666); err != nil {
		report.add("write", "Vantage can write", checkFail, fmt.Sprintf("%v. Give the user Vantage runs as (%s) write access.", err, processUser()))
		return
	}
	defer os.Remove(probePath)
	defer os.Remove(replyPath)
	_ = ensureSharedFileMode(probePath)
	report.add("write", "Vantage can write", checkPass, "Running as "+processUser()+".")
	checkReadable(report, dir)

	if !checkGuacd(report, st.GuacdAddr) {
		return
	}
	drivePath := s.rdpDrivePath(st)
	if s.d.Mode == "desktop" && drivePath != dir {
		report.add("drive", "guacd sees the folder", checkWarn,
			"This guacd is remote, so RDP sessions use the folder on vantaged. Test it from vantaged's settings.")
		return
	}
	drive, err := guacx.ProbeDrive(st.GuacdAddr, drivePath, probe, reply, content)
	mount := "Mount the shared folder into the guacd container at the same path."
	if drivePath != dir {
		mount = fmt.Sprintf("Mount the shared folder into the guacd container at %s.", drivePath)
	}
	if err != nil && !drive.Listed {
		report.add("drive", "guacd sees the folder", checkFail, fmt.Sprintf("guacd cannot open %s. %s", drivePath, mount))
		return
	}
	if !drive.SeesProbe {
		report.add("drive", "guacd sees the folder", checkFail,
			fmt.Sprintf("guacd's %s is a different folder from Vantage's. %s", drivePath, mount))
		return
	}
	report.add("drive", "guacd sees the folder", checkPass, drivePath)

	runAs := fmt.Sprintf("Run guacd as the same user as Vantage (--user %s).", processUser())
	switch {
	case drive.WriteError != "":
		report.add("guest-write", "Windows can save files", checkFail, fmt.Sprintf("guacd could not write: %s. %s", drive.WriteError, runAs))
	case err != nil:
		report.add("guest-write", "Windows can save files", checkFail, err.Error()+".")
	default:
		// guacd may still be closing the file it just took.
		got, err := readSettled(replyPath, content)
		switch {
		case errors.Is(err, fs.ErrPermission):
			report.add("guest-write", "Windows can save files", checkFail,
				"guacd saves files that Vantage is not allowed to read. "+runAs)
		case err != nil:
			report.add("guest-write", "Windows can save files", checkFail, err.Error()+".")
		case !bytes.Equal(got, content):
			report.add("guest-write", "Windows can save files", checkFail, "The file guacd saved did not arrive intact.")
		default:
			report.add("guest-write", "Windows can save files", checkPass, "A file saved through guacd can be read here.")
		}
	}
}

func readSettled(path string, want []byte) (got []byte, err error) {
	for range 20 {
		got, err = os.ReadFile(path)
		if errors.Is(err, fs.ErrPermission) || (err == nil && bytes.Equal(got, want)) {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	return got, err
}

// checkReadable warns about files already in the folder that Vantage cannot
// open, which is what an earlier guacd run as another user leaves behind.
func checkReadable(report *checkReport, dir string) {
	var unreadable []string
	seen := 0
	_ = filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		rel, relErr := filepath.Rel(dir, p)
		if relErr != nil || rel == "." {
			return nil
		}
		if ignoredSharedPath(rel) {
			if d != nil && d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if seen++; seen > 2000 {
			return filepath.SkipAll
		}
		if err != nil {
			unreadable = append(unreadable, filepath.ToSlash(rel))
			return nil
		}
		if d.Type().IsRegular() {
			f, openErr := os.Open(p)
			if errors.Is(openErr, fs.ErrPermission) {
				unreadable = append(unreadable, filepath.ToSlash(rel))
			} else if openErr == nil {
				_ = f.Close()
			}
		}
		return nil
	})
	if len(unreadable) == 0 {
		return
	}
	shown := unreadable
	if len(shown) > 3 {
		shown = shown[:3]
	}
	noun := "items"
	if len(unreadable) == 1 {
		noun = "item"
	}
	report.add("readable", "Existing files", checkWarn,
		fmt.Sprintf("Vantage cannot read %d %s, such as %s. Change their owner to %s.",
			len(unreadable), noun, strings.Join(shown, ", "), processUser()))
}

// probeName ends in .vantage-tmp, which listings and file sync both skip.
func probeName(kind string) string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	return "vantage-" + kind + "-" + hex.EncodeToString(b) + ".vantage-tmp"
}

func processUser() string {
	if uid := os.Getuid(); uid >= 0 {
		return fmt.Sprintf("%d:%d", uid, os.Getgid())
	}
	return "the current user"
}
