package syncx

import (
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jdbnet/vantage/internal/store"
)

const (
	sharedManifestKey = "shared_files_sync_manifest"
	maxSyncFileBytes  = 512 << 20
	fileQuietAge      = 3 * time.Second
)

type fileMeta struct {
	Path  string `json:"path"`
	Size  int64  `json:"size"`
	Mtime int64  `json:"mtime"`
	Dir   bool   `json:"dir"`
}

func (c *Client) fileLoop() {
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	c.syncSharedFiles()
	for {
		select {
		case <-c.stop:
			return
		case <-c.fileKick:
			c.syncSharedFiles()
		case <-ticker.C:
			c.syncSharedFiles()
		}
	}
}

func (c *Client) localSharedDir() string {
	return filepath.Join(c.dataDir, "shared")
}

func (c *Client) syncSharedFiles() {
	settings, err := c.st.LoadSettings()
	if err != nil || settings.SyncURL == "" {
		return
	}
	key, ok, _ := c.st.SyncAPIKey()
	if !ok || key == "" {
		return
	}
	root := c.localSharedDir()
	if err := os.MkdirAll(root, 0o777); err != nil {
		c.setError(fmt.Errorf("shared files: %w", err))
		return
	}
	_ = os.Chmod(root, 0o777)
	base := strings.TrimRight(settings.SyncURL, "/")
	if err := reconcileSharedFiles(c.st, root, base, key); err != nil {
		c.setError(fmt.Errorf("shared files: %w", err))
		log.Printf("sync files: %v", err)
		return
	}
	c.clearFileError()
}

func reconcileSharedFiles(st *store.Store, root, base, key string) error {
	local, skipped, err := walkSharedSkipped(root)
	if err != nil {
		return err
	}
	remote, err := fetchRemoteFiles(base, key)
	if err != nil {
		return err
	}
	prev := loadManifest(st)
	localM := indexFiles(local)
	remoteM := indexFiles(remote)

	paths := map[string]struct{}{}
	for p := range localM {
		paths[p] = struct{}{}
	}
	for p := range remoteM {
		paths[p] = struct{}{}
	}

	// A file that was not looked at is not a deleted file.
	for p, f := range remoteM {
		if !f.Dir && f.Size > maxSyncFileBytes {
			skipped = append(skipped, p)
		}
	}
	// synced holds paths known to be on both sides.
	synced := map[string]bool{}
	for p := range remoteM {
		if _, ok := localM[p]; ok {
			synced[p] = true
		}
	}

	now := time.Now()
	var uploads, downloads []fileMeta
	var delLocal, delRemote []string
	for p := range paths {
		if ignoredSharedPath(p) || underAny(p, skipped) {
			continue
		}
		L, lok := localM[p]
		R, rok := remoteM[p]
		old, pok := prev[p]
		changed := func(f fileMeta) bool { return !f.Dir && (f.Size != old.Size || f.Mtime != old.Mtime) }
		if (lok && fileUnstable(L, now)) || (rok && fileUnstable(R, now)) {
			continue
		}
		switch {
		case lok && !rok:
			// An edit made here outlives a delete made there.
			if pok && !changed(L) {
				delLocal = append(delLocal, p)
			} else {
				uploads = append(uploads, L)
			}
		case rok && !lok:
			if pok && !changed(R) {
				delRemote = append(delRemote, p)
			} else {
				downloads = append(downloads, R)
			}
		case lok && rok:
			if L.Dir && R.Dir {
				continue
			}
			if L.Dir != R.Dir {
				continue
			}
			if !L.Dir && L.Size == R.Size && L.Mtime == R.Mtime {
				continue
			}
			if L.Mtime >= R.Mtime {
				uploads = append(uploads, L)
			} else {
				downloads = append(downloads, R)
			}
		}
	}

	sortFiles(uploads)
	sortFiles(downloads)
	sort.Slice(delRemote, func(i, j int) bool { return len(delRemote[i]) > len(delRemote[j]) })
	sort.Slice(delLocal, func(i, j int) bool { return len(delLocal[i]) > len(delLocal[j]) })

	for _, f := range uploads {
		sent, err := putRemoteFile(base, key, root, f)
		if err != nil {
			return err
		}
		if sent {
			synced[f.Path] = true
		}
	}
	for _, f := range downloads {
		if err := getRemoteFile(base, key, root, f); err != nil {
			return err
		}
		synced[f.Path] = true
	}
	for _, p := range emptiedOnly(delRemote, remoteM) {
		if err := deleteRemoteFile(base, key, p); err != nil {
			return err
		}
	}
	for _, p := range delLocal {
		abs := filepath.Join(root, filepath.FromSlash(p))
		// Deepest first. A folder that still holds something stays.
		_ = os.Remove(abs)
	}

	after, err := walkShared(root)
	if err != nil {
		return err
	}
	// A file that appeared during this pass has not been sent yet. Recording it
	// would make the next pass read it as deleted on the server.
	var known []fileMeta
	for _, f := range manifestAfter(after, prev, time.Now()) {
		if _, ok := prev[f.Path]; ok || synced[f.Path] {
			known = append(known, f)
		}
	}
	return saveManifest(st, known)
}

