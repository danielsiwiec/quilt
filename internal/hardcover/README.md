# Hardcover

## Direct imports

Open **Settings → Hardcover** to verify a personal API key. Quilt checks the account with a read-only request, then stores the key and account settings in `data/hardcover.json` with owner-only permissions. The account ID stays associated with this data directory across key rotations. A deployment can provide `KAVITA_HARDCOVER_TOKEN` instead. Neither method starts publishing reading activity.

**Refresh automatically** looks for new books after media scans and refreshes catalog data every seven days. **Refresh metadata** runs a background refresh immediately. The server sends known book slugs, ISBNs and bibliographic titles to Hardcover. It compares authors locally. Matching needs an ISBN and title or an unambiguous title and author. Supplemental matches are display-only for outgoing sync purposes.

Use **Import from Hardcover** to choose library-wide fields. Disabled fields are excluded from subsequent queries and hidden from the library. The previous values stay cached. Book descriptions prefer Hardcover, then Goodreads, then the local description. Series metadata fills gaps in the local reading order. A book stays on its own if it is the only title from a series.

**Genres** uses at most three tags in display order. Quilt takes the literary type if present and then ranked genres. It preserves compound names, skips duplicates, and ignores EPUB subjects, Goodreads genres and other books in the series.

**Community reviews** checks a book on demand. Only reviews marked public and free of spoilers are eligible. Quilt displays up to two short text excerpts with credit. Reviews stay out of the catalog response. No filter can catch every unmarked spoiler.

**Import Want to read** adds new, unique matches from your personal shelf after scans, at most once an hour or on manual refresh. Quilt skips ambiguous editions and started books. Removing a bookmark locally prevents the next refresh from adding it again. Turning this switch off keeps existing bookmarks. The one-time migration carries over the prior choice for this shelf.

## Optional export

Confirm **Reading progress** to update book status on Hardcover. Separately confirm **Private highlights** to send selected text to private journal entries. Comments and device paths stay in Quilt. Turning off progress stops both exports. Replacing or removing a personal key also disables both exports. Previously shared data remains on Hardcover.

When Quilt saves a position or highlight, it immediately wakes a background worker. Reading can continue while Hardcover responds. Quick page turns share a pending update, and each unsent highlight is retained. Offline changes sync once the app reconnects and saves them to the server. A paired reader must first upload its changes to Quilt.

The worker also checks saved activity at startup and when sharing is enabled. It uses the saved activity and export receipts in SQLite to recover after interruptions. If a request fails, Quilt retries after five seconds, doubling the wait up to five minutes. Successful syncs have no repeating timer. Metadata imports and exports share the account request limit.

Only changes for books with an unambiguous trusted Hardcover ID are eligible. This includes prior progress saved in Quilt. Untouched annotations in the import baseline, comics and magazines are skipped. A supplemental title or author match cannot enable outgoing sync.

Progress starts at 1%. When multiple copies map to one book, the furthest position wins. The worker leaves paused, abandoned, completed and ambiguous shelf entries alone. Hardcover handles dates when a status changes. The worker preserves the existing start date when advancing an active read.

New highlights are checked against the book’s existing journal before insertion. The worker leaves published quotes, edits and deletions on Hardcover untouched. It never propagates local edits or removals after a quote has been exported. The local `hardcover_exports` table tracks previous sends across restarts and token rotations.

Tests use synthetic data and local HTTP fixtures.
