package drive

import (
	"context"
	"io"
	"strings"
)

const (
	MimeFolder       = "application/vnd.google-apps.folder"
	MimeGoogleDoc    = "application/vnd.google-apps.document"
	MimeGoogleSheet  = "application/vnd.google-apps.spreadsheet"
	MimeGoogleSlides = "application/vnd.google-apps.presentation"

	MimeDocx = "application/vnd.openxmlformats-officedocument.wordprocessingml.document"
	MimeXlsx = "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"
	MimePptx = "application/vnd.openxmlformats-officedocument.presentationml.presentation"
	MimePDF  = "application/pdf"
)

// IsGoogleNativeDoc reports whether mimeType is a Google Docs/Sheets/Slides native document.
func IsGoogleNativeDoc(mimeType string) bool {
	switch mimeType {
	case MimeGoogleDoc, MimeGoogleSheet, MimeGoogleSlides:
		return true
	default:
		return false
	}
}

// ShortcutExt returns the shortcut extension for a Google native document.
func ShortcutExt(mimeType string) string {
	switch mimeType {
	case MimeGoogleDoc:
		return ".gdoc"
	case MimeGoogleSheet:
		return ".gsheet"
	case MimeGoogleSlides:
		return ".gslides"
	default:
		return ".gdoc"
	}
}

// ExportTarget returns the export MIME type and file extension for googleDocsMode ("export_office" or "export_pdf").
func ExportTarget(srcMime, mode string) (exportMime, ext string) {
	if mode == "export_pdf" {
		return MimePDF, ".pdf"
	}
	switch srcMime {
	case MimeGoogleDoc:
		return MimeDocx, ".docx"
	case MimeGoogleSheet:
		return MimeXlsx, ".xlsx"
	case MimeGoogleSlides:
		return MimePptx, ".pptx"
	default:
		return MimePDF, ".pdf"
	}
}

// SanitizeName strips path separators, null bytes, and traversal segments from a remote name.
func SanitizeName(name string) string {
	name = strings.ReplaceAll(name, "\x00", "")
	name = strings.ReplaceAll(name, "/", "_")
	name = strings.ReplaceAll(name, "\\", "_")
	name = strings.TrimSpace(name)
	if name == "" || name == "." || name == ".." {
		return "unnamed"
	}
	return name
}

// AboutInfo holds user profile and quota information from /about.
type AboutInfo struct {
	Email                 string
	DisplayName           string
	AvatarURL             string
	QuotaUsedBytes        int64
	QuotaUsedInDriveBytes int64
	QuotaTotalBytes       int64
}

// DriveFile represents a Google Drive v3 file or folder resource.
type DriveFile struct {
	ID           string   `json:"id"`
	Name         string   `json:"name"`
	MimeType     string   `json:"mimeType"`
	Parents      []string `json:"parents,omitempty"`
	MD5Checksum  string   `json:"md5Checksum,omitempty"`
	Size         int64    `json:"size,string,omitempty"`
	Version      int64    `json:"version,string,omitempty"`
	ModifiedTime string   `json:"modifiedTime,omitempty"`
	Trashed      bool     `json:"trashed,omitempty"`
	Shared       bool     `json:"shared,omitempty"`
	SharedWithMe bool     `json:"sharedWithMeTimePresent,omitempty"`
	DriveID      string   `json:"driveId,omitempty"`
	WebViewLink  string   `json:"webViewLink,omitempty"`
}

// SharedDrive represents a Google Workspace Shared Drive.
type SharedDrive struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// ChangeItem represents an entry returned by changes.list.
type ChangeItem struct {
	FileID  string     `json:"fileId"`
	Removed bool       `json:"removed"`
	File    *DriveFile `json:"file,omitempty"`
}

// ChangesPage holds a page of changes and the next/new start page token.
type ChangesPage struct {
	Changes           []ChangeItem
	NextPageToken     string
	NewStartPageToken string
}

// Client abstracts Google Drive REST API v3 and the Local Drive Simulator.
type Client interface {
	About(ctx context.Context) (AboutInfo, error)
	ListFiles(ctx context.Context, query string, pageSize int) ([]DriveFile, error)
	ListSharedDrives(ctx context.Context) ([]SharedDrive, error)
	GetFileMeta(ctx context.Context, fileID string) (DriveFile, error)
	DownloadFile(ctx context.Context, fileID string, w io.Writer) error
	ExportFile(ctx context.Context, fileID, mimeType string, w io.Writer) error
	CreateFolder(ctx context.Context, name, parentID, driveID string) (DriveFile, error)
	UploadNewFile(ctx context.Context, name, parentID, driveID, mimeType string, r io.Reader) (DriveFile, error)
	UpdateFileContent(ctx context.Context, fileID, mimeType string, r io.Reader) (DriveFile, error)
	TrashFile(ctx context.Context, fileID string) error
	GetStartPageToken(ctx context.Context) (string, error)
	ListChanges(ctx context.Context, pageToken string) (ChangesPage, error)
}
