# Navidrome v0.65.0 preview smoke test

The [reproducible preview setup](preview/README.md) runs the two-listener
access and ingest checks below with fresh fixture credentials and certificates.

## Setup verified on 2026-12-11

The isolated OrbStack preview runs Navidrome v0.65.0 (`b2debbb3`), Nginx
1.28.3, and the Wrapped service. This workspace keeps the local Compose
configuration and fixture credentials under the Git-ignored `dist/preview/`.
Navidrome is available at `http://127.0.0.1:14533`. The Wrapped proxy uses
`https://wrapped-preview.test:18443` with the preview CA in
`dist/preview/ca.crt`. Host-side curl requests can use
`--resolve wrapped-preview.test:18443:127.0.0.1` and `--cacert dist/preview/ca.crt`.

Both listeners can read library 1, which contains two generated tracks and
album artwork. These counts come from Navidrome's scrobble history after a
restart. The plays were submitted through the Subsonic scrobble endpoint.

| Listener | 2025 | 2026 |
| --- | ---: | ---: |
| `listener-a` | 1 | 2 |
| `listener-b` | 0 | 1 |

The installed plugin has read access to library 1. Its local manifest allows
the proxy hostname and its private IP. The configured HTTPS ingest URL ends
in `/api/v1/reports`, and the configured token matches the service token file.
The migrated Wrapped database passed SQLite's quick check and had zero report
rows. The plugin was disabled at this point.

| Proxy check | Observed result |
| --- | --- |
| Read with a supplied `Remote-User` and no credentials | HTTP 401 |
| Authenticated read for a missing report | HTTP 404 from Wrapped |
| Ingest without a bearer token | HTTP 401 |
| Invalid report sent from the Navidrome container with the correct bearer and trusted TLS | HTTP 400 from Wrapped |
| Invalid report body of 8 MiB | HTTP 400 from Wrapped |
| Body of 8 MiB plus one byte | HTTP 413 |
| Direct connection to the Wrapped backend from Navidrome | Connection refused |

The running Nginx configuration supplies the authenticated username as
`Remote-User` on reads. On ingest, it clears that header and forwards
`Authorization`. Wrapped listens on loopback in the proxy's network namespace.

`make build-plugin build-service`, `go test ./...`, and the pinned
`golangci-lint` check passed.

## On-load collection verified on 2026-12-11

On Navidrome v0.65.0 (`b2debbb3`), the admin API confirmed the plugin was
assigned only to `listener-a` and returned HTTP 200 when enabling it. The
on-load callback uploaded through the HTTPS proxy at 21:40:37 UTC and
received HTTP 204. Navidrome measured 74.9 ms from callback invocation to
completion, under the 30-second preview limit.

| Listener | 2026 scrobbles in Navidrome | Expected 2026 Wrapped plays | Observed 2026 Wrapped plays |
| --- | ---: | ---: | ---: |
| `listener-a` | 2 | 2 | 2 |
| `listener-b` | 1 | No report | No report |

The live Wrapped database contained one report row. Listener A's row had
two unique tracks, zero unresolved plays, and `generated_at_unix`
`1797025237336`. SQLite's quick check returned `ok`.

Navidrome logged `Scheduled recurring task` with `scheduleID=nightly` and
`cron="0 4 * * *"`. The server timezone was UTC, so the registered run time
was 04:00 UTC. The plugin was left enabled for listener A so the saved
snapshot is available for the private report checks.

## Private report routes verified on 2026-12-11

On the Navidrome v0.65.0 preview, both fixture listeners authenticated to
the trusted HTTPS proxy with their own credentials. Each requested the
same URLs for listener A's saved 2026 report.

| Route | Listener A (owner) | Listener B |
| --- | --- | --- |
| HTML overview | HTTP 200, `text/html` | HTTP 404 |
| JSON download | HTTP 200, `application/json` | HTTP 404 |
| CSV download | HTTP 200, `text/csv` | HTTP 404 |
| Cover URL from the overview | HTTP 200, `image/jpeg` | HTTP 404 |

The overview, both downloads, and SQLite agreed on two plays, two unique
tracks, and zero unresolved plays, matching the fixture. The exports also
agreed on all 12 monthly counts. The overview's track and album images
shared one cover URL. Its 2,195-byte JPEG matched the stored MIME type
and SHA-256 digest.

## Past-year backfill and opt-out verified on 2026-12-11

