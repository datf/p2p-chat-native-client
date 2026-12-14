package session

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"time"

	cot "github.com/datf/cotilla-protocol/pkg/cotilla"
	"github.com/datf/p2p-chat-native-client/internal/store"
)

// ShareAttachment chunks, encrypts, and announces AttachmentMeta to the room (on-demand only).
// The payload is staged to a temp file on disk so large 100 MiB+ attachments are not duplicated in RAM.
func (m *Manager) ShareAttachment(name, mime string, data []byte) (*cot.AttachmentMeta, error) {
	m.mu.RLock()
	node := m.node
	id := m.id
	m.mu.RUnlock()
	if node == nil || id == nil {
		return nil, errors.New("not connected to a room")
	}
	meta, err := node.ShareAttachment(name, mime, data)
	if err != nil {
		return nil, err
	}

	localPath := stageAttachmentFile(meta.FileID, meta.Name, data)
	m.mu.Lock()
	if localPath != "" {
		if m.attachmentPaths == nil {
			m.attachmentPaths = make(map[string]string)
		}
		m.attachmentPaths[meta.FileID] = localPath
	} else {
		m.attachments[meta.FileID] = append([]byte(nil), data...)
	}
	m.mu.Unlock()

	m.state.AppendMessage(store.MessageItem{
		ID:             meta.FileID,
		ScopeID:        "main",
		Kind:           store.MessageAttachment,
		Author:         id.Address(),
		ShortAuthor:    store.ShortAddr(id.Address()),
		Timestamp:      time.UnixMilli(meta.Timestamp),
		IsSelf:         true,
		FileID:         meta.FileID,
		FileName:       meta.Name,
		FileHash:       meta.Hash,
		FileSize:       meta.Size,
		FileMIME:       meta.MIME,
		IsOffer:        false,
		IsDownloading:  false,
		TotalChunks:    meta.TotalChunks,
		ReceivedChunks: meta.TotalChunks,
		Progress:       1.0,
		Verified:       true,
		LocalPath:      localPath,
	})
	return meta, nil
}

// DownloadAttachment explicitly initiates an on-demand pipelined swarm download for fileID.
func (m *Manager) DownloadAttachment(fileID string) error {
	m.mu.RLock()
	node := m.node
	m.mu.RUnlock()
	if node == nil {
		return errors.New("not connected to a room")
	}
	m.state.UpdateAttachment(fileID, func(item *store.MessageItem) {
		item.IsDownloading = true
		item.DownloadError = ""
	})
	if err := node.DownloadAttachment(fileID); err != nil {
		m.state.UpdateAttachment(fileID, func(item *store.MessageItem) {
			item.IsDownloading = false
			item.DownloadError = err.Error()
		})
		return err
	}
	return nil
}

// CancelAttachmentDownload resets a downloading offer back to idle so the user can retry later.
func (m *Manager) CancelAttachmentDownload(fileID string) {
	m.state.UpdateAttachment(fileID, func(item *store.MessageItem) {
		if !item.Verified {
			item.IsDownloading = false
			item.Progress = 0
			item.ReceivedChunks = 0
			item.DownloadError = "Canceled"
		}
	})
}

// GetAttachmentPath returns the temp-staged file path for a completed or shared attachment.
func (m *Manager) GetAttachmentPath(fileID string) (string, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	p, ok := m.attachmentPaths[fileID]
	return p, ok && p != ""
}

// GetAttachmentData returns the decrypted bytes for a completed or shared attachment,
// reading from disk-backed temp staging when present.
func (m *Manager) GetAttachmentData(fileID string) ([]byte, bool) {
	m.mu.RLock()
	p := m.attachmentPaths[fileID]
	mem, hasMem := m.attachments[fileID]
	m.mu.RUnlock()

	if p != "" {
		if raw, err := os.ReadFile(p); err == nil {
			return raw, true
		}
	}
	if hasMem {
		return append([]byte(nil), mem...), true
	}
	return nil, false
}

