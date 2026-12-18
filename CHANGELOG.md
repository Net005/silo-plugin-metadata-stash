# Changelog

## [0.3.83] - 2026-12-18

- Posters: when JAVBeacon's artwork lookup fails during a metadata refresh or search (for example while JAVBeacon restarts), the plugin no longer stores the raw landscape Stash screenshot as the poster. It falls back to the portrait scene-cover route, so the next refresh yields a proper cover. Without JAVBeacon configured the screenshot is still used.
- Userscript 1.7.4: the rating control fits Silo's current toolbar. Collapsed, it shows one whole star (the rated one, half-filled for half ratings) with the value as a small badge instead of a clipped half star. On hover or focus it expands in place and moves the neighbouring buttons aside instead of covering them.

## [0.3.82] - 2026-12-06

- New collection **Stash - Watchlist All**: one Silo collection with every Stash Watchlist item from all selected libraries, newest added first, shared items listed once. The plugin creates it and keeps it in step with the per-library Watchlist collections (checked every few seconds, with a full comparison at least once a minute). It is a one-way mirror: the per-library Watchlists and the Stash tag stay the source, and manual edits to this collection are overwritten. Items that are unavailable in the libraries at that moment are skipped and retried. A failure here never affects Watchlist export to Stash.

## [0.3.81] - 2026-12-06

- Files that Silo rejected below its match score floor no longer stay unplayable. When the single candidate is the exact Stash scene for the file (verified by exact path, library and release year) and the release already exists in Silo without a file, the automatic recovery applies that Stash identity to the item and retries the library's match queue. The symptom was a release visible in Silo whose playback returned 404 because no file was attached. It writes no files, so it also covers releases without an NFO sidecar, runs under the existing "Automatically recover unassociated Stash files" setting, and is limited to three attempts per file, six hours apart. Ambiguous or unverifiable cases are left alone.

## [0.3.80] - 2026-11-28

- Stash companion v0.2.18 stops slowing down saves in Stash. Saving a scene used to wait about 13 seconds, because the companion's hook listed Silo's plugin installations and ran a targeted Silo refresh before returning. All Silo follow-up work (recommendation notice, Watchlist collection update, targeted refresh) now runs as a background Stash task queued by the hook; only the quick JAVBeacon notice and enrichment stay in the save. If Stash cannot queue the task, the work runs inline so no change is skipped.
- Fixed Silo writes that succeeded with HTTP 200 or 204 being logged as failures; any 2xx is now success (only 202 was accepted).

## [0.3.79] - 2026-11-14

- The Watchlist status route raises `attention` only for a stuck export or an old pending change. An old incoming Stash event (kept for recovery when its item no longer exists in Silo) is shown as `oldest_incoming_age_seconds` for information instead of flagging every check.

## [0.3.78] - 2026-11-14

- New read-only admin route `/recommendations/watchlist/status` reports Watchlist export health: per-library queue sizes and the age of the oldest queued change, the export's last success, failure streak and last error. A failure streak of twelve cycles marks the export stuck and logs a single error (repeating rarely) instead of a warning every five seconds, so an outage like a refused journal save is visible within a minute.
- Stash companion v0.2.17 adds the read-only task **Check Silo and JAVBeacon setup**: it verifies the Watchlist tag exists in Stash, the Silo and JAVBeacon connections and keys, and the managed Watchlist collections, and never prints a configured secret.

## [0.3.77] - 2026-11-13

- The manifest now sets `stay_running: true`. Newer Silo servers stop plugin processes after 30 idle minutes, which would also end this plugin's background workers (Watchlist export every few seconds, playtime tracking, poster and match polling) until the next host call. Servers that don't know the field ignore it.

## [0.3.76] - 2026-11-08

- Publish each scene's verified Stash release code as a search-title alias while preserving its descriptive display title. This lets Silo score code-only filenames against the exact code rather than rejecting the longer scene title as unrelated.

## [0.3.75] - 2026-11-08

