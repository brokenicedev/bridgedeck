<p align="center">
  <img src=".github/assets/appicon.svg" width="96" alt="Icona di BridgeDeck" />
</p>

<h1 align="center">BridgeDeck</h1>

<p align="center">
  <strong>La VPN sta su un altro computer. Tu ci lavori dal tuo Mac.</strong><br />
  App nativa per macOS che raggiunge la rete di un cliente passando da un computer già collegato alla sua VPN.
</p>

<p align="center">
  <img src="https://img.shields.io/badge/macOS-14%2B-000000?logo=apple&logoColor=white" alt="macOS 14+" />
  <img src="https://img.shields.io/badge/Windows-64%20bit-0078D4" alt="Windows a 64 bit" />
  <img src="https://img.shields.io/badge/Swift-SwiftUI-F05138?logo=swift&logoColor=white" alt="SwiftUI" />
  <img src="https://img.shields.io/badge/Go-WireGuard-00ADD8?logo=go&logoColor=white" alt="Go e WireGuard" />
  <img src="https://img.shields.io/badge/versione-0.1.0-blue" alt="Versione 0.1.0" />
</p>

<p align="center">
  <a href="https://github.com/brokenicedev/bridgedeck/issues"><strong>Issue e feedback</strong></a>
  ·
  <a href="https://brokenice.it"><strong>brokenice.it</strong></a>
</p>

---

## Cosa fa BridgeDeck

Certe VPN funzionano solo su un computer preciso. BridgeDeck fa da ponte: quel computer resta collegato alla VPN e il tuo Mac usa la rete del cliente con qualsiasi programma, come se fosse lì.

| | |
|---|---|
| **Usa la VPN di un PC Windows** | Sul PC gira `bridgedeck.exe`, senza installazione |
| **Condividi la VPN del tuo Mac** | Un collega la usa per un po', senza ricevere le tue credenziali |
| **Associazione con codice** | Il computer si trova da solo in rete; ogni Mac ha la sua chiave e si può rimuovere |
| **Tutti i programmi** | Browser, terminale, database, desktop remoto: nessun proxy da impostare |
| **Nomi dei server** | Elenchi come il file hosts, da accendere e spegnere quando servono |
| **Più VPN** | Riconosce FortiClient, OpenVPN, WireGuard, Cisco e altri client, e scegli quale usare |
| **Solo la rete del cliente** | Il resto del traffico continua a usare la tua connessione |

> Chi si collega raggiunge tutto ciò che raggiunge la VPN. Usa BridgeDeck solo se il cliente è d'accordo e associa solo persone autorizzate.

---

## Uso

### Collegarsi a un PC Windows

1. Sul Mac apri **File → Prepara il PC Windows…** e salva `bridgedeck.exe`, poi copialo sul PC.
2. Sul PC aprilo con un doppio clic e connetti la VPN, nell'ordine che vuoi. Resta attivo vicino all'orologio.
3. Sul Mac premi **Associa un PC…**, scegli il PC e scrivi il codice che mostra.
4. Da lì in poi basta premere **Connetti**.

macOS chiede la password a ogni connessione, perché BridgeDeck aggiunge una scheda di rete temporanea. Per approvarla una volta sola: **Impostazioni → Generali → Connetti senza password**.

**Da fuori ufficio:** accendi prima la VPN dell'ufficio, poi premi **Connetti**. Se il PC non viene trovato, scrivi il suo indirizzo.

### Condividere la VPN del tuo Mac

1. Apri **Condividi la VPN**, scegli la durata (1, 2, 4 ore o finché non la spegni) e premi **Condividi**.
2. Connetti la VPN su questo Mac.
3. Il collega apre BridgeDeck sul suo Mac, preme **Associa un PC…** e sceglie il tuo.
4. Premi **Copia codice** e mandaglielo.

Quando smetti, scade il tempo o chiudi l'app, ogni accesso finisce. La volta dopo serve un codice nuovo.

