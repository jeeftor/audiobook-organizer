# Local Web UI Guide

The Audiobook Organizer web UI is served by the same `audiobook-organizer` binary as the CLI and TUI. It runs on localhost, opens in your browser, and reuses the existing organizer, rename, metadata, and Audiobookshelf code paths through an internal API layer.

## Launch

```bash
# Canonical command
audiobook-organizer web

# Compatibility alias
audiobook-organizer gui

# Start with directories pre-filled
audiobook-organizer web --input=/path/to/audiobooks --output=/path/to/organized

# Bind a specific local address
audiobook-organizer web --host=127.0.0.1 --port=8080

# Print the URL without opening the browser
audiobook-organizer web --no-open
```

The server generates a temporary token at startup. The browser URL includes that token, and API requests can also pass it with `X-Audiobook-Organizer-Token` or `Authorization: Bearer`. If you open the UI without the token, reopen the complete startup URL.

## Load organization defaults from YAML

Pass `--config` when you start `web` or `gui` to prefill organization settings. In Docker, mount the YAML file read-only and pass its container path.

```yaml
input: /books
output: /output
layout: author-title
use-embedded-metadata: true
remove-empty: true
```

```bash
docker run --rm -p 8080:8080 \
  -v /path/to/settings.yaml:/config.yaml:ro \
  -v /path/to/audiobooks:/books \
  -v /path/to/output:/output \
  jeffsui/audiobook-organizer:latest \
  web --host=0.0.0.0 --port=8080 --no-open --config=/config.yaml
```

Use `layout-template` for a custom organization layout, `template` for the Rename filename template, or `flat: true` to read embedded metadata by file. You can edit the loaded defaults in the browser for the current session. To change what loads on the next start, edit the YAML file.

## Organize an existing library

Set the source and output to the same library directory to organize it in place. Review the planned moves before running. In-place previews report destination conflicts, including overlapping book folders and destinations that differ only by letter case. In **Embedded metadata by file** mode, files with unreadable or invalid metadata appear in the preview warnings while valid files can still be selected.

## Interface

The first web UI pass is an operational dashboard:

- Left workflow panel for source, output, scan mode, fixed or custom layout, and Audiobookshelf connection settings.
- Center table for scanned books, metadata health, destination preview, and conflicts.
- Right inspector for selected book metadata, field mapping, rename template, and ABS details.
- Bottom job console for scan, preview, and API activity.

The UI is intentionally browser-based instead of native-desktop-specific. That keeps releases to one binary and avoids platform-specific desktop runtime packaging.

## Guided Setup

Select **Guide Me** in the top bar when you are not sure which advanced workflow to start with. The guide asks whether you want to organize or rename, then asks where metadata should come from. Both workflows can route you to a validated **Audiobookshelf API** setup; otherwise they offer `metadata.json`, embedded file metadata, or a safe local fallback that tries sidecars before embedded file metadata.

The guide only populates the existing setup controls. You still enter folders and, for ABS, the server URL, token, library, and path mapping. It always hands off to the normal dry-run preview and review stage before it offers a filesystem-changing run. Tokens and custom header values remain masked in the UI.

## Local Screenshots

Generate local web UI screenshots from the repository root. The output files are local-only and ignored by git:

```bash
make docs-web-screenshots
```

The workflow builds the embedded web frontend, starts the real local Go web server with `--no-open`, drives the browser with Playwright, captures three populated states: a generated `metadata.json` preview, the matching Review & Run plan screen, and an embedded metadata preview, then writes PNG assets under the ignored `output/docs-visuals/web-ui/` directory. It copies committed LibriVox sample media from `testdata/mp3flat/` into generated local sample data under `output/docs-web-ui-sample/`, so the demo uses real public-domain audio while paths stay stable and do not include machine-specific absolute directories.

If Playwright-managed Chromium is not installed, run:

```bash
cd web && npm run install:browsers
```

You can also point the workflow at an existing Chrome or Chrome Headless Shell binary with `ABO_DOCS_BROWSER_EXECUTABLE_PATH=/path/to/chrome make docs-web-screenshots`. Containerized visual generation is tracked separately in #148.

## Docker and Reverse Proxy

### Binding to all interfaces (Docker)

By default the server binds to `127.0.0.1`, which is unreachable from Docker port publishing. Bind to `0.0.0.0` so the published port works:

```bash
audiobook-organizer web --host=0.0.0.0 --port=8080 --no-open
```

Point your reverse proxy or `docker run -p` at the container port (`8080`), not the host-side published port.

### Disabling the session token for reverse proxies

When ABO sits behind a reverse proxy that already handles authentication (Authelia, Traefik middleware, Caddy basicauth, etc.), the startup session token is redundant. Use `--no-token` to skip the session check entirely:

```bash
audiobook-organizer web --host=0.0.0.0 --port=8080 --no-open --no-token
```

With `--no-token` the startup URL has no `?token=` query parameter and all API endpoints are open. A warning is printed when `--no-token` is combined with a non-loopback bind address. Only use this flag when access is restricted by a trusted auth layer.

## Audiobookshelf

The web API exposes Audiobookshelf workflow endpoints for:

- Listing libraries.
- Testing host path to container path mappings.
- Loading item metadata from ABS.
- Triggering library scans after organization.

To organize or rename directly from ABS metadata, select **Guide Me** → your workflow → **Audiobookshelf API**, or select **Audiobookshelf metadata** in advanced setup. Test the connection, choose a library, and validate its ABS-to-local path mapping before the dry-run preview can run. Rename uses item-level ABS metadata and preserves a matched audio file's track number for filename templates. The review and selected run stages use the same validated connection. Use the separate **Audiobookshelf** workflow when you need inspection, scanning, or missing-item cleanup.

## Custom Layouts

The organize workflow includes a custom layout template field next to the fixed layout selector. When set, the custom template overrides the selected layout for preview and run requests.

Example template:

```text
{author}/{series}/{series-count} - {title} ({narrator})
```

## Metadata Field Mapping

The Organize and Rename setup screens include a **Metadata Field Mapping** panel.
Start with the `metadata.json`, audio, or EPUB preset, then update the title,
author, series, track, or disc field names when your metadata uses different
keys. Enter more than one author field as a comma-separated list.

Every mapping edit refreshes the dry-run preview. Review the updated destination
or filename candidates before continuing to the run stage.

## Development

```bash
# Install frontend dependencies
make web-install

# Build Vue assets into internal/server/static
make web-build

# Run the Go server with embedded assets
go run . web --host=127.0.0.1 --port=8080 --no-open

# Run the Vite dev server for frontend-only iteration
make web-dev
```

The production build embeds `internal/server/static` into the Go binary. The Vite dev server proxies `/api` to `http://127.0.0.1:8080`.

See [GUI_TESTING.md](GUI_TESTING.md) for the Playwright-based GUI test framework.

## Related Commands

- `audiobook-organizer tui` for keyboard-first terminal workflows.
- `audiobook-organizer rename-tui` for interactive rename workflows.
- `audiobook-organizer abs` for scriptable Audiobookshelf operations.
- `audiobook-organizer --dir=/path --dry-run` for CLI previews.