- Recover unmatched files whose exact Stash records appeared after Silo's initial no-candidate search. Require a fresh unique exact-path identity, verified date and code, and the existing no-overwrite filesystem safeguards before publishing a per-file sidecar and submitting its targeted scan.
- Preserve native matcher backoff for this recovery mode, including after plugin restart, rather than un-parking unrelated library matches. Accept Silo's compact zero-candidate diagnostic where the empty candidate list is omitted.

## [Unreleased]

- Browser userscript v1.7.3 adds the poster preview window and watched / O-count indicators to library browse pages (including filtered views such as a studio filter). Posters without a unique Stash match stay silent there too.

- Browser userscript v1.7.2 also keeps the release-page backdrop hover silent when the release has no unique Stash match, instead of showing the "No unique exact Stash file match" notice. Other preview failures are still reported.

- Browser userscript v1.7.1 opens the poster preview window only for releases with a unique Stash match and a generated preview; other posters have no hover preview instead of showing an error window. Misses are remembered for ten minutes.

- Browser userscript v1.7.0 extends the poster preview window and the watched / O-count indicators to every catalog grid, including section views such as Recently Added, filtered browsing and watchlists, in addition to collections and person filmographies.

- Browser userscript v1.6.1 shows the watched and O-count poster indicators on person filmography pages too, matching collection pages.

- Browser userscript v1.6.0 turns poster preview hover into a large centred preview window. After the hover delay the poster expands from its place to the centre of the screen over a dimmed, blurred backdrop and plays the exact Stash scene preview in 16:9 with a loop progress bar and the release title. The window ignores the pointer, so moving off the poster, scrolling or pressing Escape closes it; loading and failures are shown inside the window.

- Browser userscript v1.5.2 fixes poster preview hover in Firefox, which aborted playback (`AbortError`) because the preview video was started before it was attached to the page. The video is now attached invisibly first and revealed once playing, matching the release-page hover.

- Browser userscript v1.5.1 makes poster preview hover more robust: it listens for mouse hover in the capture phase so page handlers cannot swallow it, and it reports failures (no Stash preview, unresolved Stash scene, playback refused) with the same notice the release-page hover uses instead of failing silently.

- Browser userscript v1.5.0 adds Stash preview hover to collection and person filmography posters: after the hover delay the poster's cover is replaced by the exact Stash scene's preview, played in place like the release page's backdrop hover. Silo's play button and hover dim step aside while it plays; the corner action buttons stay usable. Previews stop when the pointer leaves, the tab is hidden or the page changes, and recent previews are cached.

- Browser userscript v1.4.0 adds always-visible **watched** and **O count** indicators to collection posters. Silo only shows its watched eye while hovering; the userscript keeps that same green eye chip in the poster's bottom-left corner for watched releases, with the exact Stash scene's O count in a matching chip beside it (shown when above zero). Both step aside while Silo's own hover buttons use that corner, refresh after you toggle watched, load only for posters near the viewport, and batch the Stash O-count reads.

- Browser userscript v1.3.3 gives **Listed in Collections** the same carousel controls as **More Like This**: hover-revealed left/right arrow buttons with edge gradients, a left fade once scrolled, arrow-key scrolling, and no visible scrollbar.

- Browser userscript v1.3.2 clears the hero while a backdrop preview plays: the context line, title, date/quality badges, overview, director/genre/studio lines and the cover fade out, leaving only the action toolbar. Layout is preserved so the toolbar does not move, and everything returns when the preview stops.

- Browser userscript v1.3.1 sizes **Listed in Collections** covers exactly like **More Like This** by mirroring the native poster-size wrapper inside each carousel slide.

- Browser userscript v1.3.0 adds a **Listed in Collections** row below **More Like This** on item pages. It lists every collection in the viewed library (plus personal collections) that contains the release, in Silo's collection order, with posters and links to each collection, and hides itself when there are none. Membership comes from the complete per-library collection lists (Silo's server-wide listing is a capped preview) and is cached for 10 minutes; an unreadable collection is retried instead of being cached as empty.

## [0.3.74] - 2026-10-31

- Fix native Silo Watchlist changes no longer reaching the Stash Watchlist collection and tag. When Stash re-added several releases at once, the incoming-event worker reordered the Silo collection (which changes its ETag) and then saved its journal with the older ETag. Silo refused the save, the events stayed queued, and the per-library export loop stopped at that error every five seconds, so later native adds and removals were never exported. The worker now re-reads the ETag before saving. A newer native add after a removal is then recovered by the existing logic.