func (m *Manager) handleAttachmentOffer(meta *cot.AttachmentMeta) {
	if meta == nil {
		return
	}
	selfAddr := ""
	if id := m.Identity(); id != nil {
		selfAddr = id.Address()
	}
	selfSess := m.selfSessionAddress()
	ts := time.Now()
	if meta.Timestamp > 0 {
		ts = time.UnixMilli(meta.Timestamp)
	}
	// Strictly on-demand: record offer metadata only, never auto-download chunks.
	m.state.AppendMessage(store.MessageItem{
		ID:            meta.FileID,
		ScopeID:       "main",
		Kind:          store.MessageAttachment,
		Author:        meta.AuthorPubKey,
		ShortAuthor:   store.ShortAddr(meta.AuthorPubKey),
		Timestamp:     ts,
		IsSelf:        meta.AuthorPubKey == selfAddr || (selfSess != "" && meta.AuthorPubKey == selfSess),
		FileID:        meta.FileID,
		FileName:      meta.Name,
		FileHash:      meta.Hash,
		FileSize:      meta.Size,
		FileMIME:      meta.MIME,
		IsOffer:       true,
		IsDownloading: false,
		TotalChunks:   meta.TotalChunks,
		Progress:      0,
		Verified:      false,
	})
}

func (m *Manager) handleAttachmentProgress(fileID string, receivedChunks, totalChunks int) {
	m.state.UpdateAttachment(fileID, func(item *store.MessageItem) {
		item.ReceivedChunks = receivedChunks
		if totalChunks > 0 {
			item.TotalChunks = totalChunks
		}
		if item.TotalChunks > 0 {
			item.Progress = float64(receivedChunks) / float64(item.TotalChunks)
		}
		item.IsDownloading = true
		item.DownloadError = ""
	})
}

func (m *Manager) handleAttachmentComplete(meta *cot.AttachmentMeta, data []byte) {
	if meta == nil {
		return
	}
	h := sha256.Sum256(data)
	hashHex := hex.EncodeToString(h[:])
	verified := meta.Hash == "" || hashHex == meta.Hash

	localPath := stageAttachmentFile(meta.FileID, meta.Name, data)
	m.mu.Lock()
	if localPath != "" {
		if m.attachmentPaths == nil {
			m.attachmentPaths = make(map[string]string)
		}
		m.attachmentPaths[meta.FileID] = localPath
	} else {
		m.attachments[meta.FileID] = append([]byte(nil), data...)
	}
	m.mu.Unlock()

	m.state.UpdateAttachment(meta.FileID, func(item *store.MessageItem) {
		item.ReceivedChunks = item.TotalChunks
		item.Progress = 1.0
		item.IsOffer = false
		item.IsDownloading = false
		item.DownloadError = ""
		item.FileHash = hashHex
		item.Verified = verified
		item.LocalPath = localPath
	})
	m.state.PushToast("Downloaded "+meta.Name, false)
}

func stageAttachmentFile(fileID, fileName string, data []byte) string {
	cleanID := filepath.Base(fileID)
	cleanName := filepath.Base(fileName)
	if cleanID == "" || cleanID == "." || cleanID == string(filepath.Separator) {
		cleanID = "file"
	}
	if cleanName == "" || cleanName == "." || cleanName == string(filepath.Separator) {
		cleanName = "attachment.bin"
	}
	dir := filepath.Join(os.TempDir(), "cotilla-attachments", cleanID)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return ""
	}
	path := filepath.Join(dir, cleanName)
	if err := os.WriteFile(path, data, 0o600); err != nil {
		return ""
	}
	return path
}

func (m *Manager) cleanupAttachmentFilesLocked() {
	for _, p := range m.attachmentPaths {
		if p != "" {
			_ = os.RemoveAll(filepath.Dir(p))
		}
	}
}
