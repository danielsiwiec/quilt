# <img src="web/public/quilt.svg" width="42" alt=""> Quilt

A self-hosted library for books, magazines, and comics, built with Go, SQLite, and React.

- Drop in an **EPUB, PDF, CBZ, or CBR** and it appears on your shelf automatically.
- Read in your browser or install Quilt on your phone or tablet. Fully loaded titles stay **offline for seven days** after each open. Progress and highlights sync when you reconnect.
- Browse with **KOReader**, send books by email, and pull metadata from Hardcover and Goodreads.

## Quick start

With Docker Compose installed, run from the repository root.

```sh
mkdir -p data media/books media/magazines media/comics
READER_UID=$(id -u) READER_GID=$(id -g) docker compose up -d --build
```

Add files under `media/` and open [Quilt](http://localhost:45003). The app has **no login**. Keep it private and use authenticated HTTPS for remote access.

[Setup and development](docs/guide.md) · [OPDS and KOReader](internal/devices/README.md) · [Hardcover](internal/hardcover/README.md)
