# Optional reader gateways

For a private installation, [pair a reader](../../internal/devices/README.md) directly with Quilt. Use these Nginx templates if devices need a separate address. Neither gateway serves the library UI or settings.

| Listener | Routes |
| --- | --- |
| `127.0.0.1:45002` | OPDS downloads, KOReader progress and highlights, and short reader links |
| `127.0.0.1:45000` | LAN reader routes, including the imported numeric progress API. Browser requests redirect to the private web origin. |

Set these values in a private `.env` at the repository root.

- `KAVITA_DEVICE_KEY` enables the reader API. Generate a new value with `openssl rand -hex 16`.
- `KAVITA_DEVICE_ORIGIN` is the HTTPS origin forwarding to port 45002.
- `QUILT_WEB_ORIGIN` is the private HTTPS origin forwarding to port 45003.
- `QUILT_LAN_BIND` defaults to loopback. Only change it for a trusted LAN.

Use origins without paths or credentials. From the repository root, run

```sh
docker compose -f compose.yaml -f ops/gateways/compose.override.yaml up -d --build
```

Keep the web app private. Terminate TLS in front of the reader gateway and disable URL logging at every proxy because reader addresses carry credentials. Confirm that the reader gateway returns 404 for `/`, `/api/library`, `/api/readers` and `/api/settings/hardcover`.