## [0.3.73] - 2026-10-30

- The read-only completed-play backfill preview now also summarizes candidate missing plays by how Silo ended them (`missing_by_end_reason`: stopped, terminated, expired, aborted or unknown), using the end reason newer Silo servers record in playback history. Plays that expired or were aborted are easy to spot before any future restore. Nothing is written to Stash.

## [0.3.72] - 2026-10-23

- The read-only completed-play backfill preview now reports Silo's measured watch time. Silo now records `played_seconds` per finalized session (pauses, seeks and buffering excluded). Each checked session shows it when measured, duplicate copies keep the largest measurement, and the summary adds `missing_watch_seconds` (measured watch time of candidate missing plays) and `missing_unmeasured` (candidates recorded before Silo measured watch time). Nothing is written to Stash.

## [0.3.71] - 2026-10-22

- Orphan file recovery now finishes the job: when a file is still unassociated a minute after its sidecar was written and its scan admitted, the worker asks Silo to retry that library's match queue so the new sidecar is read instead of waiting out Silo's match backoff. Retries are bounded (three, ten minutes apart, one per library per cycle) and also apply to files admitted by earlier versions, which previously stayed stuck as "pending" with the release showing no file.

## [0.3.70] - 2026-10-18

- Add opt-in automatic recovery for scanned Stash files that lack a catalog association after yearless matching fails. Restrict recovery to enabled Stash movie/mixed libraries, exact source file identity and a verified release date.
- Preserve existing sidecars and media files, create only missing per-file NFO metadata, and request only a targeted file scan. Keep native matcher backoff and global confidence thresholds intact; report admitted work separately from verified completion.
- Expose the recovery opt-in in the connection settings and reject invalid values before applying any configuration changes. No companion or browser update is required.

## [0.3.69] - 2026-10-18

- Add bounded per-session diagnostics to the read-only playback backfill preview: exact session/item identities, completion time, matched Stash scene ID where available and a missing/present/unresolved/excluded/incomplete-history outcome. Keep file paths out of the report.
- Read each matched scene's history once per preview, sharing the fresh result across repeated sessions without caching it between previews. Preserve all no-write and incomplete-pagination safeguards.

## [0.3.68] - 2026-10-17

- Add a read-only completed-play backfill preview that works without JAVBeacon. Compare up to 100 newest unique completed movie sessions against exact Stash file identities and fresh history, report partial coverage and incomplete history, and never write activity.

## [0.3.67] - 2026-10-17

- Respect Silo's provider artwork storage setting in artwork caching and poster repair. Pause without losing cache progress when storage is disabled, and skip writes when the setting cannot be read.

## [0.3.66] - 2026-10-17

- Validate complete configuration requests before changing connections or starting background workers. Invalid settings preserve the working configuration.
- Include Stash release years in metadata search results to improve matching.

## Unreleased

- Browser userscript v1.2.1 records explicit O increments at the matched Stash scene's latest last-played timestamp, read fresh on each click. Scenes without playback history retain the current-time default.

## [0.3.65] - 2026-10-15

- Decode Silo's string-valued media file IDs in live session telemetry so active playback duration checkpoints reach Stash. Preserve file identity checks, resume positions and retry protections.

## [0.3.64] - 2026-10-13

- Offer the original Stash screenshot alongside the conformed poster in Silo's artwork picker, keeping the conformed poster first and the automatic metadata poster unchanged.
- Deduplicate repeated backdrop choices while retaining the same image as both a poster and a backdrop.
- Recognize absolute Unix library paths independently of the build host when performing exact scene lookup.
- Update to Silo plugin SDK v0.25.0 and its current gRPC dependency.

## [0.3.63] - 2026-10-11

