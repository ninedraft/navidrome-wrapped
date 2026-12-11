# Navidrome Wrapped

Yearly listening reports for Navidrome v0.65.0. A Go WASM plugin builds reports. A small Go web service serves private HTML pages and JSON and CSV downloads.

## Collection

- Read existing history with `ScrobbleRetriever` for listeners assigned to the plugin who opt in to publishing. Navidrome must have scrobble history enabled. History can predate the plugin and can be incomplete.
- Use January 1 through the last second of the selected year in the configured report timezone. Count plays and resolve distinct track IDs with `Matcher`, scoped to the listener. Include unresolved plays in totals.
- Refresh on plugin load and nightly at 04:00 server time. For an on-demand refresh, an admin can disable and re-enable the plugin. Refresh the current year by default. Regenerate past years only on request.

## Snapshot

Include the schema version, listener key, year, timezone, generation time, and first recorded play in the selected year if available. Include total plays, unique tracks, monthly play counts, unresolved play count, and the top 20 tracks, artists, and albums by play count.

Send the complete snapshot with a bearer-authenticated `PUT /api/v1/reports/{listener}/{year}`. Store only the latest snapshot per listener and year in SQLite. Replace it atomically so a failed refresh leaves the previous report available. Render all formats from the same snapshot.

## Build

`make build-plugin` builds `dist/navidrome-wrapped.ndp`. The current bootstrap registers the schedule and logs refresh requests.
