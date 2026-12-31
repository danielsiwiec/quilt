# Quilt guide

[Reading](#reading) · [Settings](#settings) · [Server](#private-deployment) · [Email](#email-delivery) · [Migration](#optional-one-time-migration) · [Development](#development)

## Reading

- **Continue reading** opens the saved position directly. On any cover, open the details sheet to read, download the original, save an offline copy, add it to Want to read or mark it finished.
- **Books** shows standalone books and one stack of covers per multi-title series. **Magazines** and **Comics** use the newest issue’s cover, including for publications with only one issue. The **Series** page collects all three kinds and lets you filter them. Open a group to see each title or jump straight into the next book or latest issue. Search results, progress, bookmarks and offline copies stay attached to individual titles.
- **[Settings](#settings)** opens from the gear in the header. Each section has its own address.
- **Settings → API keys → Connect reader** creates a revocable address per reader. Use the same address for the catalog and progress sync. **OPDS & KOReader** has the setup instructions. See [device setup and progress APIs](../internal/devices/README.md) for the original Kavita routes and item-based updates.
- **Send to device** opens an email preview from the title details or the series page. Review the masked address, selected files and total size, then choose **Send now**. See [Email delivery](#email-delivery) for configuration.
- **Search** accepts titles, authors, series, ISBNs, genres and formats. Use ⌘K or Ctrl+K. Highlights has its own search across passages, notes, titles and authors.
- **EPUB** supports paginated reading, swipe or edge taps, a table of contents, search, text size and three reading themes. Tap the center to hide controls. Select text to highlight it or attach a note.
- **PDF and comics** support continuous scrolling, page jumps, pinch zoom and edge-to-edge immersive mode. PDFs with a text layer also support text selection and search. Use the arrow keys to turn pages and F to toggle immersive mode.
- **Offline** works on HTTPS or localhost. On iOS or iPadOS, open the private HTTPS address in Safari and use Share → Add to Home Screen. Open the installed app online first. Before disconnecting, check **Saved offline** in that installation. Storage is local to the browser or installed app and depends on available space. Clearing site data or OS eviction can remove copies.

**Home Screen icons on iPad and iPhone**

An app reload can leave an old icon or name in place. Let the old installation sync while online. Open `/install` on the private Quilt origin in Safari, choose Share → Add to Home Screen and check for the patchwork book icon. Enable Open as Web App if offered. Keep the original installation until you verify your reading position and save any offline titles again. Device preferences and download caches can be separate between installations. See [WebKit’s guidance on local storage](https://webkit.org/blog/14787/webkit-features-in-safari-17-2/) and the [PWA update guide](https://web.dev/learn/pwa/update).

Quilt automatically keeps a fully loaded EPUB or PDF for seven days. CBZ and CBR comics load page by page and appear in **Saved offline** once every page has loaded. Opening a title again, even offline, starts a fresh seven days. A clock marks temporary copies and the title details show the expiry date. Choose **Save offline** to keep a copy until you remove it or to download every page of a comic in advance. Tap an active download in the title details to cancel it.

Both the website and the installed app can read the full library while connected to the server. If the server becomes unreachable, an **Offline** bar appears and Home shows **Saved offline**, with recently read titles first. **Library** still shows the last complete catalog. Choose **On this device** in the bar to find readable copies, or **Retry** to check the connection. The reader shows **Offline** under the title when its controls are visible.

Progress, highlights and shelf changes persist in an IndexedDB queue and sync when the app reconnects. A newer server position takes precedence over a stale offline update.

## Settings

Use the gear in the header. On a phone, tap a section to open its page. On larger screens the section list stays beside the controls. Each section can be bookmarked.

| Page | What changes |
| --- | --- |
| `/#settings/reader` | Preview EPUB colors, font, size and line spacing. Choose whole page or fit width for fixed pages, and set immersive mode at launch. The reader shares these preferences. |
| `/#settings/appearance` | Choose paper, dark or system colors for the library, cover size, rating visibility and the preferred score. A missing Hardcover or Goodreads rating falls back to the original library rating. |
| `/#settings/home` | Drag a handle or use the arrows to move any Home shelf, including Continue reading and individual genres. Empty shelves keep their place until they have titles. **Reset order** restores the default layout. |
| `/#settings/offline` | Check the size of saved titles, inspect browser storage and open Saved offline. |
| `/#settings/library` | See counts by format family, check for unreadable EPUBs and request an extra scan. |
| `/#settings/recipients` | Manage recipients, hide and restore file-configured destinations, set a device default and check recent deliveries. |
| `/#settings/goodreads` | Choose ratings, descriptions and community reviews. Preview shelves from a profile or CSV and download a CSV. |
| `/#settings/hardcover` | Connect a key, choose imported fields, refresh metadata, import Want to read, and separately manage sharing. |
| `/#settings/opds` | Follow the setup guide for the OPDS catalog and KOReader progress sync. **Manage reader keys** opens API keys. |
| `/#settings/api-keys` | Connect and disconnect readers, review imported Kavita keys, and issue or revoke personal access keys for the versioned API. |

Reading preferences, appearance, Home shelf order, link visibility, the last Goodreads profile number, offline copies and the default recipient live in that browser or installed app. Catalog edits, recipient records, hidden addresses, reader links, API keys, metadata imports and Hardcover sharing preferences apply across devices.

### Book metadata

[Hardcover](../internal/hardcover/README.md) supplies up to three ranked genres, ratings, descriptions, series information and public review excerpts. Each has a separate switch. Automatic catalog refreshes run after scans for new or stale records. **Import Want to read** adds unique matches from your Hardcover shelf. Progress and private highlights have separate sharing switches. When enabled, they sync in the background as soon as Quilt saves them, including changes received from KOReader or a reconnecting PWA.

**Settings → Goodreads** controls ratings, descriptions and review excerpts. Quilt checks public book pages on demand using an edition identifier or ISBN. No Goodreads account or browser cookies are needed. Public pages can be unavailable or change format. Quilt keeps the last good response and retries later. Hardcover descriptions take priority over Goodreads, followed by local data.

Both providers cache results for seven days. Community reviews appear below the description on a book page. Turning a field off stops retrieval and hides the cached values for that provider. Local descriptions, curated reading orders and original library ratings can still appear. Browser link visibility is independent.

The private web API uses `GET` and `PUT /api/settings/metadata/{source}` for `hardcover` and `goodreads`. Send a JSON object containing only the fields to change, such as `{"ratings":true,"reviews":false}`. Both accept `ratings`, `descriptions` and `reviews`. Only Hardcover accepts `genres` and `series`. `GET /api/items/{id}/community` returns short attributed excerpts and whether the catalog was updated.

### Goodreads shelves

The public profile preview reads standard shelves by numeric profile ID without credentials. Results are limited to 200 books per shelf. Use a library export for private or larger shelves, or if the public widget is unavailable.

CSV files up to 20 MiB are parsed locally. Review matches before applying them. A match needs a unique edition ID, ISBN or title and author. Ambiguous matches, conflicting entries, custom shelves, missing titles and books with existing progress are skipped. The server receives the selected title IDs and target shelves. It checks the latest reading positions again before applying them.

Want to read adds a bookmark. Reading starts at the first page. Finished marks the book complete. Imports leave existing bookmarks in place. They never submit changes to Goodreads. A finished book can be eligible for Hardcover export if you have separately turned that on. Export produces a CSV of books with an ISBN on those shelves. Notes, reviews and highlights stay private.

### Personal API keys

New keys start with `quilt_`. Existing `dog_` keys remain valid until revoked. Each key appears once. Quilt saves its digest, permissions, name, creation time and approximate last-use time. Use `Authorization: Bearer YOUR_KEY` on the private HTTPS origin. Disconnecting an OPDS reader and revoking an API key are independent. A new app key can read catalog fields, covers and progress. Notes and filesystem paths are omitted.

| Method | Path | Permission |
| --- | --- | --- |
| GET | `/api/v1/library` | Catalog |
| GET | `/api/v1/items/{id}` | Catalog |
| GET | `/api/v1/items/{id}/cover` | Catalog |
| GET | `/api/v1/items/{id}/progress` | Catalog |
| GET | `/api/v1/items/{id}/file` | Download files |
| PUT | `/api/v1/items/{id}/progress` | Update progress |

Send `Content-Type: application/json` with a one-based page and a fraction between 0 and 1. Use `{"page":12,"fraction":0.25}` for a position or `{"page":0,"fraction":0}` to clear it. EPUB page numbers refer to spine sections. The optional `location` and `xpath` strings preserve a more precise position. The optional `updated` field is a Unix timestamp in seconds. A stale position returns 409. A successful write returns 204.

These permissions apply on `/api/v1/`. The browser, settings and legacy progress routes rely on the private network. If giving access to a client outside that trust boundary, proxy only the versioned endpoints. See [OPDS, KOReader and older progress APIs](../internal/devices/README.md) for device-specific setup.


## Private deployment

The web app assumes one trusted reader and has **no login**. Anyone who can reach it can view the library, change reading state, create access keys, pair readers, add email recipients and send files to them. Keep it on loopback or behind a private authenticated proxy with appropriate access controls. The device key protects only device routes. API keys protect only the versioned API.

Follow the [quick start](../README.md#quick-start) with Docker Compose. Put files in `media/books`, `media/magazines`, or `media/comics`. Set `MEDIA_ROOT` to the parent of those three directories to use an existing library. The reader mounts them read-only and writes its own state to `data/`.

Compose runs the reader as user and group `1000:1000` by default. Set `READER_UID` and `READER_GID` to the owner of `data/` if different. Use a private `.env` next to `compose.yaml` to retain these settings across upgrades. The Go module, command, and `KAVITA_` environment variables retain their original names for compatibility. Quilt runs independently.

To update, back up `data/`, pull the latest code and run `docker compose up -d --build` with the same settings. Check `docker compose ps` and `curl -fsS http://localhost:45003/api/health`. In an installed app choose **Reload** when the update is ready. Keep the same private HTTPS origin so the app can find your offline storage.

For separate OPDS and KOReader routes, see [reader gateways](../ops/gateways/README.md).

## Email delivery

Compose reads SMTP settings from Quilt’s own `data/mail.json`. Open **Settings → Recipients** to add, edit or remove destinations saved in SQLite. Migrated recipients retain their previous IDs and delivery history. You can also hide and restore addresses supplied in a configuration file. A browser with several recipients can remember its own default. List and save responses contain only masked addresses and opaque IDs. Changing an address invalidates its previous ID.

The server sends original files directly as MIME attachments. Kindle accepts EPUB and PDF. Other devices can also receive CBZ and CBR. A message holds up to 100 files with a combined raw size strictly below the configured limit. Mail providers can have additional limits after encoding. The mail server accepting a message is the last step the app can confirm. A device provider can still reject it. For Kindle, check the approved sender list if files do not appear.

Sending requires a live connection. No email enters the offline queue. Repeating a request cannot send it again, and duplicate selections have a one-minute cooldown. Recent sends track item IDs, a device identifier, the request ID, time and outcome in `reader.db`. If a delivery is unconfirmed, check your device before resending.

For a standalone server, set `KAVITA_MAIL_CONFIG` to the absolute path of a private JSON file readable by the server, such as `/data/mail.json`. Keep it outside the web directory and source control. Replace the sample addresses and fill in the password locally.

```json
{
  "Host": "smtp.example.org",
  "Port": 587,
  "TLS": true,
  "From": "library@example.org",
  "SenderName": "Quilt",
  "Username": "library@example.org",
  "Password": "",
  "SizeLimit": 26214400,
  "Devices": [
    { "Name": "Reader", "Address": "reader@example.org", "Platform": "Kindle" }
  ]
}
```

TLS uses implicit encryption on port 465 and mandatory STARTTLS on other ports. Plaintext connections are limited to unauthenticated relays. Only use these on an isolated trusted network. Omitting `KAVITA_MAIL_CONFIG` when running the binary disables email. For the supplied Compose project use `off` to disable it.

## Data and sync

Quilt automatically watches the configured book, magazine and comic directories, including new subfolders. Drop in a file or move a finished folder into place. After a short pause to group filesystem events, the server reindexes the collection and updates open shelves over a private event stream. Copies with old file timestamps still appear in **Recently added**. The initial import retains its original dates. To avoid exposing a partial download during a long transfer, write it to a `.part` file and rename it when complete.

Every two seconds Quilt checks directory timestamps to catch changes missed by the operating system or a container mount. It checks individual file sizes and modification times once a minute, or every two seconds if native watching is unavailable. This fallback does not read book contents. New and changed files trigger a scan. A failed or busy scan is retried. Hidden files, hidden folders, symlinks and common metadata directories stay out of the library.

An open PWA follows `/api/library/events` on the trusted web server. It retrieves a new snapshot when the catalog tag changes and catches up when the app comes back to the foreground. Keep response buffering off for this route if adding another reverse proxy. External OPDS clients see the updated feed on their next request. **Settings → Library → Refresh library** remains available for troubleshooting.

The scanner recognizes EPUB, PDF, CBZ and CBR. It reads embedded EPUB metadata, Calibre sidecars, names and folders. It skips malformed new EPUBs, shows their display titles in Settings and logs their paths on the server. Poppler provides PDF page counts and cover fallbacks in Docker. The server serves files by opaque ID and supports byte ranges.

Reading positions, bookmarks, notes, reader keys and recipient changes live in Quilt. IDs use the media kind and normalized relative path. Moving an entire mount is safe. Renaming an individual file changes its ID. Paired devices and the web app use the same Quilt database.

Protect backups as private data. Stop the reader service and copy the whole `data` directory and private `.env` to a secure destination, or use SQLite online backup for `reader.db` and copy `artwork/`, `hardcover.json` and `mail.json` separately. `covers/` contains regenerable thumbnails. The media files need their own backup.

- [KOReader and OPDS](../internal/devices/README.md) use paired reader links and an optional operator key. Keep the operator key in your private environment.
- [Hardcover](../internal/hardcover/README.md) reads book data and shelf selections directly. Progress and highlights stay private until you explicitly enable sharing.

### Optional one-time migration

The optional importer targets the Kavita database layout used during Quilt’s development. Test with a copy and use the same media roots as the source library. Back up that database first. The command reads the source database, covers, saved matches, shelf choices, annotations and numeric progress aliases. It stores independent records in Quilt. A receipt prevents reimporting the catalog or reviving previously revoked keys. Existing local reading state takes priority after cutover.

Stop the reader with `docker compose stop reader` first. Run from the directory containing `compose.yaml`. Replace the example source path with a read-only copy of the source Kavita configuration directory. The command below also carries over SMTP delivery, the Hardcover connection and paired readers. Omit the individual options for services you do not use. Reader import requires `KAVITA_DEVICE_KEY`. Compose keeps `KAVITA_PRIMARY_PROGRESS=true` enabled for migrated libraries.

```sh
docker compose run --rm --no-deps \
  -v /absolute/path/to/config:/legacy:ro \
  -e KAVITA_LEGACY=/legacy -e KAVITA_USER_ID=1 \
  -e KAVITA_MAIL_CONFIG=legacy -e KAVITA_HARDCOVER_TAGS=legacy \
  -e KAVITA_IMPORT_READERS=true -e KAVITA_PRIMARY_PROGRESS=true \
  reader --import-kavita
```

Start Quilt with the ordinary Compose settings. The server refuses to run with any one-time import option still enabled. Verify media counts, saved positions, annotations, recipients and reader keys before retiring the source. All subsequent scans use Quilt’s own catalog and media folders.

## Development

Use Go 1.26.10 or later with CGO and a C compiler, plus Node 24 and npm. Start the server at the repository root with one or more absolute media paths.

```sh
cd web
npm ci
npm run build
cd ..
KAVITA_BOOKS=/path/to/books go run ./cmd/kavita
```

The server defaults to `127.0.0.1:45003`. Other options include `KAVITA_MAGAZINES`, `KAVITA_COMICS`, `KAVITA_DATA`, `KAVITA_WEB`, `KAVITA_ADDR` and `KAVITA_SCAN_INTERVAL` (default `15m`). Setting the interval to `0` disables the scheduled full scan. File watching and reconciliation stay active. Use `npm run dev` in `web` for live editing with an API proxy. Offline installation requires the production build.

```sh
go test -race ./...
go vet ./...
cd web
npx playwright install chromium webkit
BASE_URL=http://127.0.0.1:45003 npm test -- --workers=2
```

Go email tests use a loopback SMTP sink with synthetic documents. Browser email tests intercept all API calls, including confirmations. Browser reader tests use the running production build with a media library. Tests skip missing fixtures. Use `DISPOSABLE_DB=1` **only on a disposable test instance** to exercise offline replay, OPDS pairing, download, progress and revocation, plus API key and recipient changes on a loopback host. Run these tests with `--workers=1` on a test library with device access, a synthetic mail recipient and a multi-section EPUB. Tests cover browser engines and simulated touch input. Device hardware, installed-app lifecycle and actual Kindle delivery need separate verification.