### Limiti attuali

- Un Mac può collegarsi **oppure** condividere, non entrambe le cose insieme: l'app chiede conferma prima di cambiare.
- Ci si collega solo da un Mac. Un PC Windows può fare da ponte, ma non usare la VPN di un altro.
- Il ping non risponde: prova direttamente il servizio.
- Le VPN che fanno passare tutto il traffico senza indicare le loro reti non sono ancora supportate.
- Le app non sono ancora firmate per la distribuzione. Al primo avvio su un altro Mac serve **Impostazioni di Sistema → Privacy e sicurezza → Apri comunque**; Windows può mostrare un avviso simile.

---

## Come funziona

```text
 Il tuo Mac                          Computer con la VPN
┌──────────────────┐   WireGuard   ┌─────────────────────────┐    VPN    ┌───────────────┐
│ BridgeDeck       │ ────────────▶ │ bridgedeck.exe (Windows)│ ────────▶ │ Rete del      │
│ + scheda di rete │   cifrato     │ o BridgeDeck (Mac)      │           │ cliente       │
└──────────────────┘               └─────────────────────────┘           └───────────────┘
```

- Il computer con la VPN si annuncia sulla rete locale (UDP `47601`) e riceve i Mac sulla porta TCP `47600`.
- Il codice vale 10 minuti e serve una volta sola, per scambiare le chiavi. Poi tutto passa in un tunnel **WireGuard**.
- Il ponte lascia passare solo le reti che la VPN raggiunge in quel momento. Se la VPN cade, non viene inviato nulla.
- Se casa e cliente usano gli stessi indirizzi, durante la connessione vince il cliente. Router e PC restano sempre raggiungibili.

---

## Sviluppo

Servono **Xcode** con Swift 6 e **Go** (`brew install go`). [DeckKit](https://github.com/brokenicedev/deckkit) va clonato accanto a questo progetto:

```bash
git clone https://github.com/brokenicedev/deckkit.git
git clone https://github.com/brokenicedev/bridgedeck.git
cd bridgedeck
./build.sh
```

`build.sh` mette tutto in `dist/`: l'app Mac, con `bridgedeck.exe` già dentro, e le copie separate dei programmi.
In alternativa apri `BridgeDeck.xcodeproj` in Xcode e premi **Run**.

Test:

```bash
cd gateway && go test ./...
```

### Struttura del progetto

```text
bridgedeck/
├── BridgeDeck.xcodeproj
├── BridgeDeck/            # app Mac (SwiftUI + DeckKit)
│   ├── App/               # stato, connessione, condivisione, traduzioni
│   └── UI/
├── Helper/                # aiutante di sistema, per connettersi senza password
├── gateway/               # motore in Go
│   ├── cmd/bridgedeck/    # programma per Windows
│   ├── cmd/bridgeclient/  # motore dell'app Mac: connessione e condivisione
│   ├── cmd/relay/         # punto d'incontro separato, facoltativo
│   └── internal/          # tunnel, associazione, VPN, nomi, scheda di rete
├── scripts/               # fasi di build usate da Xcode
├── build.sh               # compila tutto in dist/
└── build/, dist/          # output locale (gitignored)
```

| | |
|---|---|
| Bundle ID | `it.brokenice.bridgedeck` |
| Dati utente | `~/Library/Application Support/BridgeDeck/` — contiene le chiavi private, non condividerla |
| Lingue | Inglese e italiano: `tr("English text")` nel codice, traduzioni in `ItalianStrings.swift` |
| Icona | Sorgente nella suite Deck: `../icons/bridgedeck-icon.svg` |

---

<p align="center">
  <img src=".github/assets/appicon.svg" width="28" alt="" />
  <br />
  <sub>BridgeDeck — parte della suite Deck di <a href="https://brokenice.it">brokenice.it</a></sub>
</p>
