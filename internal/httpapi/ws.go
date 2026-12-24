package httpapi

import (
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"
	"github.com/jdbnet/vantage/internal/guacx"
	"github.com/jdbnet/vantage/internal/idgen"
	"github.com/jdbnet/vantage/internal/model"
	"github.com/jdbnet/vantage/internal/sshx"
	"github.com/jdbnet/vantage/internal/store"
	"github.com/jdbnet/vantage/internal/syncx"
	"github.com/wwt/guac"
)

func (s *Server) wsAuth(r *http.Request, scope string) bool {
	p := s.resolveAuth(r)
	if p == nil {
		return false
	}
	if p.session {
		return true
	}
	return store.HasScope(p.scopes, scope)
}

func (s *Server) handleTerminalWS(w http.ResponseWriter, r *http.Request) {
	if !s.wsAuth(r, "terminal:connect") {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	hostID := r.URL.Query().Get("host_id")
	if hostID == "" {
		http.Error(w, "host_id required", http.StatusBadRequest)
		return
	}
	box := s.d.Box()
	if box == nil {
		http.Error(w, "vault locked", http.StatusServiceUnavailable)
		return
	}
	conn, err := s.upgr.Upgrade(w, r, nil)
	if err != nil {
		log.Printf("ssh ws upgrade host=%s from %s: %v", hostID, reqIP(r), err)
		return
	}
	defer conn.Close()
	t0 := time.Now()
	log.Printf("ssh ws start host=%s from %s", hostID, reqIP(r))
	defer func() {
		log.Printf("ssh ws end host=%s from %s after %s", hostID, reqIP(r), time.Since(t0).Round(time.Millisecond))
	}()

	var wsMu sync.Mutex
	writeTerm := func(p []byte) {
		wsMu.Lock()
		defer wsMu.Unlock()
		_ = conn.SetWriteDeadline(time.Now().Add(30 * time.Second))
		_ = conn.WriteMessage(websocket.BinaryMessage, p)
	}
	writeJSONLocked := func(v any) {
		wsMu.Lock()
		defer wsMu.Unlock()
		_ = conn.SetWriteDeadline(time.Now().Add(30 * time.Second))
		_ = conn.WriteJSON(v)
	}

	type dimState struct {
		mu         sync.Mutex
		cols, rows int
		sess       *sshx.Session
	}
	dims := &dimState{cols: 120, rows: 40}

	lines := make(chan string, 8)
	hostKeys := make(chan sshx.HostKeyDecision, 1)
	rawIn := make(chan []byte, 64)
	authDone := make(chan struct{})
	// gone is closed when the reader stops, after goneErr is set.
	gone := make(chan struct{})
	var goneErr error
	quit := make(chan struct{})
	defer close(quit)
	var echoAuth atomic.Bool
	echoAuth.Store(true)

	applyResize := func(cols, rows int) {
		dims.mu.Lock()
		defer dims.mu.Unlock()
		if cols > 0 {
			dims.cols = cols
		}
		if rows > 0 {
			dims.rows = rows
		}
		if dims.sess != nil {
			sshx.Resize(dims.sess, dims.cols, dims.rows)
		}
	}

	go func() {
		defer close(gone)
		var line []byte
		for {
			_, data, err := conn.ReadMessage()
			if err != nil {
				goneErr = err
				return
			}
			if len(data) > 0 && data[0] == '{' {
				var msg struct {
					Type    string `json:"type"`
					Cols    int    `json:"cols"`
					Rows    int    `json:"rows"`
					Accept  bool   `json:"accept"`
					Replace bool   `json:"replace"`
				}
				if json.Unmarshal(data, &msg) == nil {
					switch msg.Type {
					case "ping":
						writeJSONLocked(map[string]any{"type": "pong"})
						continue
					case "resize":
						applyResize(msg.Cols, msg.Rows)
						continue
					case "hostkey-reply":
						select {
						case hostKeys <- sshx.HostKeyDecision{Accept: msg.Accept, Replace: msg.Replace}:
						default:
						}
						continue
					}
				}
			}
			select {
			case <-authDone:
				select {
				case rawIn <- data:
				case <-quit:
					return
				}
			default:
				for _, b := range data {
					switch b {
					case '\r', '\n':
						select {
						case lines <- string(line):
						case <-authDone:
						}
						line = nil
					case 0x03:
						goneErr = fmt.Errorf("authentication cancelled")
						return
					case 0x7f, 0x08:
						if len(line) > 0 {
							line = line[:len(line)-1]
							if echoAuth.Load() {
								writeTerm([]byte{0x08, ' ', 0x08})
							}
						}
					default:
						if b >= 32 {
							line = append(line, b)
							if echoAuth.Load() {
								writeTerm([]byte{b})
							}
						}
					}
				}
			}
		}
	}()

	prompt := &sshx.Prompt{
		Output: func(text string) {
			writeTerm([]byte(strings.ReplaceAll(text, "\n", "\r\n")))
		},
		Line: func(echo bool) (string, error) {
			echoAuth.Store(echo)
			defer echoAuth.Store(true)
			select {
			case line := <-lines:
				return line, nil
			case <-gone:
				return "", goneErr
			case <-time.After(2 * time.Minute):
				return "", fmt.Errorf("timed out waiting for authentication response")
			}
		},
		HostKey: func(info sshx.HostKeyInfo) (sshx.HostKeyDecision, error) {
			writeJSONLocked(map[string]any{
				"type":        "hostkey",
				"hostname":    info.Hostname,
				"port":        info.Port,
				"fingerprint": info.Fingerprint,
				"key_type":    info.KeyType,
				"status":      info.Status,
				"previous":    info.Previous,
			})
			select {
			case dec := <-hostKeys:
				return dec, nil
			case <-gone:
				return sshx.HostKeyDecision{}, goneErr
			case <-time.After(5 * time.Minute):
				return sshx.HostKeyDecision{}, fmt.Errorf("timed out waiting for host key confirmation")
			}
		},
	}

	dims.mu.Lock()
	startCols, startRows := dims.cols, dims.rows
	dims.mu.Unlock()
	var sess *sshx.Session
	var auditHost model.Host
	if tgt, ok := s.quick.get(hostID); ok {
		if tgt.Protocol != model.ProtocolSSH && tgt.Protocol != "" {
			writeTerm([]byte("host is not ssh\r\n"))
			return
		}
		auditHost = tgt.host()
		creds, credErr := s.quickCreds(tgt, box)
		if credErr != nil {
			writeTerm([]byte(credErr.Error() + "\r\n"))
			writeJSONLocked(map[string]any{"type": "error", "error": credErr.Error()})
			return
		}
		sess, err = sshx.ConnectJumped(s.d.Store, box, tgt.JumpHostID, hostID, tgt.Label, tgt.Hostname, tgt.Port, startCols, startRows, creds, prompt)
	} else {
		sess, err = sshx.Connect(s.d.Store, box, hostID, startCols, startRows, prompt)
		if err == nil {
			auditHost, _ = s.d.Store.GetHost(hostID)
			_ = s.d.Store.TouchHostConnected(hostID)
		}
	}
	if err != nil {
		writeTerm([]byte(err.Error() + "\r\n"))
		writeJSONLocked(map[string]any{"type": "error", "error": err.Error()})
		return
	}
	dims.mu.Lock()
	dims.sess = sess
	sshx.Resize(sess, dims.cols, dims.rows)
	dims.mu.Unlock()
	close(authDone)
	sess.ID = idgen.New()
	if st, _ := s.d.Store.LoadSettings(); st.AuditLogEnabled {
		if aid, err := s.d.Store.InsertAudit(auditHost); err == nil {
			sess.AuditID = aid
		}
	}
	s.d.Conns.Put(sess)
	defer func() {
		s.cancelTransfers(sess.ID)
		s.d.Conns.Pop(sess.ID)
		sess.Close()
		if sess.AuditID != 0 {
			_ = s.d.Store.FinishAudit(sess.AuditID, sess.Started)
		}
	}()

	writeJSONLocked(map[string]any{"type": "ready", "conn_id": sess.ID, "label": sess.Label})

	done := make(chan struct{})
	stopKeep := make(chan struct{})
	defer close(stopKeep)
	go func() {
		defer close(done)
		buf := make([]byte, 32*1024)
		for {
			n, err := sess.Stdout.Read(buf)
			if n > 0 {
				writeTerm(buf[:n])
			}
			if err != nil {
				return
			}
		}
	}()

	ticker := time.NewTicker(25 * time.Second)
	defer ticker.Stop()
	go func() {
		for {
			select {
			case <-done:
				return
			case <-stopKeep:
				return
			case <-ticker.C:
				writeJSONLocked(map[string]any{"type": "keepalive"})
			}
		}
	}()

	for {
		select {
		case <-gone:
			return
		case <-done:
			return
		case data := <-rawIn:
			if _, err := sess.Stdin.Write(data); err != nil {
				return
			}
		}
	}
}

func (s *Server) handleGuacWS(w http.ResponseWriter, r *http.Request) {
	if !s.wsAuth(r, "terminal:connect") {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	hdr := http.Header{}
	if p := r.Header.Get("Sec-Websocket-Protocol"); p != "" {
		hdr.Set("Sec-Websocket-Protocol", p)
	}
	conn, err := s.upgr.Upgrade(w, r, hdr)
	if err != nil {
		return
	}
	defer conn.Close()

	sendErr := func(msg string) {
		_ = conn.WriteMessage(websocket.TextMessage, guacx.ErrorInstruction(msg))
	}

	hostID := r.URL.Query().Get("host_id")
	if hostID == "" {
		sendErr("host_id required")
		return
	}
	box := s.d.Box()
	if box == nil {
		sendErr("vault locked")
		return
	}
	st, _ := s.d.Store.LoadSettings()
	if strings.TrimSpace(st.GuacdAddr) == "" {
		sendErr("guacd address is not configured")
		return
	}
	var params guacx.Params
	var auditHost model.Host
	if tgt, ok := s.quick.get(hostID); ok {
		if tgt.Protocol != model.ProtocolVNC && tgt.Protocol != model.ProtocolRDP {
			sendErr("host is not vnc/rdp")
			return
		}
		auditHost = tgt.host()
		creds, err := s.quickCreds(tgt, box)
		if err != nil {
			sendErr(err.Error())
			return
		}
		params = guacx.Params{
			GuacdAddr:  st.GuacdAddr,
			Protocol:   string(tgt.Protocol),
			Hostname:   tgt.Hostname,
			Port:       tgt.Port,
			Username:   creds.User,
			Password:   creds.Password,
			Domain:     creds.Domain,
			Width:      1920,
			Height:     1080,
			ColorDepth: 24,
		}
	} else {
		rec, creds, err := sshx.ResolveCreds(s.d.Store, box, hostID)
		if err != nil {
			sendErr(err.Error())
			return
		}
		proto := string(rec.Host.Protocol)
		if proto != "vnc" && proto != "rdp" {
			sendErr("host is not vnc/rdp")
			return
		}
		auditHost = rec.Host
		params = guacx.Params{
			GuacdAddr:  st.GuacdAddr,
			Protocol:   proto,
			Hostname:   rec.Host.Hostname,
			Port:       rec.Host.Port,
			Username:   creds.User,
			Password:   creds.Password,
			Domain:     creds.Domain,
			Width:      1920,
			Height:     1080,
			ColorDepth: 24,
		}
	}
	proto := params.Protocol
	t0 := time.Now()
	log.Printf("%s ws start host=%s %s:%d from %s", proto, hostID, params.Hostname, params.Port, reqIP(r))
	defer func() {
		log.Printf("%s ws end host=%s from %s after %s", proto, hostID, reqIP(r), time.Since(t0).Round(time.Millisecond))
	}()
	width := params.Width
	height := params.Height
	if n, _ := strconvAtoi(r.URL.Query().Get("width")); n >= 320 && n <= 7680 {
		width = n
	}
	if n, _ := strconvAtoi(r.URL.Query().Get("height")); n >= 240 && n <= 4320 {
		height = n
	}
	params.Width = width
	params.Height = height
	if proto == "rdp" {
		local := s.sharedFilesDir(st)
		if err := ensureSharedDir(local); err != nil {
			sendErr("shared files directory: " + err.Error())
			return
		}
		abs, err := filepath.Abs(local)
		if err != nil {
			sendErr("shared files directory: " + err.Error())
			return
		}
		repairSharedAccess(abs)
		params.EnableDrive = true
		params.DrivePath = s.rdpDrivePath(st)
		params.DriveName = "Vantage"
		params.ServerLayout = guacx.DetectServerLayout()
		if params.ServerLayout == "" {
			log.Printf("rdp keyboard: no local layout detected; guacd will use en-us-qwerty")
		} else {
			log.Printf("rdp keyboard: server-layout=%s", params.ServerLayout)
		}
		logSharedDrive(abs, params.DrivePath)
	}
	tunnel, err := guacx.Open(params)
	if err != nil {
		sendErr(err.Error())
		return
	}
	defer tunnel.Close()
	if !strings.HasPrefix(hostID, "q-") {
		_ = s.d.Store.TouchHostConnected(hostID)
	}
	if st.AuditLogEnabled {
		if aid, err := s.d.Store.InsertAudit(auditHost); err == nil {
			defer func() { _ = s.d.Store.FinishAudit(aid, t0) }()
		}
	}
	pipeGuac(conn, tunnel)
}

func pipeGuac(ws *websocket.Conn, tunnel guac.Tunnel) {
	writer := tunnel.AcquireWriter()
	reader := tunnel.AcquireReader()
	defer tunnel.ReleaseWriter()
	defer tunnel.ReleaseReader()

	done := make(chan struct{})
	go func() {
		defer close(done)
		defer ws.Close()
		buf := make([]byte, 0, guac.MaxGuacMessage*2)
		for {
			ins, err := reader.ReadSome()
			if err != nil {
				if err != io.EOF {
					_ = ws.WriteMessage(websocket.TextMessage, guacx.ErrorInstruction(err.Error()))
				}
				return
			}
			buf = append(buf[:0], ins...)
			if err := ws.WriteMessage(websocket.TextMessage, buf); err != nil {
				return
			}
		}
	}()
	for {
		_, data, err := ws.ReadMessage()
		if err != nil {
			return
		}
		if _, err := writer.Write(data); err != nil {
			return
		}
		select {
		case <-done:
			return
		default:
		}
	}
}

func (s *Server) handleSyncSnapshot(w http.ResponseWriter, r *http.Request) {
	// Secrets are re-encrypted in transit, which needs this replica's key.
	if s.d.Box() == nil {
		writeErr(w, http.StatusServiceUnavailable, "vault locked")
		return
	}
	start := time.Now()
	snap, err := s.d.Store.Snapshot()
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	if tags, err := s.d.Store.ListTagRecords(); err == nil {
		snap["tags"] = tags
	}
	s.rewriteSnapshotSecrets(snap, true)
	log.Printf("sync snapshot in %s", time.Since(start).Round(time.Millisecond))
	writeJSON(w, 200, snap)
}

func (s *Server) handleSyncChanges(w http.ResponseWriter, r *http.Request) {
	// Secrets are re-encrypted in transit, which needs this replica's key.
	if s.d.Box() == nil {
		writeErr(w, http.StatusServiceUnavailable, "vault locked")
		return
	}
	since, _ := strconvAtoi(r.URL.Query().Get("since"))
	start := time.Now()
	ops, head, err := s.d.Store.ChangesSinceLimit(int64(since), store.DefaultChangePage)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	out := make([]model.ChangeOp, 0, len(ops))
	for _, op := range ops {
		out = append(out, s.rewriteOpSecrets(op, true))
	}
	more := len(ops) == store.DefaultChangePage
	if d := time.Since(start); d > 200*time.Millisecond || len(out) > 50 {
		log.Printf("sync changes since=%d ops=%d head=%d more=%t in %s", since, len(out), head, more, d.Round(time.Millisecond))
	}
	writeJSON(w, 200, map[string]any{"ops": out, "head": head, "more": more})
}

func (s *Server) handleSyncPush(w http.ResponseWriter, r *http.Request) {
	// Secrets are re-encrypted in transit, which needs this replica's key.
	if s.d.Box() == nil {
		writeErr(w, http.StatusServiceUnavailable, "vault locked")
		return
	}
	var body struct {
		Ops []model.ChangeOp `json:"ops"`
	}
	if err := readJSON(r, &body); err != nil {
		writeErr(w, 400, "invalid json")
		return
	}
	for i := range body.Ops {
		body.Ops[i] = s.rewriteOpSecrets(body.Ops[i], false)
	}
	if err := s.d.Store.ApplyRemoteOps(body.Ops); err != nil {
		log.Printf("apply ops: %v", err)
		// The client keeps the batch and tries again.
		writeErr(w, http.StatusUnprocessableEntity, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}

func (s *Server) handleSyncWS(w http.ResponseWriter, r *http.Request) {
	if !s.wsAuth(r, "sync") {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	conn, err := s.upgr.Upgrade(w, r, nil)
	if err != nil {
		log.Printf("sync ws upgrade from %s: %v", reqIP(r), err)
		return
	}
	defer conn.Close()
	t0 := time.Now()
	log.Printf("sync ws start from %s", reqIP(r))
	defer func() {
		log.Printf("sync ws end from %s after %s", reqIP(r), time.Since(t0).Round(time.Millisecond))
	}()
	var last int64
	for {
		_, data, err := conn.ReadMessage()
		if err != nil {
			return
		}
		var msg struct {
			Type  string           `json:"type"`
			Since int64            `json:"since"`
			Ops   []model.ChangeOp `json:"ops"`
		}
		if json.Unmarshal(data, &msg) != nil {
			continue
		}
		switch msg.Type {
		case "hello":
			ops, head, err := s.d.Store.ChangesSinceLimit(msg.Since, store.DefaultChangePage)
			if err != nil {
				log.Printf("sync ws hello: %v", err)
				return
			}
			rewritten := make([]model.ChangeOp, 0, len(ops))
			for _, op := range ops {
				rewritten = append(rewritten, s.rewriteOpSecrets(op, true))
			}
			more := len(ops) == store.DefaultChangePage
			_ = conn.WriteJSON(map[string]any{"type": "ops", "ops": rewritten, "head": head, "more": more})
			last = head
		case "push":
			for i := range msg.Ops {
				msg.Ops[i] = s.rewriteOpSecrets(msg.Ops[i], false)
			}
			if err := s.d.Store.ApplyRemoteOps(msg.Ops); err != nil {
				log.Printf("apply ops: %v", err)
				_ = conn.WriteJSON(map[string]any{"type": "error", "error": err.Error()})
				break
			}
			_ = conn.WriteJSON(map[string]any{"type": "ack"})
		case "poll":
			ops, head, err := s.d.Store.ChangesSinceLimit(last, store.DefaultChangePage)
			if err != nil {
				log.Printf("sync ws poll: %v", err)
				return
			}
			if len(ops) == 0 {
				_ = conn.WriteJSON(map[string]any{"type": "idle", "head": head})
				last = head
				break
			}
			rewritten := make([]model.ChangeOp, 0, len(ops))
			for _, op := range ops {
				rewritten = append(rewritten, s.rewriteOpSecrets(op, true))
			}
			more := len(ops) == store.DefaultChangePage
			_ = conn.WriteJSON(map[string]any{"type": "ops", "ops": rewritten, "head": head, "more": more})
			last = head
		}
	}
}

func (s *Server) rewriteSnapshotSecrets(snap map[string]any, outbound bool) {
	syncx.RewriteSnapshot(s.d.Box(), snap, outbound)
}

func (s *Server) rewriteOpSecrets(op model.ChangeOp, outbound bool) model.ChangeOp {
	return syncx.RewriteOp(s.d.Box(), op, outbound)
}

func strconvAtoi(s string) (int, error) {
	n := 0
	for _, c := range s {
		if c < '0' || c > '9' {
			break
		}
		n = n*10 + int(c-'0')
	}
	return n, nil
}