func underAny(p string, roots []string) bool {
	for _, r := range roots {
		if p == r || strings.HasPrefix(p, r+"/") {
			return true
		}
	}
	return false
}

// emptiedOnly drops folders that still hold something on the server, because
// deleting a folder there removes everything inside it. paths is deepest first.
func emptiedOnly(paths []string, remote map[string]fileMeta) []string {
	going := map[string]bool{}
	for _, p := range paths {
		going[p] = true
	}
	var out []string
	for _, p := range paths {
		if remote[p].Dir {
			for child := range remote {
				if strings.HasPrefix(child, p+"/") && !going[child] {
					going[p] = false
					break
				}
			}
		}
		if going[p] {
			out = append(out, p)
		}
	}
	return out
}

func fileUnstable(f fileMeta, now time.Time) bool {
	if f.Dir || fileQuietAge <= 0 {
		return false
	}
	age := now.Sub(time.Unix(f.Mtime, 0))
	return age >= 0 && age < fileQuietAge
}

func manifestAfter(after []fileMeta, prev map[string]fileMeta, now time.Time) []fileMeta {
	out := make([]fileMeta, 0, len(after))
	for _, f := range after {
		if fileUnstable(f, now) {
			if old, ok := prev[f.Path]; ok {
				out = append(out, old)
			}
			continue
		}
		out = append(out, f)
	}
	return out
}

func sortFiles(files []fileMeta) {
	sort.Slice(files, func(i, j int) bool {
		if files[i].Dir != files[j].Dir {
			return files[i].Dir
		}
		return files[i].Path < files[j].Path
	})
}

func indexFiles(files []fileMeta) map[string]fileMeta {
	m := make(map[string]fileMeta, len(files))
	for _, f := range files {
		m[f.Path] = f
	}
	return m
}

var skippedWalk sync.Map

func ignoredSharedPath(rel string) bool {
	slash := strings.Trim(filepath.ToSlash(rel), "/")
	return slash == "Download" || strings.HasPrefix(slash, "Download/")
}

func skipIgnoredRel(rel string, d os.DirEntry) error {
	if !ignoredSharedPath(rel) {
		return nil
	}
	if d != nil && d.IsDir() {
		return filepath.SkipDir
	}
	return nil
}

func skipWalkErr(root, p string, d os.DirEntry, err error) error {
	if p == root {
		return err
	}
	if _, dup := skippedWalk.LoadOrStore(p, struct{}{}); !dup {
		log.Printf("sync files: skip %s: %v", p, err)
	}
	if d != nil && d.IsDir() {
		return filepath.SkipDir
	}
	return nil
}

func walkShared(root string) ([]fileMeta, error) {
	out, _, err := walkSharedSkipped(root)
	return out, err
}

// walkSharedSkipped also returns the paths it could not or would not list.
func walkSharedSkipped(root string) ([]fileMeta, []string, error) {
	var out []fileMeta
	var skipped []string
	err := filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			if rel, relErr := filepath.Rel(root, p); relErr == nil && rel != "." {
				skipped = append(skipped, filepath.ToSlash(rel))
			}
			return skipWalkErr(root, p, d, err)
		}
		rel, err := filepath.Rel(root, p)
		if err != nil || rel == "." {
			return nil
		}
		if err := skipIgnoredRel(rel, d); err != nil || ignoredSharedPath(rel) {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return nil
		}
		if strings.HasSuffix(rel, ".vantage-tmp") {
			return nil
		}
		if !d.IsDir() && !info.Mode().IsRegular() {
			return nil
		}
		if !d.IsDir() && info.Size() > maxSyncFileBytes {
			log.Printf("sync files: skip %s (too large)", rel)
			skipped = append(skipped, filepath.ToSlash(rel))
			return nil
		}
		out = append(out, fileMeta{
			Path:  filepath.ToSlash(rel),
			Size:  info.Size(),
			Mtime: info.ModTime().Unix(),
			Dir:   d.IsDir(),
		})
		return nil
	})
	if out == nil {
		out = []fileMeta{}
	}
	return out, skipped, err
}

func loadManifest(st *store.Store) map[string]fileMeta {
	raw, ok, err := st.Meta(sharedManifestKey)
	if err != nil || !ok || raw == "" {
		return map[string]fileMeta{}
	}
	var files []fileMeta
	if json.Unmarshal([]byte(raw), &files) != nil {
		return map[string]fileMeta{}
	}
	return indexFiles(files)
}

func saveManifest(st *store.Store, files []fileMeta) error {
	b, err := json.Marshal(files)
	if err != nil {
		return err
	}
	return st.SetMeta(sharedManifestKey, string(b))
}

