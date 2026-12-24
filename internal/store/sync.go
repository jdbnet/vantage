package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/jdbnet/vantage/internal/idgen"
	"github.com/jdbnet/vantage/internal/model"
)

func (s *Store) ImportApply(op model.ChangeOp) error {
	deleted, err := s.isDeleted(op.Entity, op.EntityID)
	if err != nil {
		return err
	}
	if deleted {
		// Restoring a backup brings back what was deleted since. Stamp it now so
		// that the deletion does not win again here or on another replica.
		var payload map[string]any
		if err := json.Unmarshal(op.Payload, &payload); err != nil {
			return err
		}
		op.UpdatedAt = now()
		payload["updated_at"] = op.UpdatedAt
		if op.Payload, err = json.Marshal(payload); err != nil {
			return err
		}
	} else {
		localUpdated, err := s.localUpdatedAt(op.Entity, op.EntityID)
		if err != nil && !errors.Is(err, ErrNotFound) {
			return err
		}
		if localUpdated != "" && !lwwWins(op.UpdatedAt, op.Origin, localUpdated, s.replicaID) {
			return nil
		}
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err := s.applyOpTx(tx, op); err != nil {
		return err
	}
	if err := s.appendLog(tx, op.Entity, op.EntityID, op.Op, op.UpdatedAt, json.RawMessage(op.Payload)); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) ApplyRemoteOp(op model.ChangeOp) error {
	if op.Origin == s.replicaID {
		return nil
	}
	// A retried batch repeats changes that were already applied.
	var seen int
	if err := s.db.QueryRow(
		`SELECT COUNT(1) FROM change_log WHERE entity = ? AND entity_id = ? AND row_updated_at = ? AND origin_replica_id = ?`,
		op.Entity, op.EntityID, op.UpdatedAt, op.Origin,
	).Scan(&seen); err != nil {
		return err
	}
	if seen > 0 {
		return nil
	}
	localUpdated, err := s.localUpdatedAt(op.Entity, op.EntityID)
	if err != nil && !errors.Is(err, ErrNotFound) {
		return err
	}
	if localUpdated != "" && !lwwWins(op.UpdatedAt, op.Origin, localUpdated, s.replicaID) {
		return nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err := s.applyOpTx(tx, op); err != nil {
		return err
	}
	if err := s.appendLogOrigin(tx, op.Entity, op.EntityID, op.Op, op.UpdatedAt, op.Origin, json.RawMessage(op.Payload)); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) ApplyRemoteOps(ops []model.ChangeOp) error {
	pending := append([]model.ChangeOp(nil), ops...)
	var last error
	for pass := 0; pass < 8 && len(pending) > 0; pass++ {
		var failed []model.ChangeOp
		progressed := false
		for _, op := range pending {
			if err := s.ApplyRemoteOp(op); err != nil {
				last = err
				failed = append(failed, op)
				continue
			}
			progressed = true
		}
		pending = failed
		if !progressed {
			break
		}
	}
	if len(pending) > 0 {
		return fmt.Errorf("apply %d ops failed: %w", len(pending), last)
	}
	return nil
}

func (s *Store) BackfillChangeLog() (int, error) {
	missing, err := s.missingChangeLogCount()
	if err != nil {
		return 0, err
	}
	if missing == 0 {
		return 0, nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()

	added := 0
	add := func(entity, id, ts string, payload map[string]any) error {
		ok, err := changeLogHasTx(tx, entity, id)
		if err != nil {
			return err
		}
		if ok {
			return nil
		}
		if err := s.appendLog(tx, entity, id, "upsert", ts, payload); err != nil {
			return err
		}
		added++
		return nil
	}

	folders, err := s.ListFolders()
	if err != nil {
		return 0, err
	}
	sortFolderRecordsParentsFirst(folders)
	for _, f := range folders {
		ts := coalesce(f.UpdatedAt, now())
		if err := add("folder", f.ID, ts, map[string]any{
			"id": f.ID, "parent_id": f.ParentID, "label": f.Label,
			"created_at": f.CreatedAt, "updated_at": ts,
		}); err != nil {
			return 0, err
		}
	}

	idents, err := s.ListIdentities()
	if err != nil {
		return 0, err
	}
	for _, i := range idents {
		rec, err := s.GetIdentity(i.ID)
		if err != nil {
			continue
		}
		ts := coalesce(i.UpdatedAt, now())
		if err := add("identity", i.ID, ts, map[string]any{
			"id": i.ID, "label": i.Label, "auth_type": i.AuthType,
			"encrypted_blob": rec.Blob, "encrypted_key_passphrase": rec.Passphrase,
			"created_at": i.CreatedAt, "updated_at": ts,
		}); err != nil {
			return 0, err
		}
	}

	remotes, err := s.ListRemotes()
	if err != nil {
		return 0, err
	}
	for _, rm := range remotes {
		rec, err := s.GetRemote(rm.ID)
		if err != nil {
			continue
		}
		ts := coalesce(rm.UpdatedAt, now())
		if err := add("remote", rm.ID, ts, map[string]any{
			"id": rm.ID, "label": rm.Label, "protocol": rm.Protocol, "host": rm.Host, "port": rm.Port,
			"bucket": rm.Bucket, "region": rm.Region, "path_style": rm.PathStyle, "secure": rm.Secure,
			"username": rm.Username, "sftp_key_auth": rm.SftpKeyAuth, "encrypted_blob": rec.Blob,
			"created_at": rm.CreatedAt, "updated_at": ts,
		}); err != nil {
			return 0, err
		}
	}

	tags, err := s.ListTagRecords()
	if err != nil {
		return 0, err
	}
	for _, t := range tags {
		ts := coalesce(t.UpdatedAt, now())
		if err := add("tag", t.ID, ts, map[string]any{
			"id": t.ID, "name": t.Name, "created_at": t.CreatedAt, "updated_at": ts,
		}); err != nil {
			return 0, err
		}
	}

	hosts, err := s.ListHosts()
	if err != nil {
		return 0, err
	}
	for _, h := range hosts {
		rec, err := s.GetHostRecord(h.ID)
		if err != nil {
			continue
		}
		ts := coalesce(h.UpdatedAt, now())
		if err := add("host", h.ID, ts, map[string]any{
			"id": h.ID, "folder_id": h.FolderID, "label": h.Label, "hostname": h.Hostname, "port": h.Port,
			"protocol": h.Protocol, "identity_id": h.IdentityID, "jump_host_id": h.JumpHostID,
			"inline_identity_encrypted_blob":           rec.InlineBlob,
			"inline_identity_auth_type":                rec.InlineAuthType,
			"inline_identity_encrypted_key_passphrase": rec.InlinePassphrase, "tags": h.Tags,
			"created_at": h.CreatedAt, "updated_at": ts,
		}); err != nil {
			return 0, err
		}
	}

	snips, err := s.ListSnippets()
	if err != nil {
		return 0, err
	}
	for _, sn := range snips {
		ts := coalesce(sn.UpdatedAt, now())
		if err := add("snippet", sn.ID, ts, map[string]any{
			"id": sn.ID, "label": sn.Label, "command": sn.Command,
			"created_at": sn.CreatedAt, "updated_at": ts,
		}); err != nil {
			return 0, err
		}
	}

	known, err := s.ListKnownHosts()
	if err != nil {
		return 0, err
	}
	for _, k := range known {
		ts := coalesce(k.UpdatedAt, now())
		if err := add("known_host", k.ID, ts, map[string]any{
			"id": k.ID, "hostname": k.Hostname, "port": k.Port, "key_type": k.KeyType,
			"fingerprint": k.Fingerprint, "public_key": k.PublicKey,
			"created_at": k.CreatedAt, "updated_at": ts,
		}); err != nil {
			return 0, err
		}
	}

	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return added, nil
}

func changeLogHasTx(tx *sql.Tx, entity, id string) (bool, error) {
	var n int
	err := tx.QueryRow(`SELECT COUNT(1) FROM change_log WHERE entity = ? AND entity_id = ?`, entity, id).Scan(&n)
	if err != nil {
		return false, err
	}
	return n > 0, nil
}

func (s *Store) missingChangeLogCount() (int, error) {
	var n int
	err := s.db.QueryRow(`
		SELECT
			(SELECT COUNT(*) FROM folders f WHERE f.deleted_at IS NULL AND NOT EXISTS (SELECT 1 FROM change_log c WHERE c.entity = 'folder' AND c.entity_id = f.id))
			+ (SELECT COUNT(*) FROM identities i WHERE i.deleted_at IS NULL AND NOT EXISTS (SELECT 1 FROM change_log c WHERE c.entity = 'identity' AND c.entity_id = i.id))
			+ (SELECT COUNT(*) FROM remotes r WHERE r.deleted_at IS NULL AND NOT EXISTS (SELECT 1 FROM change_log c WHERE c.entity = 'remote' AND c.entity_id = r.id))
			+ (SELECT COUNT(*) FROM tags t WHERE t.deleted_at IS NULL AND NOT EXISTS (SELECT 1 FROM change_log c WHERE c.entity = 'tag' AND c.entity_id = t.id))
			+ (SELECT COUNT(*) FROM hosts h WHERE h.deleted_at IS NULL AND NOT EXISTS (SELECT 1 FROM change_log c WHERE c.entity = 'host' AND c.entity_id = h.id))
			+ (SELECT COUNT(*) FROM snippets s WHERE s.deleted_at IS NULL AND NOT EXISTS (SELECT 1 FROM change_log c WHERE c.entity = 'snippet' AND c.entity_id = s.id))
			+ (SELECT COUNT(*) FROM known_hosts k WHERE NOT EXISTS (SELECT 1 FROM change_log c WHERE c.entity = 'known_host' AND c.entity_id = k.id))
	`).Scan(&n)
	return n, err
}

func sortFolderRecordsParentsFirst(folders []model.Folder) {
	byID := make(map[string]model.Folder, len(folders))
	for _, f := range folders {
		byID[f.ID] = f
	}
	depth := func(f model.Folder) int {
		d := 0
		seen := map[string]struct{}{}
		cur := f.ParentID
		for cur != nil && *cur != "" {
			if _, ok := seen[*cur]; ok {
				break
			}
			seen[*cur] = struct{}{}
			p, ok := byID[*cur]
			if !ok {
				break
			}
			d++
			cur = p.ParentID
		}
		return d
	}
	sort.SliceStable(folders, func(i, j int) bool {
		return depth(folders[i]) < depth(folders[j])
	})
}

func lwwWins(remoteTs, remoteOrigin, localTs, localOrigin string) bool {
	// RFC3339Nano drops trailing zeros, so the strings do not sort by time.
	rt, rerr := time.Parse(time.RFC3339Nano, remoteTs)
	lt, lerr := time.Parse(time.RFC3339Nano, localTs)
	switch {
	case rerr == nil && lerr == nil:
		if !rt.Equal(lt) {
			return rt.After(lt)
		}
	case remoteTs != localTs:
		return remoteTs > localTs
	}
	return remoteOrigin > localOrigin
}

func tableFor(entity string) string {
	switch entity {
	case "host":
		return "hosts"
	case "folder":
		return "folders"
	case "identity":
		return "identities"
	case "remote":
		return "remotes"
	case "snippet":
		return "snippets"
	case "tag":
		return "tags"
	case "known_host":
		return "known_hosts"
	}
	return ""
}

// isDeleted reports a soft-deleted row. Known hosts are removed outright.
func (s *Store) isDeleted(entity, id string) (bool, error) {
	table := tableFor(entity)
	if table == "" || table == "known_hosts" {
		return false, nil
	}
	var n int
	err := s.db.QueryRow(`SELECT COUNT(1) FROM `+table+` WHERE id = ? AND deleted_at IS NOT NULL`, id).Scan(&n)
	return n > 0, err
}

func (s *Store) localUpdatedAt(entity, id string) (string, error) {
	table := tableFor(entity)
	if table == "" {
		return "", nil
	}
	var updated sql.NullString
	err := s.db.QueryRow(`SELECT updated_at FROM `+table+` WHERE id = ?`, id).Scan(&updated)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	if err != nil {
		return "", err
	}
	if !updated.Valid {
		return "", nil
	}
	return updated.String, nil
}

func (s *Store) applyOpTx(tx *sql.Tx, op model.ChangeOp) error {
	if op.Op == "delete" {
		return s.applyDeleteTx(tx, op)
	}
	var payload map[string]any
	if err := json.Unmarshal(op.Payload, &payload); err != nil {
		return err
	}
	switch op.Entity {
	case "folder":
		return upsertFolderTx(tx, payload, op.UpdatedAt)
	case "identity":
		return upsertIdentityTx(tx, payload, op.UpdatedAt)
	case "remote":
		return upsertRemoteTx(tx, payload, op.UpdatedAt)
	case "host":
		return upsertHostTx(tx, payload, op.UpdatedAt)
	case "snippet":
		return upsertSnippetTx(tx, payload, op.UpdatedAt)
	case "tag":
		return upsertTagTx(tx, payload, op.UpdatedAt)
	case "known_host":
		return upsertKnownHostTx(tx, payload, op.UpdatedAt)
	default:
		return fmt.Errorf("unknown entity %s", op.Entity)
	}
}

func (s *Store) applyDeleteTx(tx *sql.Tx, op model.ChangeOp) error {
	table := ""
	switch op.Entity {
	case "folder":
		table = "folders"
	case "identity":
		table = "identities"
	case "remote":
		table = "remotes"
	case "host":
		table = "hosts"
	case "snippet":
		table = "snippets"
	case "tag":
		table = "tags"
	case "known_host":
		_, err := tx.Exec(`DELETE FROM known_hosts WHERE id = ?`, op.EntityID)
		return err
	default:
		return nil
	}
	if op.Entity == "folder" {
		// The other replica moved the contents to the top level before deleting.
		// Without this they would stay inside a folder that is no longer listed.
		if _, err := tx.Exec(`UPDATE hosts SET folder_id = NULL WHERE folder_id = ?`, op.EntityID); err != nil {
			return err
		}
		if _, err := tx.Exec(`UPDATE folders SET parent_id = NULL WHERE parent_id = ?`, op.EntityID); err != nil {
			return err
		}
	}
	_, err := tx.Exec(`UPDATE `+table+` SET deleted_at = ?, updated_at = ? WHERE id = ?`, op.UpdatedAt, op.UpdatedAt, op.EntityID)
	return err
}

func strField(m map[string]any, k string) string {
	if v, ok := m[k]; ok && v != nil {
		return fmt.Sprint(v)
	}
	return ""
}

func ptrField(m map[string]any, k string) *string {
	v, ok := m[k]
	if !ok || v == nil {
		return nil
	}
	s := fmt.Sprint(v)
	if s == "" || s == "<nil>" {
		return nil
	}
	return &s
}

func upsertFolderTx(tx *sql.Tx, p map[string]any, ts string) error {
	id := strField(p, "id")
	_, err := tx.Exec(
		`INSERT INTO folders(id, parent_id, label, created_at, updated_at, deleted_at)
		 VALUES(?,?,?,?,?,NULL)
		 ON CONFLICT(id) DO UPDATE SET parent_id=excluded.parent_id, label=excluded.label, updated_at=excluded.updated_at, deleted_at=NULL`,
		id, nullStr(ptrField(p, "parent_id")), strField(p, "label"), coalesce(strField(p, "created_at"), ts), ts,
	)
	return err
}

func upsertIdentityTx(tx *sql.Tx, p map[string]any, ts string) error {
	id := strField(p, "id")
	_, err := tx.Exec(
		`INSERT INTO identities(id, label, auth_type, encrypted_blob, encrypted_key_passphrase, created_at, updated_at, deleted_at)
		 VALUES(?,?,?,?,?,?,?,NULL)
		 ON CONFLICT(id) DO UPDATE SET label=excluded.label, auth_type=excluded.auth_type, encrypted_blob=excluded.encrypted_blob,
		   encrypted_key_passphrase=excluded.encrypted_key_passphrase, updated_at=excluded.updated_at, deleted_at=NULL`,
		id, strField(p, "label"), strField(p, "auth_type"), strField(p, "encrypted_blob"),
		nullStr(ptrField(p, "encrypted_key_passphrase")), coalesce(strField(p, "created_at"), ts), ts,
	)
	return err
}

func upsertRemoteTx(tx *sql.Tx, p map[string]any, ts string) error {
	id := strField(p, "id")
	_, err := tx.Exec(
		`INSERT INTO remotes(id, label, protocol, host, port, bucket, region, path_style, secure, username, sftp_key_auth, encrypted_blob, created_at, updated_at, deleted_at)
		 VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,NULL)
		 ON CONFLICT(id) DO UPDATE SET label=excluded.label, protocol=excluded.protocol, host=excluded.host, port=excluded.port,
		   bucket=excluded.bucket, region=excluded.region, path_style=excluded.path_style, secure=excluded.secure,
		   username=excluded.username, sftp_key_auth=excluded.sftp_key_auth, encrypted_blob=excluded.encrypted_blob,
		   updated_at=excluded.updated_at, deleted_at=NULL`,
		id, strField(p, "label"), strField(p, "protocol"), nullStr(ptrField(p, "host")), intField(p, "port"),
		nullStr(ptrField(p, "bucket")), nullStr(ptrField(p, "region")), boolField(p, "path_style"), boolField(p, "secure"),
		nullStr(ptrField(p, "username")), boolField(p, "sftp_key_auth"), nullStr(ptrField(p, "encrypted_blob")),
		coalesce(strField(p, "created_at"), ts), ts,
	)
	return err
}

func intField(m map[string]any, k string) int {
	switch v := m[k].(type) {
	case float64:
		return int(v)
	case int:
		return v
	case json.Number:
		i, _ := v.Int64()
		return int(i)
	case bool:
		if v {
			return 1
		}
	case string:
		n := 0
		for _, c := range v {
			if c < '0' || c > '9' {
				return 0
			}
			n = n*10 + int(c-'0')
		}
		return n
	default:
		return 0
	}
	return 0
}

func boolField(m map[string]any, k string) int {
	switch v := m[k].(type) {
	case bool:
		if v {
			return 1
		}
	case float64:
		if v != 0 {
			return 1
		}
	case string:
		if v == "1" || v == "true" {
			return 1
		}
	}
	return 0
}

func upsertSnippetTx(tx *sql.Tx, p map[string]any, ts string) error {
	id := strField(p, "id")
	_, err := tx.Exec(
		`INSERT INTO snippets(id, label, command, created_at, updated_at, deleted_at)
		 VALUES(?,?,?,?,?,NULL)
		 ON CONFLICT(id) DO UPDATE SET label=excluded.label, command=excluded.command, updated_at=excluded.updated_at, deleted_at=NULL`,
		id, strField(p, "label"), strField(p, "command"), coalesce(strField(p, "created_at"), ts), ts,
	)
	return err
}

func upsertTagTx(tx *sql.Tx, p map[string]any, ts string) error {
	id := strField(p, "id")
	name := strField(p, "name")
	_, err := tx.Exec(
		`INSERT INTO tags(id, name, created_at, updated_at, deleted_at)
		 VALUES(?,?,?,?,NULL)
		 ON CONFLICT(id) DO UPDATE SET name=excluded.name, updated_at=excluded.updated_at, deleted_at=NULL`,
		id, name, coalesce(strField(p, "created_at"), ts), ts,
	)
	if err != nil && strings.Contains(err.Error(), "UNIQUE") {
		return nil
	}
	return err
}

func upsertHostTx(tx *sql.Tx, p map[string]any, ts string) error {
	id := strField(p, "id")
	port := 22
	if v, ok := p["port"]; ok {
		switch n := v.(type) {
		case float64:
			port = int(n)
		case json.Number:
			i, _ := n.Int64()
			port = int(i)
		}
	}
	proto := strField(p, "protocol")
	if proto == "" {
		proto = "ssh"
	}
	_, err := tx.Exec(
		`INSERT INTO hosts(id, folder_id, label, hostname, port, protocol, identity_id, jump_host_id,
		                   inline_identity_auth_type, inline_identity_encrypted_blob, inline_identity_encrypted_key_passphrase,
		                   created_at, updated_at, deleted_at)
		 VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,NULL)
		 ON CONFLICT(id) DO UPDATE SET folder_id=excluded.folder_id, label=excluded.label, hostname=excluded.hostname,
		   port=excluded.port, protocol=excluded.protocol, identity_id=excluded.identity_id, jump_host_id=excluded.jump_host_id,
		   inline_identity_auth_type=excluded.inline_identity_auth_type, inline_identity_encrypted_blob=excluded.inline_identity_encrypted_blob,
		   inline_identity_encrypted_key_passphrase=excluded.inline_identity_encrypted_key_passphrase, updated_at=excluded.updated_at, deleted_at=NULL`,
		id, nullStr(ptrField(p, "folder_id")), strField(p, "label"), strField(p, "hostname"), port, proto,
		nullStr(ptrField(p, "identity_id")), nullStr(ptrField(p, "jump_host_id")),
		nullStr(ptrField(p, "inline_identity_auth_type")), nullStr(ptrField(p, "inline_identity_encrypted_blob")),
		nullStr(ptrField(p, "inline_identity_encrypted_key_passphrase")), coalesce(strField(p, "created_at"), ts), ts,
	)
	if err != nil {
		return err
	}
	if tags, ok := p["tags"].([]any); ok {
		names := make([]string, 0, len(tags))
		for _, t := range tags {
			names = append(names, fmt.Sprint(t))
		}
		if _, err := tx.Exec(`DELETE FROM host_tags WHERE host_id = ?`, id); err != nil {
			return err
		}
		for _, name := range names {
			name = NormalizeTag(name)
			if !ValidTag(name) {
				continue
			}
			var tagID string
			err := tx.QueryRow(`SELECT id FROM tags WHERE name = ?`, name).Scan(&tagID)
			if errors.Is(err, sql.ErrNoRows) {
				// The tag's own change has not arrived; keep the host's tag anyway.
				tagID = idgen.New()
				_, err = tx.Exec(`INSERT INTO tags(id, name, created_at, updated_at) VALUES(?,?,?,?)`, tagID, name, ts, ts)
			}
			if err != nil {
				return err
			}
			if _, err := tx.Exec(`INSERT OR IGNORE INTO host_tags(host_id, tag_id) VALUES(?,?)`, id, tagID); err != nil {
				return err
			}
		}
	}
	return nil
}

func upsertKnownHostTx(tx *sql.Tx, p map[string]any, ts string) error {
	id := strField(p, "id")
	port := 22
	if v, ok := p["port"]; ok {
		switch n := v.(type) {
		case float64:
			port = int(n)
		case json.Number:
			i, _ := n.Int64()
			port = int(i)
		}
	}
	hostname := strField(p, "hostname")
	_, err := tx.Exec(
		`INSERT INTO known_hosts(id, hostname, port, key_type, fingerprint, public_key, created_at, updated_at)
		 VALUES(?,?,?,?,?,?,?,?)
		 ON CONFLICT(id) DO UPDATE SET hostname=excluded.hostname, port=excluded.port, key_type=excluded.key_type,
		   fingerprint=excluded.fingerprint, public_key=excluded.public_key, updated_at=excluded.updated_at`,
		id, hostname, port, strField(p, "key_type"), strField(p, "fingerprint"),
		strField(p, "public_key"), coalesce(strField(p, "created_at"), ts), ts,
	)
	if err != nil && strings.Contains(err.Error(), "UNIQUE") {
		_, err = tx.Exec(
			`UPDATE known_hosts SET key_type=?, fingerprint=?, public_key=?, updated_at=? WHERE hostname=? AND port=?`,
			strField(p, "key_type"), strField(p, "fingerprint"), strField(p, "public_key"), ts, hostname, port,
		)
	}
	return err
}

func coalesce(a, b string) string {
	if a == "" {
		return b
	}
	return a
}

func (s *Store) Snapshot() (map[string]any, error) {
	folders, err := s.ListFolders()
	if err != nil {
		return nil, err
	}
	hosts, err := s.ListHosts()
	if err != nil {
		return nil, err
	}
	idents, err := s.ListIdentities()
	if err != nil {
		return nil, err
	}
	snips, err := s.ListSnippets()
	if err != nil {
		return nil, err
	}
	tags, err := s.ListTags()
	if err != nil {
		return nil, err
	}
	known, err := s.ListKnownHosts()
	if err != nil {
		return nil, err
	}
	remotes, err := s.ListRemotes()
	if err != nil {
		return nil, err
	}
	identRecs := make([]map[string]any, 0, len(idents))
	for _, i := range idents {
		rec, err := s.GetIdentity(i.ID)
		if err != nil {
			continue
		}
		identRecs = append(identRecs, map[string]any{
			"id": i.ID, "label": i.Label, "auth_type": i.AuthType,
			"encrypted_blob": rec.Blob, "encrypted_key_passphrase": rec.Passphrase,
			"created_at": i.CreatedAt, "updated_at": i.UpdatedAt,
		})
	}
	hostRecs := make([]map[string]any, 0, len(hosts))
	for _, h := range hosts {
		rec, err := s.GetHostRecord(h.ID)
		if err != nil {
			continue
		}
		hostRecs = append(hostRecs, map[string]any{
			"id": h.ID, "folder_id": h.FolderID, "label": h.Label, "hostname": h.Hostname, "port": h.Port,
			"protocol": h.Protocol, "identity_id": h.IdentityID, "jump_host_id": h.JumpHostID,
			"inline_identity_auth_type": rec.InlineAuthType, "inline_identity_encrypted_blob": rec.InlineBlob,
			"inline_identity_encrypted_key_passphrase": rec.InlinePassphrase, "tags": h.Tags,
			"created_at": h.CreatedAt, "updated_at": h.UpdatedAt,
		})
	}
	remoteRecs := make([]map[string]any, 0, len(remotes))
	for _, rm := range remotes {
		rec, err := s.GetRemote(rm.ID)
		if err != nil {
			continue
		}
		remoteRecs = append(remoteRecs, map[string]any{
			"id": rm.ID, "label": rm.Label, "protocol": rm.Protocol, "host": rm.Host, "port": rm.Port,
			"bucket": rm.Bucket, "region": rm.Region, "path_style": rm.PathStyle, "secure": rm.Secure,
			"username": rm.Username, "sftp_key_auth": rm.SftpKeyAuth, "encrypted_blob": rec.Blob,
			"created_at": rm.CreatedAt, "updated_at": rm.UpdatedAt,
		})
	}
	return map[string]any{
		"replica_id":  s.replicaID,
		"folders":     folders,
		"hosts":       hostRecs,
		"identities":  identRecs,
		"remotes":     remoteRecs,
		"snippets":    snips,
		"tags":        tags,
		"known_hosts": known,
	}, nil
}
