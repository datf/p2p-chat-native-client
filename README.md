# Cotilla Native Client (`cotilla-native`)

Native cross-platform desktop and mobile client for the **Cotilla** ephemeral, zero-knowledge P2P burner room protocol, built with **Fyne v2.8** and `github.com/datf/cotilla-protocol`.

![Cotilla Native Client Demo](docs/demo.svg)

## Features

- **Latest Cotilla Protocol**: Unified routed `cotilla.Packet`, HyParView overlay mesh, strict 1:1 `/ws` signaling gateway handshake (`cotillartc.DialSignalingWS`), RFC 9420 TreeKEM MLS epochs, signed expiring `ChannelInvite` links + QR codes, decentralized member eviction, and isolated 1:1 Noise_IK Direct Messages.
- **On-Demand Swarm Attachments**: Metadata-only announcements (`PortAttachMeta`), explicit user-initiated pipelined downloads, progress bars, and swarm seeding.
- **MLS-Scoped Secondary WebRTC A/V Calls**: Dedicated `cotillartc.CallMediaTransport` with RFC 9605 SFrame (`AES_128_GCM_SHA256_128`) encryption, automatic key revocation on eviction, and DM call isolation.
- **Modern Fyne v2.8 Architecture**: Reactive `data/binding` scalars, virtualized `widget.List` feeds, `fyne.Do` main-thread marshalling, custom `ExtendBaseWidget` components (`AvatarBadge`, `CallTile`), discreet `⋮` peer context menus, [EVA-UI](https://github.com/datf/fyne-evaui) theme presets (`EVA Original`, `EVA Modern`, `EVA Mono`) with Barlow Condensed typography, and `--debug` live packet inspector.

## Packaging & Releases

Application metadata (`net.datf.cotilla`, name, icon, version, and Linux desktop entry) is defined in `FyneApp.toml`. GitHub Releases build native Fyne packages via `fyne package -release`:

- **Linux (`amd64`, `arm64`)**: `.tar.xz` bundle with `usr/local/bin/Cotilla`, `net.datf.cotilla.desktop`, icon, and `Makefile` (`make user-install` or `sudo make install`).
- **macOS (`arm64`, `amd64`)**: Per-architecture `Cotilla.app` bundles with embedded `libopus`/`libvpx` frameworks archived in `.zip`.
- **Windows (`amd64`)**: `Cotilla.exe` with embedded icon, GUI subsystem, and runtime DLLs in `.zip`.
- **Android**: Universal `Cotilla.apk` (`net.datf.cotilla`).

To package locally for your host OS:

```bash
go install fyne.io/tools/cmd/fyne@latest
make release-package VERSION=v0.1.0
```
