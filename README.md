<p align="center">
  <img src=".github/assets/appicon.svg" width="96" alt="BridgeDeck icon" />
</p>

<h1 align="center">BridgeDeck</h1>

<p align="center">
  <strong>The VPN is on another computer. You work from your Mac.</strong><br />
  Native macOS app that reaches a customer's network through a computer already connected to their VPN.
</p>

<p align="center">
  <img src="https://img.shields.io/badge/macOS-14%2B-000000?logo=apple&logoColor=white" alt="macOS 14+" />
  <img src="https://img.shields.io/badge/Windows-64%20bit-0078D4" alt="64-bit Windows" />
  <img src="https://img.shields.io/badge/Swift-SwiftUI-F05138?logo=swift&logoColor=white" alt="SwiftUI" />
  <img src="https://img.shields.io/badge/Go-WireGuard-00ADD8?logo=go&logoColor=white" alt="Go and WireGuard" />
  <img src="https://img.shields.io/badge/version-0.1.0-blue" alt="Version 0.1.0" />
</p>

<p align="center">
  <a href="https://github.com/brokenicedev/bridgedeck/issues"><strong>Issues &amp; feedback</strong></a>
  ·
  <a href="https://brokenice.it"><strong>brokenice.it</strong></a>
</p>

---

## What BridgeDeck does

Some VPNs only work on one specific computer. BridgeDeck acts as a bridge: that computer stays connected to the VPN and your Mac uses the customer's network with any program, as if it were there.

| | |
|---|---|
| **Use a Windows PC's VPN** | The PC runs `bridgedeck.exe`, no installation needed |
| **Share your Mac's VPN** | A colleague uses it for a while, without receiving your credentials |
| **Pairing with a code** | The computer is found automatically on the network; each Mac has its own key and can be removed |
| **Every program** | Browser, terminal, databases, remote desktop: no proxy to set up |
| **Server names** | Lists like the hosts file, to turn on and off as needed |
| **Multiple VPNs** | Recognizes FortiClient, OpenVPN, WireGuard, Cisco and other clients, and you choose which one to use |
| **Only the customer's network** | All other traffic keeps using your own connection |

> Whoever connects can reach everything the VPN reaches. Use BridgeDeck only if the customer agrees, and pair only authorized people.

---

## Usage

### Connecting to a Windows PC

1. On the PC, download `bridgedeck.exe` from the [Releases](https://github.com/brokenicedev/bridgedeck/releases/latest).
2. On the PC, double-click to open it and connect the VPN, in any order. It stays active near the clock.
3. On the Mac, press **Pair a PC…**, choose the PC and enter the code it shows.
4. From then on, just press **Connect**.

macOS asks for the password at every connection, because BridgeDeck adds a temporary network interface. To approve it only once: **Settings → General → Connect without password**.

**From outside the office:** turn on the office VPN first, then press **Connect**. If the PC isn't found, enter its address.

### Sharing your Mac's VPN

1. Open **Share the VPN**, choose the duration (1, 2, 4 hours or until you stop it) and press **Share**.
2. Connect the VPN on this Mac.
3. Your colleague opens BridgeDeck on their Mac, presses **Pair a PC…** and chooses yours.
4. Press **Copy code** and send it to them.

When you stop, the time runs out or you quit the app, all access ends. Next time a new code is needed.

### Current limitations

- A Mac can connect **or** share, not both at once: the app asks for confirmation before switching.
- You can only connect from a Mac. A Windows PC can act as a bridge, but can't use another computer's VPN.
- Ping doesn't respond: try the service directly.
- VPNs that route all traffic without declaring their networks are not supported yet.
- The apps are not signed for distribution yet. The first launch on another Mac requires **System Settings → Privacy & Security → Open Anyway**; Windows may show a similar warning.

---

## How it works

```text
 Your Mac                            Computer with the VPN
┌──────────────────┐   WireGuard   ┌─────────────────────────┐    VPN    ┌───────────────┐
│ BridgeDeck       │ ────────────▶ │ bridgedeck.exe (Windows)│ ────────▶ │ Customer's    │
│ + network iface  │   encrypted   │ or BridgeDeck (Mac)     │           │ network       │
└──────────────────┘               └─────────────────────────┘           └───────────────┘
```

- The computer with the VPN announces itself on the local network (UDP `47601`) and accepts Macs on TCP port `47600`.
- The code is valid for 10 minutes and works only once, to exchange keys. After that, everything goes through a **WireGuard** tunnel.
- The bridge only lets through the networks the VPN reaches at that moment. If the VPN drops, nothing is sent.
- If your home and the customer use the same addresses, the customer wins while connected. The router and the PC always stay reachable.

---

## Development

You need **Xcode** with Swift 6 and **Go** (`brew install go`). [DeckKit](https://github.com/brokenicedev/deckkit) must be cloned next to this project:

```bash
git clone https://github.com/brokenicedev/deckkit.git
git clone https://github.com/brokenicedev/bridgedeck.git
cd bridgedeck
./build.sh
```

`build.sh` puts everything in `dist/`: the Mac app, `bridgedeck.exe` for the Windows PC and the command-line programs.
Alternatively, open `BridgeDeck.xcodeproj` in Xcode and press **Run**.

Tests:

```bash
cd gateway && go test ./...
```

### Project structure

```text
bridgedeck/
├── BridgeDeck.xcodeproj
├── BridgeDeck/            # Mac app (SwiftUI + DeckKit)
│   ├── App/               # state, connection, sharing, translations
│   └── UI/
├── Helper/                # system helper, for connecting without a password
├── gateway/               # Go engine
│   ├── cmd/bridgedeck/    # Windows program
│   ├── cmd/bridgeclient/  # Mac app engine: connecting and sharing
│   ├── cmd/relay/         # separate, optional rendezvous point
│   └── internal/          # tunnel, pairing, VPN, names, network interface
├── scripts/               # build phases used by Xcode
├── build.sh               # builds everything into dist/
└── build/, dist/          # local output (gitignored)
```

| | |
|---|---|
| Bundle ID | `it.brokenice.bridgedeck` |
| User data | `~/Library/Application Support/BridgeDeck/` — contains the private keys, don't share it |
| Languages | English and Italian: `tr("English text")` in the code, translations in `ItalianStrings.swift` |
| Icon | Source in the Deck suite: `../icons/bridgedeck-icon.svg` |

---

<p align="center">
  <img src=".github/assets/appicon.svg" width="28" alt="" />
  <br />
  <sub>BridgeDeck — part of the Deck suite by <a href="https://brokenice.it">brokenice.it</a></sub>
</p>