On Navidrome v0.65.0 (`b2debbb3`), I disabled the plugin, set
`report_year` to 2025, and re-enabled it for Listener A. The 61 ms on-load
callback selected 2025 and received HTTP 204 from ingest. The new report
matched the one-play fixture. The existing 2026 report kept its original
generation timestamp and two plays.

I disabled the plugin again, cleared `report_year`, and switched the
assignment from Listener A to Listener B. Navidrome requires at least one
assigned user to enable this plugin. The next on-load callback selected 2026,
finished in 44.6 ms, and received HTTP 204. SQLite contained a new 2026 report
for Listener B with one play, one unique track, and zero unresolved plays.

Listener A's SQLite rows had these values both before and after the
post-opt-out refresh.

| Report year | Expected plays | Stored plays | Unique tracks | Unresolved plays | `generated_at_unix` |
| --- | ---: | ---: | ---: | ---: | ---: |
| 2025 | 1 | 1 | 1 | 0 | 1797025896989 |
| 2026 | 2 | 2 | 2 | 0 | 1797025237336 |

After opt-out, both HTML reports and both JSON downloads returned HTTP 200
for Listener A through the trusted HTTPS proxy. Each JSON download matched
its pre-opt-out copy byte for byte. SQLite's quick check returned `ok`.
The preview remains enabled for Listener B with the year override cleared.

## Matcher batching measured on 2026-12-12

A separate Navidrome v0.65.0 (`b2debbb3`) preview on OrbStack (arm64)
used one listener with 5,000 distinct, resolvable media file IDs and one
2025 scrobble per ID. The fixture was seeded into a copy of the preview
database before starting Navidrome. Both plugin builds were packaged with
`make build-plugin` and measured using Navidrome's on-load callback duration
log. The durations include history retrieval, matching, and upload.

| Matcher request size | Host calls for 5,000 IDs | Callback durations | Median |
| --- | ---: | --- | ---: |
| 1 ID | 5,000 | 3.93 s, 3.97 s, 3.93 s | 3.93 s |
| Up to 100 IDs | 50 | 1.08 s, 1.05 s, 1.07 s | 1.07 s |

All six uploads returned HTTP 204. The exports from the two builds matched
after removing the generation timestamp, including the rankings, 5,000
total plays, 5,000 unique tracks, and zero unresolved plays.

## Gallery and Copy PNG verified on 2026-12-18

Tested `f21347077d05e1535f50d7cb2d0c8fbde6facc13` on macOS with the
Wrapped service handlers on loopback HTTPS. The fixture used a stubbed
Navidrome credential response and ingested two synthetic reports for 2025 and
2026. Each report contained two plays across January and February and one
track with a solid magenta cover.

| Browser | Gallery navigation | Tracks PNG | February activity PNG |
| --- | --- | --- | --- |
| Chromium 161.0.8219.4 | Desktop horizontal wheel | 992 × 1280 | 992 × 1280 |
| Firefox 162.0.1 | Desktop horizontal wheel | 992 × 1280 | 992 × 1280 |
| WebKit 27.2 (Playwright) | Desktop horizontal wheel | 992 × 1280 | 992 × 1280 |
| Chromium 161.0.8219.4, Pixel 7 emulation | Touch scroll and taps | 776 × 840 | 776 × 1288 |
| WebKit 27.2, iPhone 15 emulation | Deck scroll position and taps | 738 × 802 | 738 × 1204 |

All five runs rejected an incorrect sign-in, opened the newest year after a
successful sign-in, switched to 2025, kept the active card aligned after
scrolling and navigation, and signed out. The Tracks card loaded the cover,
and the Activity card selected February and displayed its one play. Every
PNG had the expected 2× dimensions and fully opaque pixels. The Tracks
PNG retained the magenta cover, and the Activity PNG showed February's
selection and detail. A missing cover during export produced the failure
message and enabled retry. Successful export displayed **Copied** and
returned the button to **Copy PNG**.

The browsers accepted native PNG clipboard writes. In Chromium, the pixel
checks used clipboard readback. In Firefox and WebKit, they used the PNG
payload passed to the successful write. Desktop Safari and physical iOS and
Android browsers were outside this run. The available iOS simulator device
definitions required an unavailable iOS 18.1 runtime. The WebKit mobile run
set the deck scroll position directly and used taps for the controls.
