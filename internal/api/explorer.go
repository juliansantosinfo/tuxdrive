package api

import (
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/tuxdrive/tuxdrive/internal/drive"
	"github.com/tuxdrive/tuxdrive/internal/store"
	"github.com/tuxdrive/tuxdrive/internal/syncer"
)

func validateItemName(name string) error {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" {
		return errors.New("nome não pode ser vazio")
	}
	if len(trimmed) > 255 {
		return errors.New("nome excede 255 bytes")
	}
	if trimmed == "." || trimmed == ".." {
		return errors.New("nome inválido")
	}
	if strings.ContainsAny(trimmed, "/\\") || strings.ContainsRune(trimmed, '\x00') {
		return errors.New("nome contém caracteres inválidos")
	}
	return nil
}

func sectionRootLabel(section string) string {
	switch section {
	case "shared_with_me":
		return syncer.SectionSharedWithMe
	case "shared_drives":
		return syncer.SectionSharedDrives
	default:
		return syncer.SectionMyDrive
	}
}

func (s *Server) resolveItemRelPath(accountID, section, parentID, itemName string) string {
	if parentID != "" && parentID != "root" {
		if pItem, err := s.Engine.Store.GetSyncItemByDriveID(accountID, parentID); err == nil && pItem.LocalRelPath != "" {
			return filepath.ToSlash(filepath.Join(pItem.LocalRelPath, itemName))
		}
	}
	return filepath.ToSlash(filepath.Join(sectionRootLabel(section), itemName))
}

func (s *Server) handleAccountSearch(w http.ResponseWriter, r *http.Request, accountID string) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "Use GET.")
		return
	}
	if _, err := s.Engine.Store.GetAccount(accountID); err != nil {
		handleDBErr(w, err)
		return
	}

	q := strings.TrimSpace(r.URL.Query().Get("q"))
	section := strings.TrimSpace(r.URL.Query().Get("section"))
	switch section {
	case "", "my_drive", "shared_with_me", "shared_drives":
	default:
		writeError(w, http.StatusBadRequest, "INVALID_SECTION", "section inválida.")
		return
	}

	limit := 50
	if rawLimit := strings.TrimSpace(r.URL.Query().Get("limit")); rawLimit != "" {
		parsed, err := strconv.Atoi(rawLimit)
		if err != nil || parsed < 1 || parsed > 200 {
			writeError(w, http.StatusBadRequest, "INVALID_LIMIT", "limit deve estar entre 1 e 200.")
			return
		}
		limit = parsed
	}

	fetchLimit := limit + 1
	if fetchLimit > 200 {
		fetchLimit = 200
	}
	rows, err := s.Engine.Store.SearchSyncItems(accountID, q, section, fetchLimit)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "DB_ERROR", err.Error())
		return
	}

	truncated := false
	if len(rows) > limit {
		truncated = true
		rows = rows[:limit]
	}

	items := make([]syncer.TreeItem, 0, len(rows))
	for _, it := range rows {
		parentID := it.ParentDriveID
		if parentID == "" {
			parentID = "root"
		}
		items = append(items, syncer.TreeItem{
			DriveFileID:  it.DriveFileID,
			ParentID:     parentID,
			Section:      it.Section,
			Name:         it.RemoteName,
			MimeType:     it.MimeType,
			IsFolder:     it.IsFolder,
			IsGoogleDoc:  it.IsGoogleDoc,
			SizeBytes:    it.BaselineLocalSize,
			ModifiedTime: it.BaselineRemoteMtime,
			WebViewLink:  it.WebViewLink,
			Selected:     true,
			SyncState:    it.SyncState,
			LocalRelPath: it.LocalRelPath,
		})
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"query":     q,
		"section":   section,
		"items":     items,
		"truncated": truncated,
	})
}

