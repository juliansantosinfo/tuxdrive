package drive

import (
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net"
	"net/http"
	"path"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type simFile struct {
	meta    DriveFile
	content []byte
}

type simAccountState struct {
	email       string
	displayName string
	files       map[string]*simFile
	drives      map[string]SharedDrive
	changes     []simChange
	seq         int64
}

type simChange struct {
	seq     int64
	fileID  string
	removed bool
	snapshot DriveFile
}

// InjectChangeRequest matches POST /api/v1/simulator/inject-remote-change.
type InjectChangeRequest struct {
	AccountEmail    string `json:"accountEmail"`
	Section         string `json:"section"`
	SharedDriveName string `json:"sharedDriveName"`
	RemoteRelPath   string `json:"remoteRelPath"`
	Operation       string `json:"operation"`
	MimeType        string `json:"mimeType"`
	Content         string `json:"content"`
}

type simResumableSession struct {
	id           string
	accountEmail string
	isUpdate     bool
	fileID       string
	meta         uploadMeta
	buf          []byte
	totalSize    int64
}

// Simulator is an in-memory Google Drive REST API v3 server for deterministic local runs and E2E tests.
type Simulator struct {
	mu                sync.Mutex
	accounts          map[string]*simAccountState
	resumableSessions map[string]*simResumableSession
	idSeq             atomic.Int64
	srv               *http.Server
	ln                net.Listener
	Addr              string
}

// NewSimulator creates a new Local Drive v3 Simulator.
func NewSimulator() *Simulator {
	return &Simulator{
		accounts:          make(map[string]*simAccountState),
		resumableSessions: make(map[string]*simResumableSession),
	}
}

// Start listens on addr (e.g. "127.0.0.1:8385" or "127.0.0.1:0") and serves Drive v3 endpoints.
func (s *Simulator) Start(addr string) error {
	if addr == "" {
		addr = "127.0.0.1:8385"
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	s.ln = ln
	s.Addr = ln.Addr().String()

	mux := http.NewServeMux()
	mux.HandleFunc("/drive/v3/about", s.handleAbout)
	mux.HandleFunc("/drive/v3/files", s.handleFilesRoot)
	mux.HandleFunc("/drive/v3/files/", s.handleFilesByID)
	mux.HandleFunc("/upload/drive/v3/files", s.handleUploadNew)
	mux.HandleFunc("/upload/drive/v3/files/", s.handleUploadUpdate)
	mux.HandleFunc("/upload/drive/v3/resumable/", s.handleUploadResumable)
	mux.HandleFunc("/drive/v3/drives", s.handleDrives)
	mux.HandleFunc("/drive/v3/changes/startPageToken", s.handleStartPageToken)
	mux.HandleFunc("/drive/v3/changes", s.handleChanges)

	s.srv = &http.Server{
		Handler:           mux,
		ReadHeaderTimeout: 10 * time.Second,
	}
	go func() {
		_ = s.srv.Serve(ln)
	}()
	return nil
}

// Close shuts down the simulator HTTP server.
func (s *Simulator) Close() error {
	if s.srv != nil {
		return s.srv.Close()
	}
	return nil
}

// BaseURL returns the simulator's /drive/v3 base URL.
func (s *Simulator) BaseURL() string {
	return "http://" + s.Addr + "/drive/v3"
}

func (s *Simulator) nextID(prefix string) string {
	n := s.idSeq.Add(1)
	return fmt.Sprintf("%s_%d", prefix, n)
}

// EnsureAccount seeds a realistic initial Google Drive hierarchy for email if not already present.
func (s *Simulator) EnsureAccount(email, displayName string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ensureAccountLocked(email, displayName)
}

func (s *Simulator) ensureAccountLocked(email, displayName string) *simAccountState {
	if email == "" {
		email = "julian@simulador.local"
	}
	if acc, ok := s.accounts[email]; ok {
		if displayName != "" {
			acc.displayName = displayName
		}
		return acc
	}
	if displayName == "" {
		displayName = strings.Split(email, "@")[0]
	}
	acc := &simAccountState{
		email:       email,
		displayName: displayName,
		files:       make(map[string]*simFile),
		drives:      make(map[string]SharedDrive),
	}

	now := time.Now().UTC().Format(time.RFC3339)

	// Seed My Drive
	fldProjetos := s.seedFolder(acc, "sim_fld_projetos", "Projetos 2026", "root", "", false, now)
	s.seedFile(acc, "sim_file_readme", "README.md", fldProjetos.meta.ID, "", "text/markdown", []byte("# Projetos 2026\n\nSincronizado via TuxDrive.\n"), false, now)

	fldFin := s.seedFolder(acc, "sim_fld_financeiro", "Financeiro", "root", "", false, now)
	s.seedFile(acc, "sim_file_orcamento", "orcamento.xlsx", fldFin.meta.ID, "", MimeXlsx, []byte("Planilha Financeira Inicial v1\n"), false, now)

	s.seedGoogleDoc(acc, "sim_doc_ata", "Ata de Reunião", "root", "", MimeGoogleDoc, "Ata de Reunião Semanal\n- Status do TuxDrive\n", now)
	s.seedGoogleDoc(acc, "sim_sheet_q1", "Planejamento Q1", "root", "", MimeGoogleSheet, "Meta,Status\nSync 3-Vias,OK\n", now)

	// Seed Shared with me
	s.seedFile(acc, "sim_shared_manual", "Manual da Equipe.pdf", "", "", MimePDF, []byte("%PDF-1.4\n% TuxDrive Manual da Equipe\n"), true, now)
	fldDesign := s.seedFolder(acc, "sim_shared_design", "Design Assets", "", "", true, now)
	s.seedFile(acc, "sim_shared_logo", "logo-spec.txt", fldDesign.meta.ID, "", "text/plain", []byte("Paleta TuxDrive: #1E293B / #38BDF8\n"), true, now)

	// Seed Shared Drive
	drvID := "sim_drv_engenharia"
	acc.drives[drvID] = SharedDrive{ID: drvID, Name: "Engenharia"}
	s.seedFile(acc, "sim_drv_arch", "Arquitetura.md", drvID, drvID, "text/markdown", []byte("# Arquitetura Engenharia\n"), false, now)

	s.accounts[email] = acc
	return acc
}

func (s *Simulator) seedFolder(acc *simAccountState, idPrefix, name, parentID, driveID string, sharedWithMe bool, now string) *simFile {
	id := s.nextID(idPrefix)
	var parents []string
	if parentID != "" {
		parents = []string{parentID}
	}
	sf := &simFile{
		meta: DriveFile{
			ID:           id,
			Name:         name,
			MimeType:     MimeFolder,
			Parents:      parents,
			Version:      1,
			ModifiedTime: now,
			Shared:       sharedWithMe,
			SharedWithMe: sharedWithMe,
			DriveID:      driveID,
			WebViewLink:  "https://drive.google.com/drive/folders/" + id,
		},
	}
	acc.files[id] = sf
	return sf
}

func (s *Simulator) seedFile(acc *simAccountState, idPrefix, name, parentID, driveID, mimeType string, content []byte, sharedWithMe bool, now string) *simFile {
	id := s.nextID(idPrefix)
	var parents []string
	if parentID != "" {
		parents = []string{parentID}
	}
	sum := md5.Sum(content)
	sf := &simFile{
		meta: DriveFile{
			ID:           id,
			Name:         name,
			MimeType:     mimeType,
			Parents:      parents,
			MD5Checksum:  hex.EncodeToString(sum[:]),
			Size:         int64(len(content)),
			Version:      1,
			ModifiedTime: now,
			Shared:       sharedWithMe,
			SharedWithMe: sharedWithMe,
			DriveID:      driveID,
			WebViewLink:  "https://drive.google.com/file/d/" + id + "/view",
		},
		content: append([]byte(nil), content...),
	}
	acc.files[id] = sf
	return sf
}

func (s *Simulator) seedGoogleDoc(acc *simAccountState, idPrefix, name, parentID, driveID, mimeType, body, now string) *simFile {
	id := s.nextID(idPrefix)
	var parents []string
	if parentID != "" {
		parents = []string{parentID}
	}
	sf := &simFile{
		meta: DriveFile{
			ID:           id,
			Name:         name,
			MimeType:     mimeType,
			Parents:      parents,
			Version:      1,
			ModifiedTime: now,
			DriveID:      driveID,
			WebViewLink:  "https://docs.google.com/document/d/" + id + "/edit",
		},
		content: []byte(body),
	}
	acc.files[id] = sf
	return sf
}

func (s *Simulator) recordChange(acc *simAccountState, fileID string, removed bool, meta DriveFile) int64 {
	acc.seq++
	acc.changes = append(acc.changes, simChange{
		seq:      acc.seq,
		fileID:   fileID,
		removed:  removed,
		snapshot: meta,
	})
	return acc.seq
}

func (s *Simulator) accountFromReq(r *http.Request) *simAccountState {
	auth := strings.TrimSpace(r.Header.Get("Authorization"))
	email := "julian@simulador.local"
	if strings.HasPrefix(auth, "Bearer sim_") {
		email = strings.TrimPrefix(auth, "Bearer sim_")
	} else if q := r.URL.Query().Get("accountEmail"); q != "" {
		email = q
	}
	return s.ensureAccountLocked(email, "")
}

// InjectRemoteChange injects a simulated remote edit, creation, Google Doc, or trash event.
func (s *Simulator) InjectRemoteChange(req InjectChangeRequest) (driveFileID string, newToken string, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	acc := s.ensureAccountLocked(req.AccountEmail, "")
	now := time.Now().UTC().Format(time.RFC3339)

	section := req.Section
	if section == "" {
		section = "my_drive"
	}
	rel := strings.Trim(path.Clean("/"+strings.ReplaceAll(req.RemoteRelPath, "\\", "/")), "/")
	if rel == "" || rel == "." {
		return "", "", fmt.Errorf("invalid remoteRelPath")
	}
	parts := strings.Split(rel, "/")
	fileName := parts[len(parts)-1]
	dirParts := parts[:len(parts)-1]

	parentID := "root"
	driveID := ""
	sharedWithMe := false

	switch section {
	case "shared_with_me":
		parentID = ""
		sharedWithMe = true
	case "shared_drives":
		drvName := req.SharedDriveName
		if drvName == "" {
			drvName = "Engenharia"
		}
		var foundID string
		for id, d := range acc.drives {
			if strings.EqualFold(d.Name, drvName) {
				foundID = id
				break
			}
		}
		if foundID == "" {
			foundID = s.nextID("sim_drv")
			acc.drives[foundID] = SharedDrive{ID: foundID, Name: drvName}
		}
		driveID = foundID
		parentID = foundID
	}

	// Ensure intermediate folders exist
	for _, dp := range dirParts {
		existing := findChildByName(acc, parentID, dp, sharedWithMe && parentID == "")
		if existing != nil {
			parentID = existing.meta.ID
			continue
		}
		f := s.seedFolder(acc, "sim_fld", dp, parentID, driveID, sharedWithMe, now)
		s.recordChange(acc, f.meta.ID, false, f.meta)
		parentID = f.meta.ID
	}

	target := findChildByName(acc, parentID, fileName, sharedWithMe && parentID == "")

	switch req.Operation {
	case "trash":
		if target == nil {
			return "", strconv.FormatInt(acc.seq, 10), nil
		}
		target.meta.Trashed = true
		target.meta.Version++
		target.meta.ModifiedTime = now
		seq := s.recordChange(acc, target.meta.ID, false, target.meta)
		return target.meta.ID, strconv.FormatInt(seq, 10), nil

	case "create_google_doc":
		mt := req.MimeType
		if mt == "" {
			mt = MimeGoogleDoc
		}
		if target == nil {
			target = s.seedGoogleDoc(acc, "sim_gdoc", fileName, parentID, driveID, mt, req.Content, now)
		} else {
			target.content = []byte(req.Content)
			target.meta.Version++
			target.meta.ModifiedTime = now
		}
		seq := s.recordChange(acc, target.meta.ID, false, target.meta)
		return target.meta.ID, strconv.FormatInt(seq, 10), nil

	default: // "upsert"
		mt := req.MimeType
		if mt == "" {
			mt = "application/octet-stream"
		}
		data := []byte(req.Content)
		sum := md5.Sum(data)
		if target == nil {
			target = s.seedFile(acc, "sim_file", fileName, parentID, driveID, mt, data, sharedWithMe, now)
		} else {
			target.content = data
			target.meta.MimeType = mt
			target.meta.MD5Checksum = hex.EncodeToString(sum[:])
			target.meta.Size = int64(len(data))
			target.meta.Version++
			target.meta.ModifiedTime = now
			target.meta.Trashed = false
		}
		seq := s.recordChange(acc, target.meta.ID, false, target.meta)
		return target.meta.ID, strconv.FormatInt(seq, 10), nil
	}
}

func findChildByName(acc *simAccountState, parentID, name string, rootSharedWithMe bool) *simFile {
	for _, sf := range acc.files {
		if sf.meta.Trashed || sf.meta.Name != name {
			continue
		}
		if rootSharedWithMe {
			if sf.meta.SharedWithMe && len(sf.meta.Parents) == 0 {
				return sf
			}
			continue
		}
		for _, p := range sf.meta.Parents {
			if p == parentID {
				return sf
			}
		}
	}
	return nil
}

func (s *Simulator) handleAbout(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	acc := s.accountFromReq(r)
	var used int64
	for _, sf := range acc.files {
		if !sf.meta.Trashed {
			used += sf.meta.Size
		}
	}
	resp := map[string]any{
		"user": map[string]any{
			"displayName":  acc.displayName,
			"emailAddress": acc.email,
			"photoLink":    "",
		},
		"storageQuota": map[string]any{
			"usage": strconv.FormatInt(used, 10),
			"limit": "16106127360",
		},
	}
	s.mu.Unlock()
	writeSimJSON(w, http.StatusOK, resp)
}

func (s *Simulator) handleFilesRoot(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodPost {
		var body struct {
			Name     string   `json:"name"`
			MimeType string   `json:"mimeType"`
			Parents  []string `json:"parents"`
			DriveID  string   `json:"driveId"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeSimJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json"})
			return
		}
		s.mu.Lock()
		acc := s.accountFromReq(r)
		parentID := ""
		if len(body.Parents) > 0 {
			parentID = body.Parents[0]
		}
		now := time.Now().UTC().Format(time.RFC3339)
		sf := s.seedFolder(acc, "sim_fld", body.Name, parentID, body.DriveID, false, now)
		s.recordChange(acc, sf.meta.ID, false, sf.meta)
		out := toRawSimFile(sf.meta)
		s.mu.Unlock()
		writeSimJSON(w, http.StatusOK, out)
		return
	}

	q := r.URL.Query().Get("q")
	s.mu.Lock()
	acc := s.accountFromReq(r)
	var list []map[string]any
	for _, sf := range acc.files {
		if matchSimQuery(sf.meta, q) {
			list = append(list, toRawSimFile(sf.meta))
		}
	}
	s.mu.Unlock()
	if list == nil {
		list = []map[string]any{}
	}
	writeSimJSON(w, http.StatusOK, map[string]any{"files": list})
}

func matchSimQuery(f DriveFile, q string) bool {
	if q == "" {
		return !f.Trashed
	}
	if strings.Contains(q, "trashed = false") && f.Trashed {
		return false
	}
	if strings.Contains(q, "sharedWithMe = true") && !f.SharedWithMe {
		return false
	}
	if idx := strings.Index(q, "'"); idx >= 0 && strings.Contains(q, "in parents") {
		rest := q[idx+1:]
		if end := strings.Index(rest, "'"); end >= 0 {
			parent := rest[:end]
			found := false
			for _, p := range f.Parents {
				if p == parent {
					found = true
					break
				}
			}
			if !found {
				return false
			}
		}
	}
	return true
}

func (s *Simulator) handleFilesByID(w http.ResponseWriter, r *http.Request) {
	trimmed := strings.TrimPrefix(r.URL.Path, "/drive/v3/files/")
	if strings.HasSuffix(trimmed, "/export") {
		fileID := strings.TrimSuffix(trimmed, "/export")
		s.handleExport(w, r, fileID)
		return
	}
	fileID := strings.TrimSuffix(trimmed, "/")
	if fileID == "root" && r.Method == http.MethodGet {
		writeSimJSON(w, http.StatusOK, map[string]any{
			"id":       "root",
			"name":     "My Drive",
			"mimeType": MimeFolder,
		})
		return
	}

	s.mu.Lock()
	acc := s.accountFromReq(r)
	sf, ok := acc.files[fileID]
	if !ok {
		s.mu.Unlock()
		writeSimJSON(w, http.StatusNotFound, map[string]any{"error": "not found"})
		return
	}

	switch r.Method {
	case http.MethodGet:
		if r.URL.Query().Get("alt") == "media" {
			data := append([]byte(nil), sf.content...)
			mt := sf.meta.MimeType
			s.mu.Unlock()
			w.Header().Set("Content-Type", mt)
			_, _ = w.Write(data)
			return
		}
		out := toRawSimFile(sf.meta)
		s.mu.Unlock()
		writeSimJSON(w, http.StatusOK, out)
		return

	case http.MethodPatch:
		var patch struct {
			Trashed *bool  `json:"trashed"`
			Name    string `json:"name"`
		}
		if err := json.NewDecoder(r.Body).Decode(&patch); err != nil {
			s.mu.Unlock()
			writeSimJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json"})
			return
		}
		if patch.Trashed != nil {
			sf.meta.Trashed = *patch.Trashed
		}
		if patch.Name != "" {
			sf.meta.Name = patch.Name
		}
		sf.meta.Version++
		sf.meta.ModifiedTime = time.Now().UTC().Format(time.RFC3339)
		s.recordChange(acc, sf.meta.ID, false, sf.meta)
		out := toRawSimFile(sf.meta)
		s.mu.Unlock()
		writeSimJSON(w, http.StatusOK, out)
		return
	}

	s.mu.Unlock()
	w.WriteHeader(http.StatusMethodNotAllowed)
}

func (s *Simulator) handleExport(w http.ResponseWriter, r *http.Request, fileID string) {
	exportMime := r.URL.Query().Get("mimeType")
	s.mu.Lock()
	acc := s.accountFromReq(r)
	sf, ok := acc.files[fileID]
	if !ok {
		s.mu.Unlock()
		writeSimJSON(w, http.StatusNotFound, map[string]any{"error": "not found"})
		return
	}
	name := sf.meta.Name
	body := append([]byte(nil), sf.content...)
	s.mu.Unlock()

	if exportMime == "" {
		exportMime = MimePDF
	}
	w.Header().Set("Content-Type", exportMime)
	_, _ = fmt.Fprintf(w, "[TuxDrive Export (%s) - %s]\n%s", exportMime, name, string(body))
}

func (s *Simulator) handleUploadNew(w http.ResponseWriter, r *http.Request) {
	if r.URL.Query().Get("uploadType") == "resumable" {
		s.startResumableSession(w, r, false, "")
		return
	}
	meta, data, err := parseMultipartUpload(r)
	if err != nil {
		writeSimJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	s.mu.Lock()
	acc := s.accountFromReq(r)
	out := s.commitUploadedNewFile(acc, meta, data)
	s.mu.Unlock()
	writeSimJSON(w, http.StatusOK, out)
}

func (s *Simulator) handleUploadUpdate(w http.ResponseWriter, r *http.Request) {
	fileID := strings.TrimPrefix(r.URL.Path, "/upload/drive/v3/files/")
	if r.URL.Query().Get("uploadType") == "resumable" {
		s.startResumableSession(w, r, true, fileID)
		return
	}
	meta, data, err := parseMultipartUpload(r)
	if err != nil {
		writeSimJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	s.mu.Lock()
	acc := s.accountFromReq(r)
	out, ok := s.commitUploadedFileUpdate(acc, fileID, meta, data)
	s.mu.Unlock()
	if !ok {
		writeSimJSON(w, http.StatusNotFound, map[string]any{"error": "not found"})
		return
	}
	writeSimJSON(w, http.StatusOK, out)
}

func (s *Simulator) commitUploadedNewFile(acc *simAccountState, meta uploadMeta, data []byte) map[string]any {
	parentID := "root"
	if len(meta.Parents) > 0 {
		parentID = meta.Parents[0]
	}
	now := time.Now().UTC().Format(time.RFC3339)
	sf := s.seedFile(acc, "sim_file", meta.Name, parentID, meta.DriveID, meta.MimeType, data, false, now)
	s.recordChange(acc, sf.meta.ID, false, sf.meta)
	return toRawSimFile(sf.meta)
}

func (s *Simulator) commitUploadedFileUpdate(acc *simAccountState, fileID string, meta uploadMeta, data []byte) (map[string]any, bool) {
	sf, ok := acc.files[fileID]
	if !ok {
		return nil, false
	}
	if meta.Name != "" {
		sf.meta.Name = meta.Name
	}
	if meta.MimeType != "" {
		sf.meta.MimeType = meta.MimeType
	}
	sum := md5.Sum(data)
	sf.content = data
	sf.meta.MD5Checksum = hex.EncodeToString(sum[:])
	sf.meta.Size = int64(len(data))
	sf.meta.Version++
	sf.meta.ModifiedTime = time.Now().UTC().Format(time.RFC3339)
	sf.meta.Trashed = false
	s.recordChange(acc, sf.meta.ID, false, sf.meta)
	return toRawSimFile(sf.meta), true
}

const (
	maxSimMetaBytes  = int64(1 << 20)  // 1 MiB
	maxSimChunkBytes = int64(16 << 20) // 16 MiB
	maxSimFileBytes  = int64(64 << 20) // 64 MiB
)

func (s *Simulator) startResumableSession(w http.ResponseWriter, r *http.Request, isUpdate bool, fileID string) {
	var meta uploadMeta
	if r.Body != nil {
		limited := http.MaxBytesReader(w, r.Body, maxSimMetaBytes)
		if err := json.NewDecoder(limited).Decode(&meta); err != nil && err != io.EOF {
			writeSimJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid metadata JSON: " + err.Error()})
			return
		}
	}
	totalSize := int64(-1)
	if cl := strings.TrimSpace(r.Header.Get("X-Upload-Content-Length")); cl != "" {
		if parsed, err := strconv.ParseInt(cl, 10, 64); err == nil && parsed >= 0 {
			if parsed > maxSimFileBytes {
				writeSimJSON(w, http.StatusRequestEntityTooLarge, map[string]any{"error": "file exceeds simulator limit"})
				return
			}
			totalSize = parsed
		}
	}

	s.mu.Lock()
	acc := s.accountFromReq(r)
	if isUpdate {
		if _, ok := acc.files[fileID]; !ok {
			s.mu.Unlock()
			writeSimJSON(w, http.StatusNotFound, map[string]any{"error": "not found"})
			return
		}
	}
	if s.resumableSessions == nil {
		s.resumableSessions = make(map[string]*simResumableSession)
	}
	sessID := fmt.Sprintf("sess_%d", s.idSeq.Add(1))
	s.resumableSessions[sessID] = &simResumableSession{
		id:           sessID,
		accountEmail: acc.email,
		isUpdate:     isUpdate,
		fileID:       fileID,
		meta:         meta,
		totalSize:    totalSize,
	}
	s.mu.Unlock()

	w.Header().Set("Location", "/upload/drive/v3/resumable/"+sessID)
	w.WriteHeader(http.StatusOK)
}

func (s *Simulator) handleUploadResumable(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPut {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	sessID := strings.TrimPrefix(r.URL.Path, "/upload/drive/v3/resumable/")
	cr := strings.TrimSpace(r.Header.Get("Content-Range"))

	s.mu.Lock()
	acc := s.accountFromReq(r)
	sess, ok := s.resumableSessions[sessID]
	if !ok {
		s.mu.Unlock()
		writeSimJSON(w, http.StatusNotFound, map[string]any{"error": "upload session not found"})
		return
	}
	if sess.accountEmail != acc.email {
		s.mu.Unlock()
		writeSimJSON(w, http.StatusForbidden, map[string]any{"error": "upload session belongs to another account"})
		return
	}

	if strings.HasPrefix(cr, "bytes */") {
		totalStr := strings.TrimPrefix(cr, "bytes */")
		if totalStr != "*" {
			if total, err := strconv.ParseInt(totalStr, 10, 64); err == nil && total == int64(len(sess.buf)) {
				var out map[string]any
				found := true
				if sess.isUpdate {
					out, found = s.commitUploadedFileUpdate(acc, sess.fileID, sess.meta, sess.buf)
				} else {
					out = s.commitUploadedNewFile(acc, sess.meta, sess.buf)
				}
				delete(s.resumableSessions, sessID)
				s.mu.Unlock()
				if !found {
					writeSimJSON(w, http.StatusNotFound, map[string]any{"error": "not found"})
					return
				}
				writeSimJSON(w, http.StatusOK, out)
				return
			}
		}
		if len(sess.buf) > 0 {
			w.Header().Set("Range", fmt.Sprintf("bytes=0-%d", len(sess.buf)-1))
		}
		s.mu.Unlock()
		w.WriteHeader(http.StatusPermanentRedirect)
		return
	}
	s.mu.Unlock()

	chunkData, err := io.ReadAll(io.LimitReader(r.Body, maxSimChunkBytes+1))
	if err != nil {
		writeSimJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	if int64(len(chunkData)) > maxSimChunkBytes {
		writeSimJSON(w, http.StatusRequestEntityTooLarge, map[string]any{"error": "chunk exceeds simulator limit"})
		return
	}

	start, end, total, hasTotal, okCR := parseContentRangeHeader(cr)
	if !okCR {
		writeSimJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid or missing Content-Range"})
		return
	}
	if end-start+1 != int64(len(chunkData)) {
		writeSimJSON(w, http.StatusBadRequest, map[string]any{"error": "Content-Range length mismatch"})
		return
	}

	s.mu.Lock()
	acc = s.accountFromReq(r)
	sess, ok = s.resumableSessions[sessID]
	if !ok {
		s.mu.Unlock()
		writeSimJSON(w, http.StatusNotFound, map[string]any{"error": "upload session not found"})
		return
	}
	if sess.accountEmail != acc.email {
		s.mu.Unlock()
		writeSimJSON(w, http.StatusForbidden, map[string]any{"error": "upload session belongs to another account"})
		return
	}
	if start > int64(len(sess.buf)) {
		s.mu.Unlock()
		writeSimJSON(w, http.StatusBadRequest, map[string]any{"error": "out-of-order chunk offset"})
		return
	}
	if start+int64(len(chunkData)) > maxSimFileBytes {
		s.mu.Unlock()
		writeSimJSON(w, http.StatusRequestEntityTooLarge, map[string]any{"error": "accumulated upload exceeds simulator limit"})
		return
	}

	overlap := int64(len(sess.buf)) - start
	if overlap < int64(len(chunkData)) {
		sess.buf = append(sess.buf, chunkData[overlap:]...)
	}
	if hasTotal {
		sess.totalSize = total
	}

	if sess.totalSize >= 0 && int64(len(sess.buf)) >= sess.totalSize {
		var out map[string]any
		found := true
		if sess.isUpdate {
			out, found = s.commitUploadedFileUpdate(acc, sess.fileID, sess.meta, sess.buf)
		} else {
			out = s.commitUploadedNewFile(acc, sess.meta, sess.buf)
		}
		delete(s.resumableSessions, sessID)
		s.mu.Unlock()
		if !found {
			writeSimJSON(w, http.StatusNotFound, map[string]any{"error": "not found"})
			return
		}
		writeSimJSON(w, http.StatusOK, out)
		return
	}

	if len(sess.buf) > 0 {
		w.Header().Set("Range", fmt.Sprintf("bytes=0-%d", len(sess.buf)-1))
	}
	s.mu.Unlock()
	w.WriteHeader(http.StatusPermanentRedirect)
}

func parseContentRangeHeader(hdr string) (start, end, total int64, hasTotal, ok bool) {
	hdr = strings.TrimSpace(hdr)
	if !strings.HasPrefix(hdr, "bytes ") {
		return 0, 0, 0, false, false
	}
	rest := strings.TrimPrefix(hdr, "bytes ")
	slashParts := strings.SplitN(rest, "/", 2)
	if len(slashParts) != 2 {
		return 0, 0, 0, false, false
	}
	dashParts := strings.SplitN(slashParts[0], "-", 2)
	if len(dashParts) != 2 {
		return 0, 0, 0, false, false
	}
	sVal, err1 := strconv.ParseInt(strings.TrimSpace(dashParts[0]), 10, 64)
	eVal, err2 := strconv.ParseInt(strings.TrimSpace(dashParts[1]), 10, 64)
	if err1 != nil || err2 != nil || sVal < 0 || eVal < sVal {
		return 0, 0, 0, false, false
	}
	if slashParts[1] != "*" {
		tVal, err3 := strconv.ParseInt(strings.TrimSpace(slashParts[1]), 10, 64)
		if err3 != nil || tVal < 0 {
			return 0, 0, 0, false, false
		}
		return sVal, eVal, tVal, true, true
	}
	return sVal, eVal, 0, false, true
}

type uploadMeta struct {
	Name     string   `json:"name"`
	MimeType string   `json:"mimeType"`
	Parents  []string `json:"parents"`
	DriveID  string   `json:"driveId"`
}

func parseMultipartUpload(r *http.Request) (uploadMeta, []byte, error) {
	ct := r.Header.Get("Content-Type")
	_, params, err := mime.ParseMediaType(ct)
	if err != nil {
		return uploadMeta{}, nil, err
	}
	mr := multipart.NewReader(r.Body, params["boundary"])
	var meta uploadMeta
	var data []byte
	idx := 0
	for {
		p, err := mr.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			return uploadMeta{}, nil, err
		}
		b, err := io.ReadAll(p)
		if err != nil {
			return uploadMeta{}, nil, err
		}
		if idx == 0 {
			_ = json.Unmarshal(b, &meta)
		} else {
			data = b
		}
		idx++
	}
	return meta, data, nil
}

func (s *Simulator) handleDrives(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	acc := s.accountFromReq(r)
	var drives []SharedDrive
	for _, d := range acc.drives {
		drives = append(drives, d)
	}
	s.mu.Unlock()
	if drives == nil {
		drives = []SharedDrive{}
	}
	writeSimJSON(w, http.StatusOK, map[string]any{"drives": drives})
}

func (s *Simulator) handleStartPageToken(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	acc := s.accountFromReq(r)
	tok := strconv.FormatInt(acc.seq+1, 10)
	s.mu.Unlock()
	writeSimJSON(w, http.StatusOK, map[string]any{"startPageToken": tok})
}

func (s *Simulator) handleChanges(w http.ResponseWriter, r *http.Request) {
	tokStr := r.URL.Query().Get("pageToken")
	sinceSeq, _ := strconv.ParseInt(tokStr, 10, 64)

	s.mu.Lock()
	acc := s.accountFromReq(r)
	var out []map[string]any
	for _, ch := range acc.changes {
		if ch.seq >= sinceSeq {
			snap := ch.snapshot
			out = append(out, map[string]any{
				"fileId":  ch.fileID,
				"removed": ch.removed,
				"file":    toRawSimFile(snap),
			})
		}
	}
	newTok := strconv.FormatInt(acc.seq+1, 10)
	s.mu.Unlock()
	if out == nil {
		out = []map[string]any{}
	}
	writeSimJSON(w, http.StatusOK, map[string]any{
		"newStartPageToken": newTok,
		"changes":           out,
	})
}

func toRawSimFile(f DriveFile) map[string]any {
	m := map[string]any{
		"id":           f.ID,
		"name":         f.Name,
		"mimeType":     f.MimeType,
		"parents":      f.Parents,
		"md5Checksum":  f.MD5Checksum,
		"size":         strconv.FormatInt(f.Size, 10),
		"version":      strconv.FormatInt(f.Version, 10),
		"modifiedTime": f.ModifiedTime,
		"trashed":      f.Trashed,
		"shared":       f.Shared,
		"driveId":      f.DriveID,
		"webViewLink":  f.WebViewLink,
	}
	if f.SharedWithMe {
		m["sharedWithMeTime"] = f.ModifiedTime
	}
	return m
}

func writeSimJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}