func fetchRemoteFiles(base, key string) ([]fileMeta, error) {
	req, err := http.NewRequest(http.MethodGet, base+"/api/sync/files", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+key)
	resp, err := fileHTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return nil, httpStatusError("files list", resp.StatusCode)
	}
	var body struct {
		Files []fileMeta `json:"files"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		return nil, err
	}
	if body.Files == nil {
		body.Files = []fileMeta{}
	}
	return body.Files, nil
}

func FetchRemoteDrivePath(base, key string) (string, error) {
	req, err := http.NewRequest(http.MethodGet, strings.TrimRight(base, "/")+"/api/sync/drive", nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+key)
	client := &http.Client{Timeout: 8 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return "", httpStatusError("drive path", resp.StatusCode)
	}
	var body struct {
		DrivePath string `json:"drive_path"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		return "", err
	}
	return strings.TrimSpace(body.DrivePath), nil
}

func contentURL(base, rel string) string {
	u, _ := url.Parse(base + "/api/sync/files/content")
	q := u.Query()
	q.Set("path", rel)
	u.RawQuery = q.Encode()
	return u.String()
}

func putRemoteFile(base, key, root string, f fileMeta) (bool, error) {
	if f.Dir {
		req, err := http.NewRequest(http.MethodPut, contentURL(base, f.Path), nil)
		if err != nil {
			return false, err
		}
		req.Header.Set("Authorization", "Bearer "+key)
		req.Header.Set("X-Vantage-Dir", "1")
		resp, err := fileHTTP.Do(req)
		if err != nil {
			return false, err
		}
		defer resp.Body.Close()
		if resp.StatusCode >= 300 {
			return false, httpStatusError("files mkdir", resp.StatusCode)
		}
		return true, nil
	}
	abs := filepath.Join(root, filepath.FromSlash(f.Path))
	fh, err := os.Open(abs)
	if err != nil {
		if os.IsNotExist(err) {
			return false, nil
		}
		return false, err
	}
	defer fh.Close()
	info, err := fh.Stat()
	if err != nil {
		return false, err
	}
	live := fileMeta{Path: f.Path, Size: info.Size(), Mtime: info.ModTime().Unix()}
	if info.Size() != f.Size || fileUnstable(live, time.Now()) {
		return false, nil
	}
	req, err := http.NewRequest(http.MethodPut, contentURL(base, f.Path), fh)
	if err != nil {
		return false, err
	}
	req.ContentLength = info.Size()
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("Content-Type", "application/octet-stream")
	req.Header.Set("X-Vantage-Mtime", strconv.FormatInt(info.ModTime().Unix(), 10))
	resp, err := fileHTTP.Do(req)
	if err != nil {
		return false, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return false, httpStatusError("files put", resp.StatusCode)
	}
	return true, nil
}

func getRemoteFile(base, key, root string, f fileMeta) error {
	abs := filepath.Join(root, filepath.FromSlash(f.Path))
	if f.Dir {
		return os.MkdirAll(abs, 0o777)
	}
	if err := os.MkdirAll(filepath.Dir(abs), 0o777); err != nil {
		return err
	}
	req, err := http.NewRequest(http.MethodGet, contentURL(base, f.Path), nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+key)
	resp, err := fileHTTP.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return httpStatusError("files get", resp.StatusCode)
	}
	tmp := abs + ".vantage-tmp"
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o666)
	if err != nil {
		return err
	}
	n, copyErr := io.Copy(out, io.LimitReader(resp.Body, maxSyncFileBytes+1))
	_ = out.Close()
	if copyErr != nil {
		_ = os.Remove(tmp)
		return copyErr
	}
	if n != f.Size {
		_ = os.Remove(tmp)
		return nil
	}
	if err := replaceFile(tmp, abs); err != nil {
		return err
	}
	_ = os.Chmod(abs, 0o666)
	mtime := f.Mtime
	if ms := resp.Header.Get("X-Vantage-Mtime"); ms != "" {
		if unix, err := strconv.ParseInt(ms, 10, 64); err == nil && unix > 0 {
			mtime = unix
		}
	}
	if mtime > 0 {
		t := time.Unix(mtime, 0)
		_ = os.Chtimes(abs, t, t)
	}
	return nil
}

func deleteRemoteFile(base, key, rel string) error {
	req, err := http.NewRequest(http.MethodDelete, contentURL(base, rel), nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+key)
	resp, err := fileHTTP.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 && resp.StatusCode != http.StatusNotFound {
		return httpStatusError("files delete", resp.StatusCode)
	}
	return nil
}

func replaceFile(tmp, dest string) error {
	if err := os.Rename(tmp, dest); err == nil {
		return nil
	}
	if err := os.Remove(dest); err != nil && !os.IsNotExist(err) {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, dest); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

var fileHTTP = &http.Client{Timeout: 10 * time.Minute}
