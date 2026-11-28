# Cotilla Native Client (`cotilla-native`)

Native cross-platform desktop and mobile client for the **Cotilla** ephemeral, zero-knowledge P2P burner room protocol, built with **Fyne v2.8** and `github.com/datf/cotilla-protocol`.

## Features

- **Latest Cotilla Protocol**: Unified routed `cotilla.Packet`, HyParView overlay mesh, strict 1:1 `/ws` signaling gateway handshake (`cotillartc.DialSignalingWS`), RFC 9420 TreeKEM MLS epochs, signed expiring `ChannelInvite` links + QR codes, decentralized member eviction, and isolated 1:1 Noise_IK Direct Messages.
- **On-Demand Swarm Attachments**: Metadata-only announcements (`PortAttachMeta`), explicit user-initiated pipelined downloads, progress bars, and swarm seeding.
- **MLS-Scoped Secondary WebRTC A/V Calls**: Dedicated `cotillartc.CallMediaTransport` with RFC 9605 SFrame (`AES_128_GCM_SHA256_128`) encryption, automatic key revocation on eviction, and DM call isolation.
- **Modern Fyne v2.8 Architecture**: Reactive `data/binding` scalars, virtualized `widget.List` feeds, `fyne.Do` main-thread marshalling, custom `ExtendBaseWidget` components (`AvatarBadge`, `CallTile`), discreet `⋮` peer context menus, Light/Dark themes, and `--debug` live packet inspector.