- Measure active Silo playback from fresh advancing session telemetry every five seconds, scoped to the configured owner profile. Pauses, stale sessions, long gaps and large seeks cannot credit a video's full runtime.
- Save pending duration checkpoints in private host instance state and send additive Stash activity without overwriting resume positions. Reserve mutations before sending so uncertain responses cannot double count on retries or restarts. Known Stash read failures retain pending checkpoints.
- Use one duration writer for measured playback; keep resume and completed-play sync separate from duration. Add an admin-only measurement status endpoint. Requires SDK v0.24 private host state support; native Stash player tracking is unchanged.

## [0.3.62] - 2026-10-11

- Discard parked and pending Watchlist retries superseded by a newer completed action or queued Stash event. File availability recovery can no longer replay an older action over the user's newer choice.
- Retire an older parked export when accepting a newer explicit Stash Watchlist event, while retaining the newer event durably for retry.

## [0.3.61] - 2026-10-10

- Keep unavailable Watchlist additions queued without blocking newer Stash events or native Silo Watchlist recovery. Silo can retain file records after marking the files missing while refusing collection admission.
- Preserve newer additions ahead of an older queued Stash addition when its item becomes available again.

## [0.3.60] - 2026-10-10

- Apply explicit Stash Watchlist events to exact local files instead of scanning every library per click. Re-adds move to the first collection position, even when snapshot membership is unchanged. Journal incoming events before applying them; retry failures and ignore older delayed events.
- Stash companion v0.2.14 saves Watchlist tags atomically and enqueues a server-side sync job in the same GraphQL request. Native tag-only hooks also queue sync instead of blocking on Silo. Keep unrelated tags and release the button after the save and enqueue response.

## Unreleased

- Silo plugin v0.3.59 waits for inbound Watchlist reconciliation before acknowledging a Stash hook, preventing a quick remove/add from collapsing into an unchanged membership snapshot.

- Stash companion v0.2.13 restores the native sceneUpdate Watchlist mutation so Scene.Update.Post continues to synchronize Silo in realtime. Immediate UI feedback and the tag-only metadata fast path remain enabled.

- Stash companion v0.2.12 updates Watchlist buttons immediately, prevents duplicate saves, and restores the prior state on failure. Native scene saves preserve unrelated tags and trigger the realtime Silo synchronization hook. The button keeps its membership label while saving.
- Tag-only scene hooks retain collection synchronization and recommendation notification but skip unrelated enrichment, activity webhooks, and Silo metadata refresh.

## [0.3.58] - 2026-10-10

### Fixed

- Detect quick native Watchlist remove/add cycles using the newest entry’s addition timestamp, even when membership is unchanged between recovery polls.
- Read the complete paginated member order when Silo’s order endpoint returns only its first 200 entries, so large Watchlists can reorder safely.
- Order exported Watchlist members by their actual native addition date, newest first, with an ETag-protected reorder. Delayed recovery keeps the original timestamp and cannot overtake a newer addition. Preserve the relative order of collection-only members; both saved-filter sync and recovery retain this order.

### Improved

- Tampermonkey v1.1.4 sorts genre and studio filter links by release date descending (newest first).

- Tampermonkey v1.1.3 turns item genres into links and adds studio links, opening the current library with the exact genre or studio filter in a new tab. Existing hero studio labels also link to the same filter.

- Tampermonkey v1.1.2 shows the full release date (`YYYY-MM-DD`) in Silo’s existing item year badge, preserving its styling and retaining the year when a complete date is unavailable.

## [0.3.57] - 2026-10-10

### Fixed

- Restore six-hour saved-filter collection cover rotation while preserving unique member artwork across collections. Routine polls retain the current cover; scheduled rotations prefer another member and record the poster actually selected.
- Keep a collection with no unused member cover from stopping artwork and membership updates for all remaining collections.

### Improved

- Tampermonkey v1.1.1 restores an icon-only Watchlist action to the item toolbar, using Silo's Bookmark and BookmarkCheck icons, native toggle behavior, and existing button styling.
- Add Create Subtitle beside the overflow menu for missing or outdated subtitles. Match a configurable library-name allowlist (default JAV) and reuse the Stash companion's status checks and overwrite confirmation prompts.

## [0.3.56] - 2026-10-10

### Fixed

- Skip orphaned unmatched catalog rows, removed files, and rejected match requests so one stale item cannot prevent later libraries from matching. Authentication, throttling, and upstream errors remain visible.
