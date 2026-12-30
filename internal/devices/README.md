# OPDS and reading progress

## Connect a reader

1. Open **Settings → API keys → Connect reader** on the private site. Give this reader a name and select **Create link**.
2. Copy the address before closing the panel. Use it for both the OPDS catalog and **Progress sync → Custom sync server** in KOReader. If prompted for a username and password, placeholders work. Authentication uses the key in the address.
3. Choose **Binary** document matching. Refresh the catalog from its root. Progress is tied to file contents, so a file already downloaded from Kavita works if its bytes are unchanged.

Each link grants access to every download and allows changes to progress and device highlights. Only the creation response contains the address. Settings shows the reader name and date. Use **Disconnect** to revoke that link immediately, including all its catalog and sync URLs. Saved reading state remains. If the address is lost, disconnect that reader and issue a fresh link.

If a reader has cached old shelves, refresh the catalog from the root.

Open **Settings → API keys → Reader keys** to see active readers and their import dates. Quilt stores only key digests. **Disconnect** revokes the selected key in Quilt, even after a rescan or restart. For a lost device, revoke its key in Quilt and create a fresh reader link.

## Server setup

Device endpoints are disabled by default. Set `KAVITA_DEVICE_KEY` before starting the server. Quilt and the proxy accept 8–32 ASCII letters or digits and the older canonical 36-character hexadecimal UUID form. Use a random 32-character value for a new installation, such as the output of `openssl rand -hex 16`. Keep it private. Rotating the configured key leaves existing paired readers in place.

Set `KAVITA_IMPORT_READERS=true` only on the [one-time import command](../../docs/guide.md#optional-one-time-migration). Quilt reads the configured user’s non-expiring system OPDS key and user key named KOReader from the read-only source. It skips Kobo Sync, image-only, unrelated keys and other users. The import and its completion marker share a single SQLite transaction. Subsequent source key changes do not change Quilt credentials.

Personal API keys from [Settings → API keys](../../docs/guide.md#personal-api-keys) are for versioned HTTP requests and cannot be used to pair a reader. The single-user web app has no login. Keep it behind private access controls. Never forward the management routes (`/api/readers`), browser APIs or assets through an internet-facing device proxy. A device-only proxy needs HTTPS, an explicit route allowlist, rate limits and URL-free logs. The [optional gateway configuration](../../ops/gateways/README.md) uses `KAVITA_DEVICE_ADDR=:8081` for an internal listener with authenticated reader routes only. `KAVITA_DEVICE_ORIGIN` gives Settings the HTTPS origin for new reader links. Without a public origin the app offers its own private address.

## Device API

Replace `KEY` with the configured key or an individual pairing key. The root catalog is `/api/opds/KEY`. It also handles KOReader requests directly. The original `/api/koreader/KEY` sync base remains available. Append these paths to either base for KOReader.

| Method | Relative path | Purpose |
| --- | --- | --- |
| GET | `/users/auth` | Validate the key |
| GET | `/syncs/progress/{document}` | Get the saved position, fraction and timestamp |
| PUT | `/syncs/progress` | Save a KOReader document ID, position and percentage |
| PUT | `/syncs/highlights` | Apply a delta from the Kindle highlights plugin |

OPDS offers Currently reading, Want to read, Recently added, Best rated, Series, Libraries and Genres. Open a series to get its books in reading order, or a publication to see the newest issue first. Use OpenSearch or `/series?query=...` to find titles, authors, series, ISBNs, formats and genres. Each acquisition links to the original file. Old numeric series, volume, chapter and download links are accepted with a Quilt key when their identifiers map to an imported title. A metadata-only deployment needs media mounts before downloads work.

KOReader uses a partial file checksum, a one-based EPUB spine or fixed page and a percentage between 0 and 1. The server preserves precise percentages and text paths. If only a browser EPUB CFI is available, the device resumes at the start of its section. The PWA checks the latest position on opening a book and can fall back to a saved position when offline. Explicit highlight jumps take precedence.

The existing `kavitahighlights.koplugin` can send EPUB highlights, note edits and deletions through the sync address. Changes travel from the device to Quilt. A highlight without an exact text location remains in the list. Device colors are not transferred.

## Private progress API

These routes are available on the private Quilt web origin. The three original Reader API routes also work through the optional LAN gateway with a reader key in `X-Api-Key` or the `apiKey` query parameter. Prefer the header. The LAN gateway rejects requests to those paths without a valid reader key. The Funnel excludes the numeric Reader API. The Quilt web app and both device protocols share reading state in Quilt’s SQLite database. Only Quilt’s private data directory is writable. The three media directories are mounted read-only.

| Method | Path | Data |
| --- | --- | --- |
| GET, PUT | `/api/items/{id}/progress` | Native item position with `page`, `fraction`, optional `location` and `xpath`, and `updated` in Unix seconds |
| GET | `/api/reader/get-progress?chapterId=...` | Original Kavita progress DTO, including parent IDs |
| POST | `/api/reader/progress` | Original JSON with `chapterId`, `pageNum`, optional `bookScrollId` and `koboSpan`. Parent IDs are derived from the import. |
| GET | `/api/reader/has-progress?seriesId=...` | Whether an imported series has reading progress |

Native item positions are one-based. The original Reader API uses zero-based EPUB section numbers and one-based fixed pages. A position equal to the page count marks completion. Send page zero without a scroll location to reset. Unmapped or ambiguous chapter IDs cannot update another file. Use the item ID from `/api/library` or KOReader binary matching for new files and titles split from a combined legacy chapter.