func (s *Server) handleAccountCreateFolder(w http.ResponseWriter, r *http.Request, accountID string) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "Use POST.")
		return
	}
	acc, err := s.Engine.Store.GetAccount(accountID)
	if err != nil {
		handleDBErr(w, err)
		return
	}

	var req struct {
		Section  string `json:"section"`
		ParentID string `json:"parentId"`
		Name     string `json:"name"`
		DriveID  string `json:"driveId"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "INVALID_JSON", "JSON inválido.")
		return
	}
	if err := validateItemName(req.Name); err != nil {
		writeError(w, http.StatusBadRequest, "INVALID_NAME", err.Error())
		return
	}
	name := strings.TrimSpace(req.Name)
	section := strings.TrimSpace(req.Section)
	if section == "" {
		section = "my_drive"
	}
	parentID := strings.TrimSpace(req.ParentID)
	if parentID == "" {
		parentID = "root"
	}

	client, err := s.Engine.ClientForAccount(acc)
	if err != nil {
		writeError(w, http.StatusBadRequest, "CLIENT_ERROR", err.Error())
		return
	}
	created, err := client.CreateFolder(r.Context(), name, parentID, strings.TrimSpace(req.DriveID))
	if err != nil {
		writeError(w, http.StatusBadGateway, "DRIVE_ERROR", err.Error())
		return
	}

	relPath := s.resolveItemRelPath(accountID, section, parentID, name)
	_ = s.Engine.Store.UpsertSyncItem(store.SyncItem{
		AccountID:             accountID,
		Section:               section,
		SharedDriveID:         strings.TrimSpace(req.DriveID),
		DriveFileID:           created.ID,
		ParentDriveID:         parentID,
		LocalRelPath:          relPath,
		RemoteName:            created.Name,
		MimeType:              created.MimeType,
		WebViewLink:           created.WebViewLink,
		IsFolder:              true,
		BaselineRemoteVersion: created.Version,
		BaselineRemoteMtime:   created.ModifiedTime,
		SyncState:             "synced",
	})

	item := syncer.TreeItem{
		DriveFileID:  created.ID,
		ParentID:     parentID,
		Section:      section,
		Name:         created.Name,
		MimeType:     created.MimeType,
		IsFolder:     true,
		ModifiedTime: created.ModifiedTime,
		WebViewLink:  created.WebViewLink,
		Selected:     true,
		SyncState:    "synced",
		LocalRelPath: relPath,
	}
	writeJSON(w, http.StatusCreated, map[string]any{"item": item})
}

func (s *Server) handleAccountFileUpload(w http.ResponseWriter, r *http.Request, accountID string) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "Use POST.")
		return
	}
	acc, err := s.Engine.Store.GetAccount(accountID)
	if err != nil {
		handleDBErr(w, err)
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, 512<<20)
	mr, err := r.MultipartReader()
	if err != nil {
		writeError(w, http.StatusBadRequest, "INVALID_MULTIPART", "Requisição multipart/form-data inválida.")
		return
	}

	section := "my_drive"
	parentID := "root"
	driveID := ""
	var created drive.DriveFile
	var uploadedName string
	uploaded := false

	for {
		part, err := mr.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			writeError(w, http.StatusBadRequest, "INVALID_MULTIPART", err.Error())
			return
		}

		switch part.FormName() {
		case "section":
			b, _ := io.ReadAll(io.LimitReader(part, 4096))
			_ = part.Close()
			if v := strings.TrimSpace(string(b)); v != "" {
				section = v
			}
		case "parentId":
			b, _ := io.ReadAll(io.LimitReader(part, 4096))
			_ = part.Close()
			if v := strings.TrimSpace(string(b)); v != "" {
				parentID = v
			}
		case "driveId":
			b, _ := io.ReadAll(io.LimitReader(part, 4096))
			_ = part.Close()
			driveID = strings.TrimSpace(string(b))
		case "file":
			rawName := strings.TrimSpace(part.FileName())
			if rawName == "" || strings.ContainsAny(rawName, "/\\") || strings.ContainsRune(rawName, '\x00') {
				_ = part.Close()
				writeError(w, http.StatusBadRequest, "INVALID_NAME", "Nome de arquivo inválido.")
				return
			}
			baseName := filepath.Base(rawName)
			if err := validateItemName(baseName); err != nil {
				_ = part.Close()
				writeError(w, http.StatusBadRequest, "INVALID_NAME", err.Error())
				return
			}

			mt := strings.TrimSpace(part.Header.Get("Content-Type"))
			if mt == "" {
				mt = mime.TypeByExtension(filepath.Ext(baseName))
			}
			if mt == "" {
				mt = "application/octet-stream"
			}

			client, err := s.Engine.ClientForAccount(acc)
			if err != nil {
				_ = part.Close()
				writeError(w, http.StatusBadRequest, "CLIENT_ERROR", err.Error())
				return
			}
			created, err = client.UploadNewFile(r.Context(), baseName, parentID, driveID, mt, part)
			_ = part.Close()
			if err != nil {
				writeError(w, http.StatusBadGateway, "UPLOAD_ERROR", err.Error())
				return
			}
			uploadedName = baseName
			uploaded = true
		default:
			_ = part.Close()
		}
		if uploaded {
			break
		}
	}

	if !uploaded {
		writeError(w, http.StatusBadRequest, "MISSING_FILE", "Campo 'file' é obrigatório.")
		return
	}

	relPath := s.resolveItemRelPath(accountID, section, parentID, uploadedName)
	_ = s.Engine.Store.UpsertSyncItem(store.SyncItem{
		AccountID:             accountID,
		Section:               section,
		SharedDriveID:         driveID,
		DriveFileID:           created.ID,
		ParentDriveID:         parentID,
		LocalRelPath:          relPath,
		RemoteName:            created.Name,
		MimeType:              created.MimeType,
		WebViewLink:           created.WebViewLink,
		IsFolder:              false,
		BaselineMD5:           created.MD5Checksum,
		BaselineLocalSize:     created.Size,
		BaselineRemoteVersion: created.Version,
		BaselineRemoteMtime:   created.ModifiedTime,
		SyncState:             "synced",
	})
	_, _ = s.Engine.Store.AddActivity(store.ActivityEntry{
		AccountID:        accountID,
		Action:           "upload",
		Severity:         "success",
		ItemPath:         relPath,
		Message:          "Arquivo enviado via explorador web",
		BytesTransferred: created.Size,
	})

	item := syncer.TreeItem{
		DriveFileID:  created.ID,
		ParentID:     parentID,
		Section:      section,
		Name:         created.Name,
		MimeType:     created.MimeType,
		IsFolder:     false,
		SizeBytes:    created.Size,
		ModifiedTime: created.ModifiedTime,
		WebViewLink:  created.WebViewLink,
		Selected:     true,
		SyncState:    "synced",
		LocalRelPath: relPath,
	}
	writeJSON(w, http.StatusCreated, map[string]any{"item": item})
}

func (s *Server) handleAccountFileDelete(w http.ResponseWriter, r *http.Request, accountID, driveFileID string) {
	if r.Method != http.MethodDelete {
		writeError(w, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "Use DELETE.")
		return
	}
	driveFileID = strings.TrimSpace(driveFileID)
	if driveFileID == "" || driveFileID == "root" {
		writeError(w, http.StatusBadRequest, "INVALID_FILE_ID", "driveFileId inválido.")
		return
	}
	acc, err := s.Engine.Store.GetAccount(accountID)
	if err != nil {
		handleDBErr(w, err)
		return
	}
	client, err := s.Engine.ClientForAccount(acc)
	if err != nil {
		writeError(w, http.StatusBadRequest, "CLIENT_ERROR", err.Error())
		return
	}
	if err := client.TrashFile(r.Context(), driveFileID); err != nil {
		writeError(w, http.StatusBadGateway, "DRIVE_ERROR", err.Error())
		return
	}

	itemPath := driveFileID
	if it, itemErr := s.Engine.Store.GetSyncItemByDriveID(accountID, driveFileID); itemErr == nil {
		itemPath = it.LocalRelPath
		if it.LocalRelPath != "" {
			_ = s.Engine.MoveToLocalTrash(acc, it.LocalRelPath)
		}
		_ = s.Engine.Store.DeleteSyncItem(accountID, driveFileID)
	}
	_, _ = s.Engine.Store.AddActivity(store.ActivityEntry{
		AccountID: accountID,
		Action:    "delete_remote_trash",
		Severity:  "info",
		ItemPath:  itemPath,
		Message:   "Movido para a Lixeira do Google Drive",
	})

	writeJSON(w, http.StatusOK, map[string]any{
		"trashed":     true,
		"driveFileId": driveFileID,
	})
}
