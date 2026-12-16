package store

import (
	"image"
	"time"

	cot "github.com/datf/cotilla-protocol/pkg/cotilla"
)

// MessageKind differentiates text messages, system notices, and file attachments.
type MessageKind int

const (
	MessageText MessageKind = iota
	MessageSystem
	MessageAttachment
)

// ChangeTopic identifies which slice/collection changed so UI lists refresh selectively.
type ChangeTopic string

const (
	TopicSessions       ChangeTopic = "sessions"
	TopicMessages       ChangeTopic = "messages"
	TopicPeers          ChangeTopic = "peers"
	TopicCallPeers      ChangeTopic = "call_peers"
	TopicRecentRooms    ChangeTopic = "recent_rooms"
	TopicDMInvite       ChangeTopic = "dm_invite"
	TopicToast          ChangeTopic = "toast"
	TopicEviction       ChangeTopic = "eviction"
	TopicAccount        ChangeTopic = "account"
	TopicProfiles       ChangeTopic = "profiles"
	TopicPairingRequest ChangeTopic = "pairing_request"
	TopicVaultLock      ChangeTopic = "vault_lock"
)

// UserProfileInfo stores a peer's resolved profile metadata in the centralized AppState cache.
type UserProfileInfo struct {
	SessionPub  string
	MasterPub   string
	DisplayName string
	Status      string
	AvatarHash  string
	Fingerprint string
}

// PeerInfo tracks an overlay/room peer's state for the sidebar and context menu.
type PeerInfo struct {
	Address      string
	TransportPub string
	ShortAddr    string
	IsDirect     bool
	InvitedBy    string
	InCall       bool
	HasAudio     bool
	HasVideo     bool
	IsScreen     bool
	IsSpeaking   bool
	MasterPub    string
	Fingerprint  string
	IsClaimed    bool
	DisplayName  string
	Status       string
	AvatarHash   string
	DeviceCount  int
	SessionAddrs []string
}

// ChatSession represents either the primary group room ("main") or an isolated 1:1 DM.
type ChatSession struct {
	ID               string
	Name             string
	IsDM             bool
	RoomID           string
	RoomKey          string
	PeerAddr         string
	PeerMasterPub    string
	UnreadCount      int
	GroupType        string
	Description      string
	CreatorMasterPub string
	IsCreator        bool
	IsOffline        bool
}

// MessageItem represents a chat line, system event, or on-demand file attachment.
type MessageItem struct {
	ID              string
	ScopeID         string
	Kind            MessageKind
	Author          string
	AuthorMasterPub string
	ShortAuthor     string
	Text            string
	Timestamp       time.Time
	Edited          bool
	EditedAt        time.Time
	Deleted         bool
	IsSelf          bool
	FileID          string
	FileName        string
	FileHash        string
	FileSize        int64
	FileMIME        string
	IsOffer         bool
	IsDownloading   bool
	ReceivedChunks  int
	TotalChunks     int
	Progress        float64
	Verified        bool
	LocalPath       string
	DownloadError   string
	Data            []byte
}

// CallParticipant tracks a participant rendered on the MediaStage.
type CallParticipant struct {
	PeerAddr        string
	ShortAddr       string
	MasterPub       string
	DisplayName     string
	IsLocal         bool
	HasAudio        bool
	HasVideo        bool
	IsScreen        bool
	IsSpeaking      bool
	ScreenStartedAt int64 // UnixMilli when IsScreen transitioned false->true (FIFO tie-breaker)
	Frame           image.Image
	CamFrame        image.Image
	ScreenFrame     image.Image
}

// ReceivedCallFrame captures a decrypted SFrame media frame for test/telemetry inspection.
type ReceivedCallFrame struct {
	ScopeID    string `json:"scope_id"`
	From       string `json:"from"`
	MediaKind  string `json:"media_kind"`
	KID        uint64 `json:"kid"`
	PayloadB64 string `json:"payload_b64"`
	Size       int    `json:"size"`
	Timestamp  int64  `json:"timestamp"`
}

// RecentRoom stores a rejoinable room link in app preferences.
type RecentRoom struct {
	RoomID       string `json:"room_id"`
	BootstrapKey string `json:"bootstrap_key,omitempty"`
	Name         string `json:"name"`
	Link         string `json:"link"`
	JoinedAt     int64  `json:"joined_at"`
}

// PendingDMInvite holds an incoming 1:1 DM invite awaiting user confirmation.
type PendingDMInvite struct {
	From    string
	Title   string
	Invite  *cot.DirectInvite
	Payload *cot.InvitePayload
}

// ToastNotice carries a transient status notification for the UI.
type ToastNotice struct {
	ID      int64
	Message string
	IsError bool
}

// ShortAddr returns an 8-character prefix for display.
func ShortAddr(addr string) string {
	if len(addr) > 8 {
		return addr[:8]
	}
	return addr
}
