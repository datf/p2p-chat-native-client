package session

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"time"

	cot "github.com/datf/cotilla-protocol/pkg/cotilla"
	"github.com/datf/p2p-chat-native-client/internal/store"
)

// ShareAttachment chunks, encrypts, and announces AttachmentMeta to the room (on-demand only).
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
	cp := append([]byte(nil), data...)
	m.mu.Lock()
	m.attachments[meta.FileID] = cp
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
		Data:           cp,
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
	})
	if err := node.DownloadAttachment(fileID); err != nil {
		m.state.UpdateAttachment(fileID, func(item *store.MessageItem) {
			item.IsDownloading = false
		})
		return err
	}
	return nil
}

// GetAttachmentData returns the decrypted bytes for a completed or shared attachment.
func (m *Manager) GetAttachmentData(fileID string) ([]byte, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	data, ok := m.attachments[fileID]
	if !ok {
		return nil, false
	}
	return append([]byte(nil), data...), true
}

func (m *Manager) handleAttachmentOffer(meta *cot.AttachmentMeta) {
	if meta == nil {
		return
	}
	selfAddr := ""
	if id := m.Identity(); id != nil {
		selfAddr = id.Address()
	}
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
		IsSelf:        meta.AuthorPubKey == selfAddr,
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
	})
}

func (m *Manager) handleAttachmentComplete(meta *cot.AttachmentMeta, data []byte) {
	if meta == nil {
		return
	}
	cp := append([]byte(nil), data...)
	m.mu.Lock()
	m.attachments[meta.FileID] = cp
	m.mu.Unlock()

	h := sha256.Sum256(cp)
	hashHex := hex.EncodeToString(h[:])
	verified := meta.Hash == "" || hashHex == meta.Hash

	m.state.UpdateAttachment(meta.FileID, func(item *store.MessageItem) {
		item.ReceivedChunks = item.TotalChunks
		item.Progress = 1.0
		item.IsOffer = false
		item.IsDownloading = false
		item.FileHash = hashHex
		item.Verified = verified
		item.Data = cp
	})
	m.state.PushToast("Downloaded "+meta.Name, false)
}
