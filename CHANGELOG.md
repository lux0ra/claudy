# Changelog

All notable changes to Claudy are documented in this file.

## [2.9.3] — 2026-12-31

### Fixed
- **QR Code Generator ISO/IEC 18004 Compliance (`qr.ts`):** Fixed reversed bit order in the top-left format-information strip (`applyFormatBits`), fixed V7–V10 alignment pattern placement over row/col 6 timing intersections, and cleaned up BCH polynomial division in `encodeFormatInfo`/`encodeVersionInfo` — verified 100% decode across Versions 1–10 with Apple Vision `BarcodeDetector`.
- **QR Modal Alignment (`QrCodeModal.svelte`):** Replaced the nested `aspect-square` + `p-2` wrapper with a full-width rounded container and `block h-auto w-full` SVG so the QR code aligns flush with the modal grid and maintains an exact symmetric 4-module quiet zone on all four sides.

## [2.9.2] — 2026-12-30

### Added
- **QR Code Action in File Menu (`Admin.svelte`):** Added a "Show QR code" action directly inside the file context menu and mobile bottom sheet, opening `QrCodeModal` for the file's viewer link.

### Fixed
- **iOS Safari / PWA Image Clipboard Copy (`utils.ts`):** Updated `copyImageToClipboard` to pass a `Promise<Blob>` directly into `ClipboardItem` (with a resolved-blob fallback for older browsers) so WebKit/Safari retains user-gesture activation during async image fetch and PNG canvas conversion.

### Documentation
- Updated the README comparison table (EN & RU) to reflect built-in Multi-user and Passkeys (WebAuthn) support alongside the existing note on OAuth/OIDC.

## [2.9.1] — 2026-12-30

### Changed
- **Admin Sidebar Storage Summary (`FileSidebar.svelte`):** Replaced the "Unlimited account quota" footer for admins without a personal quota cap (including in multi-user mode) with real server storage metrics — showing Local SSD usage, capacity bar, and remaining space in Local mode, a clean SSD + Cloud split in Hybrid mode, and Object Storage totals in Object-only mode while preserving quota privacy for regular users.
- **Refined Scrollbar Styling (`app.css`):** Scoped standard `scrollbar-width`/`scrollbar-color` rules to Firefox (`@supports not selector(::-webkit-scrollbar)`) so Chromium/WebKit browsers render our clean `6px` rounded `::-webkit-scrollbar` instead of overriding it with the thicker native thin scrollbar.

### Fixed
- **Zero-Jump Files → Trash Collapse (`Admin.svelte`, `content-motion.ts`):** Added `min-h-8.5` to the workspace header row (preventing a 9px vertical snap when action buttons hide in empty Trash) and tuned the `smoothSlide` opacity fade curve (`t^1.55`) so the upload dropzone dissolves smoothly before reaching 0px height.
- **Command Palette Scroll Locking (`CommandPalette.svelte`):** Added `overscroll-contain` on the backdrop and results list plus root scroll locking while `⌘K` Search is open so wheel/trackpad scrolling past the end of results never scrolls the underlying page.
- **Upload Dropzone Neutral Monochrome (`Admin.svelte`):** Replaced Tailwind v4 `oklab` alpha-mixed `bg-card/50` + `border-border/80` on the upload dropzone with pure `bg-transparent` + `border-border` (`hover:bg-card`) to eliminate the faint purple tint on dark/OLED displays.

## [2.9.0] — 2026-12-30

### Added
- **Streaming Folder & Public Share ZIP Downloads:** Added recursive folder ZIP streaming (`POST /api/admin/files/zip` with `folder_id`) preserving nested subfolder paths with safe filename deduplication and zero-CPU `zip.Store` streaming, plus public shared folder ZIP downloads (`GET /api/shares/{key}/zip`) that strictly skip private files/subfolders and enforce download limits. Accessible from the sidebar folder menu, folder cards, and public ShareViewer header.
- **Zero-Dependency QR Codes for Links:** Added an offline ISO/IEC 18004 QR code generator (`web/src/lib/qr.ts`) and `QrCodeModal` with high-contrast SVG rendering and one-click SVG download in `ShareModal`, `Viewer`, and `ShareViewer`.
- **Smart `⌘V` URL Paste:** Pasting a standalone `http://` or `https://` URL on the File Manager page automatically opens the "Upload from URL" dialog prefilled with the URL (regular text/code pastes still open the Note Editor).
- **Copy Image & Copy Markdown:** Added one-click "Copy image" (converting to PNG via canvas for full clipboard compatibility) in the Viewer header and file context menu, plus "Copy Markdown" (`![name](url)` / `[name](url)`) in the file context menu.

### Fixed
- **Discord Video Embeds (`preview.go`):** For `mp4`/`webm` videos ≤ 50 MiB, omitted the conflicting `oEmbed` `type="link"` tag and incomplete `twitter:card="player"` tag and added fallback `1280×720` dimensions so Discord renders the native video player cleanly; for videos > 50 MiB or `.mov`/`.mkv`, fall back to a `summary_large_image` thumbnail card so Discord still shows a rich preview.
- **Route-Aware Initial Skeleton Loader:** Matched the initial loading skeleton (`LoadingSkeleton`) to the active route (`Files`, `Analytics`, or `Settings`) instead of always flashing the File Manager layout on page refresh.
- **Sticky Sidebar Scroll Alignment:** Aligned the desktop sidebar's `sticky top-[72px]` offset with the `52px` header + `20px` main padding so it no longer shifts by 4px when scrolling begins.
- **Tab Transition Timing:** Restored the smoother `95ms → 210ms` (main pages) and `90ms → 200ms` (Settings/Analytics sub-tabs) transition timings.

## [2.8.7] — 2026-12-29

### Changed
- **Animated Workspace Header & Breadcrumbs:** Added smooth transitions for the File Manager section heading, folder breadcrumbs (`in:fly`), file count badge, contextual action buttons (New Folder / Empty Trash), and the dropzone target folder subtitle (`smoothSlide` + `contentMotion`).
- **Balanced Page & Tab Transition Timings:** Tuned two-phase page transitions (`80ms → 185ms`), Settings/Analytics sub-tab transitions (`75ms → 175ms`), and sliding tab indicator (`215ms`) for a snappier, balanced feel.

## [2.8.6] — 2026-12-29

### Changed
- **Shimmer Skeleton Loaders:** Replaced full-screen and section loading spinners across the app (initial load, file grid/list, Analytics, Settings, Viewer, ShareViewer, ShareModal, ZIP preview) with contextual GPU-composited shimmer skeleton blocks (`LoadingSkeleton.svelte`) featuring subtle staggered entrance and `prefers-reduced-motion` support.
- **Fluid Two-Phase Page & Tab Transitions:** Added interruptible exit → enter transitions (`createTabTransition`) across main pages (Files / Analytics / Settings) and sub-tabs (Settings and Analytics) paired with a smooth sliding active-tab indicator (`tabIndicator`), refined Apple-style ease-out curves (`cubic-bezier(0.23, 1, 0.32, 1)` and iOS drawer curve `cubic-bezier(0.32, 0.72, 0, 1)`), and `scrollbar-gutter: stable` with a sleeker `4px` scrollbar to eliminate horizontal layout shift between short and scrollable pages.
- **Compact Login & Registration Prompt:** Tightened the Login and SetupWizard sizing (`max-w-[300px]` / `h-9.5` controls) and replaced the top Sign in / Register segmented toggle with a clean bottom prompt ("No account? Sign up" / "Already have an account? Sign in").

### Fixed
- **Zero-Jump Collapsible Panels (`smoothSlide`):** Fixed the abrupt final-frame jump when closing filters, upload options, upload queue, password form, trash controls, and other collapsible panels inside Tailwind v4 `space-y-*` and flex/grid containers by smoothly compensating parent gap margins during collapse.
- **Command Palette Keyboard Handling:** Fixed `Escape`, `ArrowUp`, `ArrowDown`, and `Enter` not working while focused inside the `⌘K` search input (`CommandPalette.svelte`).

## [2.8.5] — 2026-12-29

### Changed
- **Login & Initial Setup Screens:** Redesigned the authentication screen and initial Setup Wizard into a cleaner frameless layout with a left-aligned brand header, large borderless Claudy icon, monospace server host address on login, a 4-step progress indicator with smooth step transitions in SetupWizard, taller `rounded-xl` inputs/buttons, soft segmented login/register switcher, and safe-area positioning for top-right theme/language toggles.

## [2.8.4] — 2026-12-29

### Fixed
- **PWA & iOS Home Screen Icons:** Replaced the rough aliased placeholder `icon-192.png` and `icon-512.png` with the official anti-aliased Claudy cloud-outline icons, added native 180×180 `apple-touch-icon.png`, and served `/apple-touch-icon.png` from embedded static assets.

## [2.8.3] — 2026-12-29

### Fixed
- **Mobile PWA Safe-Area (Notch / Dynamic Island):** Added `env(safe-area-inset-top/left/right)` padding to the sticky glass header, mobile sidebar drawer, Command Palette, and fullscreen mobile Note Editor so top controls stay cleanly below the status bar and notch in iOS PWA and Android edge-to-edge/cutout modes.
- **Mobile Accidental Zoom:** Added `touch-action: manipulation` on `html, body` and `maximum-scale=1.0, user-scalable=no` in viewport meta to prevent double-tap zooming on background taps and input auto-zoom on mobile devices.

## [2.8.2] — 2026-12-29

### Fixed
- **Context Menu Text Wrapping:** Expanded file, bulk-actions, sidebar folder, and user context menus to fit their labels cleanly on a single left-aligned line (`w-max min-w-48` + `whitespace-nowrap`) so longer localized actions (e.g. Russian copy-link items) never wrap into two lines.

## [2.8.1] — 2026-12-29

### Changed
- **Command Palette & Navbar Search:** Replaced the bordered `⌘K` badge in the top navbar with a clean borderless Search button matching the rest of the header, centered the Command Palette dialog vertically on desktop, removed the unwanted focus outline box on the search input, and refined spacing and contrast.
- **Smoother UI Motion:** Eliminated layout jumps when switching between All Files and Trash by smoothly sliding the upload dropzone, folders grid, upload queue, and job status bars; added smooth `slide` transitions to the Filters panel, active filter chips, and Trash retention controls; added `fade` backdrop transitions across modals and the lightbox, `fly` transitions for toasts, and `contentMotion` transitions when switching shared folder views (`Gallery` / `Grid` / `List`).

## [2.8.0] — 2026-12-29

### Added
- **WebDAV Network Drive (`/dav/`):** Opt-in WebDAV Class 2 endpoint (`OPTIONS`, `PROPFIND`, `PROPPATCH`, `GET`, `HEAD`, `PUT`, `DELETE`, `MKCOL`, `MOVE`, `LOCK`, `UNLOCK`) over virtual SQLite folders and files, enabling read-write mounting in macOS Finder (`⌘K`), Windows, and mobile clients. Protected by dedicated `webdav`-scoped API tokens, failed-auth IP lockout, `CSP: sandbox` + safe attachment headers, per-path write serialization, and quota/blocklist enforcement.
- **Remote URL Upload (`POST /api/admin/upload-url`):** Download public HTTP/HTTPS files directly into Claudy from the File Manager or Command Palette with strict SSRF and DNS rebinding protection (`internal/netpolicy`, public IPv4/IPv6 pinning, ports `80`/`443` only, redirect re-validation, `DisableCompression`), dedicated concurrency slots, and early quota/blocklist enforcement.
- **Passkeys (WebAuthn — Touch ID / Face ID / Windows Hello):** Zero-dependency Go stdlib WebAuthn verification (ES256, EdDSA, RS256) with SQLite migration v12, discoverable credentials, required user verification (`UV`), monotonic `sign_count` clone protection, and device management in `Settings → Account`.
- **Upload Security, Lossless EXIF Stripping & Auto Image Optimization (`Settings → Policies`):** Configurable blocked file extensions (with one-click dangerous executables preset enforced across uploads, resumable uploads, notes, renames, URL uploads, and WebDAV), streaming lossless EXIF/GPS/XMP/IPTC/comment removal for JPEG & PNG (preserving `ICC_PROFILE` and EXIF `Orientation`), and optional low-RAM auto-compression for large JPEG/PNG files (skipping APNG, 16-bit, and ICC-tagged PNGs; keeping original unless >=5% smaller).
- **Rich Social Previews & oEmbed 1.0 (`/api/oembed`):** Enhanced Open Graph, Twitter Cards, and oEmbed metadata for Telegram, Discord, and iMessage, strictly refusing private, deleted, password-protected, or download-limited share links.
- **Shared Folder Photo Gallery & Lightbox:** Added Gallery / Grid / List view switcher for public shared folders (`ShareViewer`) with auto-gallery for media folders and a fullscreen lightbox supporting keyboard (`←`/`→`/`Esc`) and touch swipe navigation.
- **Productivity & PWA:** Added `⌘K` / `Ctrl+K` Command Palette (instant file/folder/tag search and quick actions), recursive Folder Drag & Drop upload preserving virtual directory hierarchies, one-click ShareX `.sxcu` / MacShot / iOS Shortcuts presets in `Settings → API Tokens`, and installable PWA manifest with confirmed Share Target upload.
- **Localization:** Full English and Russian translations for all new v2.8.0 features and server error codes.

## [2.7.8] — 2026-12-23

### Changed
- Removed the duplicate upload button from the mobile file manager header. The upload area still opens the file picker and shows upload options.

## [2.7.7] — 2026-12-23

### Changed
- Refined admin and public viewer surfaces, including pure black OLED panels and subtle contrast for nested controls and cards.
- Added a shared motion system for page and folder navigation, sidebar and folder expansion, menus, dialogs, toasts, theme changes, and copy confirmations.
- Added quick transitions between Settings and Analytics tabs while keeping the navigation still and preserving drafts and tab state.
- Smoothed file reordering and view changes, Analytics chart transitions, and expandable Settings panels. Motion respects the system reduced-motion preference.

## [2.7.6] — 2026-12-23

### Changed
- **Geist Sans Typography:** Embedded local Geist Sans 1.400 Variable WOFF2 (`web/src/assets/fonts/geist.woff2`, 58 512 bytes, with SIL OFL 1.1 license notice `geist-OFL.txt`) bundled via Vite into `/assets/` across the entire interface without external CDNs; kept monospace strictly for code and technical values rather than ordinary filenames.
- **Typographic Hierarchy, OLED Palette & Motion:** Introduced landing-inspired `.page-title`, `.section-eyebrow`, `.kpi-value`, borderless `.glass-header` (top navbar and mobile bottom bar without divider borders), refined OLED dark tokens (`data-oled="1"`, `#000000` background, `#090909` panels, `#161616` card border), thin custom scrollbars, `2px` keyboard focus ring (`outline-offset: 2px`), and subtle `160ms` menu/dialog/toast entrance motion respecting `prefers-reduced-motion`.
- **Sidebar & File Manager:** Moved the desktop Sidebar collapse button directly into `FileSidebar` to the right of the Library heading, displayed the open button to the left of the File Manager title when collapsed, removed the freed overline row above the title, grouped section heading with file count badge so they never wrap separately, improved secondary `+` button contrast, and localized the desktop Folders root breadcrumb.
- **Public Viewers & Headings:** Applied borderless `.glass-header` and clean non-monospace filename typography to `Viewer` and `ShareViewer`, and updated page title typography in `Analytics` and `Settings`.

## [2.7.5] — 2026-12-22

### Added
- **Storage Rules (`Settings → Storage`):** Per-category routing (`image`, `video`, `audio`, `document`, `archive`, `code`, `other`), size-threshold routing (`> X MB`), deterministic priority (`explicit override → size rule → category rule → default`), and optional space-only automatic fallback (disabled by default; never bypasses quotas, limits, or OS reserve; never triggers on auth/integrity/ambiguous write errors). Resumable uploads lock their resolved storage destination at init time.
- **Bulk storage moves & integrity check:** Refactored single-file move into a shared safe streaming helper (`moveFile`) and added bounded bulk move queue (`/api/admin/storage/moves`) with progress, pending/completed/failed counts, cancel, and retry failed. Added manual streaming SHA-256 integrity check (`/api/admin/storage/integrity`) for selected files.
- **Storage Overview & Orphaned Objects:** Extended storage overview with logical bytes, physical bytes, in-flight upload bytes, free disk space, deduplication savings, and pending-delete counters. Added explicit admin Orphaned Objects scan (`local` or explicit `cloud` scan, capped at 500 items) and confirmed delete after re-checking blob references.
- **Media Viewer & Metadata:** Added SQLite migration v11 with rich media/archive columns (`media_format`, `video_codec`, `audio_codec`, `fps`, `bitrate`, `sample_rate`, `archive_entries`, `archive_uncompressed_bytes`), single-call optional `ffprobe` metadata extraction with lazy backfill on view (local files only; zero startup scan), safe stdlib `archive/zip` listing (`/api/files/{id}/archive` and share-scoped routes, pre-allocation EOCD guard capping 5,000 entries / 2 MiB central directory before `zip.NewReader`, 500-entry / 128 KiB JSON display cap, encrypted/ZIP64/corrupt detection), image zoom/pan/fit/1:1/fullscreen, enhanced video/audio controls (playback rate, PiP), safe native PDF preview iframe, and authorized folder Prev/Next navigation (`/api/admin/files/{id}/neighbors`, skipped on unauthenticated public pages).
- **Localization:** Added English and Russian translations for all new v2.7.5 UI controls and messages.

## [2.7.0] — 2026-12-22

### Added
- **Localization (English & Russian):** Added a zero-dependency, typed, reactive Svelte 5 i18n system (`web/src/lib/i18n/`) with English (`en`) as the primary/fallback locale and lazy-loaded Russian (`ru`) via dynamic `import('./ru')`.
- **Automatic detection & persistence:** Detects browser language on first visit, persists manual choice (`System` / `English` / `Русский`) in `localStorage` across logout and pre-auth screens, and sets `<html lang>` pre-paint in `theme.js` to avoid flashing the wrong language.
- **Language controls:** Added a compact Language selector in `Settings → Account → Appearance` and a `LanguageToggle` menu on Login/Registration, Setup Wizard, main navbar, and public pages (`Viewer`, `ShareViewer`).
- **Pluralization & formatting:** Implemented `Intl.PluralRules` Russian plurals (1/2/5/21) and localized formatting for numbers, bytes, dates, times, and uptime.
- **Machine error codes:** `jsonError` in `internal/server/server.go` now returns a stable `"code"` alongside `"error"` (preserving full backward compatibility) so frontend error messages localize cleanly.
- **i18n CI guard & unit tests:** Added `npm run i18n:check` (`web/scripts/check-i18n.mjs`) to verify dictionary parity, `{param}` placeholders, non-empty values, and Russian plural completeness in CI, plus unit tests in `web/tests/i18n.test.ts`.

## [2.6.15] — 2026-12-22

### Added
- **Attribution & NOTICE:** Added `NOTICE` establishing authorship (`Copyright © 2026 luxora`), original repository reference, and a reasonable AGPL-3.0 Section 7(b) attribution notice; updated `README.md`, `README.ru.md`, and the release workflow to include `NOTICE` in signed release artifacts.
- **Appearance settings (`Settings → Account → Appearance`):** Added browser-local `System / Light / Dark` theme mode and `Default / OLED` dark palette toggle (`#000000` background, `#090909` panels, `#1B1B1B` borders) with instant apply, zero-flash pre-paint loading via `theme.js`, and reset. Available to both regular users and admins; Light theme remains unchanged.

## [2.6.14] — 2026-12-22

### Fixed
- **Folder deletion safety (F-01, R-01):** `DELETE /api/admin/folders/{id}?mode=trash` and file `?mode=trash` now return `409 Conflict` when Trash is disabled instead of silently deleting permanently; permanent folder deletion requires explicit confirmation in the UI and continues safely through subtrees when physical cleanup is queued.
- **SQLite restore ownership preservation (F-02):** Startup reconciliation no longer auto-imports untracked physical blobs under `admin` on existing or restored databases; untracked files are preserved and reported in logs (`CLAUDY_AUTO_IMPORT_ORPHANS=true` restores legacy import when explicitly needed).
- **Managed admin audit accuracy (F-03, F-04):** Rejected admin file/share operations are recorded with `rejected`/`error`/`partial` outcomes instead of `ok`, and managed share link creation, revocation, and deletion are logged without exposing secret tokens.
- **Partial delete reporting (F-05):** Single, bulk, and folder permanent deletes distinguish full deletion from metadata-deleted with queued physical cleanup (`status: "pending_cleanup"`, `pending_cleanup: true`).
- **Users Analytics storage accounting (F-06):** Separated logical file bytes from pending upload session reserves and aligned UTC RFC3339 expiry checks so expired same-day upload sessions stop counting immediately.
- **Updater rollback verification (F-07):** Rollback resets systemd failed/start-limit state (`systemctl reset-failed`, preserving any warning) before restarting the restored binary, and verifies readiness and version before reporting `rolled_back`; failed readiness marks `failed` with manual intervention guidance.
- **Server Analytics telemetry & range errors (F-08, F-09):** Host CPU/RAM and uptime prefer live polled telemetry over stale range snapshots; failed range switches preserve the previously loaded range label and show an inline error banner with Retry.
- **UI/UX accessibility & mobile navigation (UX-01 – UX-04):** Active Settings tab scrolls into view on mobile with `tablist`/`tab` semantics; deep folder tree indentation is capped so nested labels stay readable; New Note modal has dialog semantics, Escape close, and focus management; mobile folder view displays a compact back button and current folder title.

### Performance
- **SQLite & analytics (P-01 – P-04, P-06):** Schema migration v10 adds composite `(owner_id, deleted_at, pinned DESC, uploaded_at DESC)` and covering `(owner_id, size)` indexes; analytics reads use the WAL read pool and eliminate duplicate full-table scans; idle 30s analytics flushes skip full `StorageUsage` scans; quota reservation locks per owner; startup local storage scan checks existing filenames in batches.
- **Frontend requests (P-05, P-07, P-08):** Folder navigation no longer reloads the full folder tree on every click; deduplicated `GET /api/admin/shared-folders` requests; paused 15s stats polling on Settings.

## [2.6.13] — 2026-12-20

### Changed
- Spread analytics metric groups across their panels while keeping labels, icons, and counts together.

## [2.6.12] — 2026-12-20

### Changed
- Restored the shared dark card and panel background to `#090909`.
- Shortened the file action to “Move to OBS” so it fits on one line.

### Fixed
- Opening a file or folder context menu closes the other menu.

## [2.6.11] — 2026-12-20

### Changed
- Set the shared dark-theme background for cards and primary panels to `#070707`.

## [2.6.10] — 2026-12-20

### Changed
- Refined dark-theme cards and upload hover, and used tinted backgrounds in place of outlines on nested panels in both themes.
- Grouped storage metrics into one panel and put traffic metrics and the bandwidth chart together.
- Matched the desktop file context menu to the folder menu and made right-click switch directly between files in grid and list views.
- Refreshed the README screenshots in both themes using demo data.

## [2.6.9] — 2026-12-20

### Changed
- Set the shared dark-theme background for cards and primary panels to `#121212`.

## [2.6.8] — 2026-12-20

### Changed
- Set the shared dark-theme background for cards and primary panels to `#101010`.

## [2.6.7] — 2026-12-20

### Changed
- Refined interface: neutral dark palette (`#030303` background, `#0e0e0e` surfaces) and lighter neutral light palette.
- Removed all shadows; dark-mode cards are borderless flat surfaces, light-mode cards keep thin borders.
- Unified corner radii (8px surfaces, 6px controls, 4px small elements).
- Borderless glass top navbar with text navigation (Files, Analytics, Settings) and quieter action buttons; New Note moved into the Files header.
- Unified page headings across Files, Analytics and Settings; removed the footer divider.

## [2.6.6] — 2026-12-20

### Fixed
- Restarts and updates preserve the default administrator password set in Account and existing sessions. Environment credentials initialize the default administrator only when no password is stored.
- Administrator password changes now update the user and legacy password records in one SQLite transaction.
- Update progress stops polling and reloads the session when access expires during a restart.

**Rollback:** v2.6.0 and v2.6.5 can overwrite the stored administrator password with the environment credential on startup. See the [rollback instructions](docs/UPGRADE.md).

## [2.6.5] — 2026-12-19

### Added
- **Finder & Vercel-inspired File Manager Navigation**:
  - Added a borderless, floating left navigation sidebar (`FileSidebar.svelte`, `FolderTreeNode.svelte`) directly on the page background with no container box, vertical divider, or colored active pills — active items are indicated purely by text contrast, font weight, and icon state.
  - Organized navigation into **Library** (`All files`, `Favorites`, `Recent`, `Trash`), **Folders** (arbitrary-depth collapsible directory tree with quick folder creation and context menus), **Shared with me** (lazy-loaded nested shared directory navigation respecting `View`/`Edit` permissions), and **Tags** (quick tag filtering and management), with a compact storage/quota indicator at the bottom.
  - Added Drag & Drop of files and folders directly onto directory tree nodes (and root), persistent expanded folders, active location, collapsible sidebar state, and Grid/List preference across page reloads.
  - Added a compact mobile slide-over navigation drawer (`< lg`) without shrinking the main file area, and moved the server telemetry strip out of Files into Analytics.
- **Reorganized Settings (7 Lightweight Tabs)**:
  - Replaced broad Settings groupings with borderless horizontal tabs directly on the page background (`Account`, `Users`, `API Tokens`, `Storage`, `Policies`, `Backups`, `Updates`) with URL `?tab=` persistence and backwards-compatible aliases; regular users see only `Account` and `API Tokens`.
  - Added **Policies** tab (global Trash availability, default & max allowed Trash retention, default file auto-expiry, and active upload limits) and **Personal Trash** controls in **Account** bounded by global policy (SQLite migration v9).
  - Upgraded **Users** tab with a searchable, server-paginated account table, single row context menu (`Manage files`, `View analytics`, `Edit account`, `Change quota`, `Reset password`, `Enable / Disable`, `Delete account`), separated Registration Invites, and collapsible 30-day Admin Audit Log.
- **Rebuilt Analytics (3 Tabs: Server, Users, Personal)**:
  - **Server Analytics**: cleanly separates Host System metrics (`CPU`, `System RAM` with honest `Unavailable` reporting on non-Linux hosts — fixing the `127 MB / 127 MB 0%` fallback bug) from Claudy Process metrics (`Process RSS`, `Go Process Heap`, `Uptime`), plus Physical Storage and a rebuilt dual-series SVG Bandwidth chart (`Traffic In` / `Traffic Out`, interactive hover tooltips, safe 0- and 1-point rendering).
  - **Users Analytics**: global account summary, searchable/sortable/paginated user table, and per-user detailed inspection with direct **Manage files** entry.
  - **Personal Analytics**: unified full breakdown for every account (including admins) covering quota, storage placement, file types, Trash, favorites, pinned, expiring soon, and top files.
- **Admin Managed-User File Management (SQLite migration v9)**:
  - Admins can explicitly enter `Managing files of @username` mode from **Settings → Users** or **Analytics → Users**, reusing the full file manager & folder tree while preserving `owner_id`, blocking uploads on behalf of other users, displaying explicit owner context in destructive confirmations, and logging actions in the 30-day auto-pruned `admin_audit_log`.

## [2.6.0] — 2026-12-19

### Added
- **Optional Multi-user Mode (SQLite migration v8)**:
  - Toggleable Multi-user mode in **Settings → Multi-user & Accounts** (disabled by default; when disabled, single-user login and UI stay identical to v2.5.1 while non-admin accounts and data remain preserved and private).
  - Individual accounts (`admin` and `user` roles) with Argon2id password hashing, per-user sessions (`session_epoch`), personal API upload tokens, and registration modes (`Closed`, `Invite only`, `Open`).
  - Admin user management: create accounts, edit role/quota, reset passwords, disable accounts (immediately revoking sessions and API tokens), manage single-use invites, and safe account deletion (deduplication-aware blob cleanup + last-admin protection).
  - Strict per-user data isolation (`owner_id`) across files, folders, per-user tags, favorites, trash, notes, share links, API tokens, search, ZIP downloads, bulk actions, direct/legacy routes, and personal analytics/stats. All pre-existing data migrates automatically to the initial `admin` account with zero URL or storage-path changes.
  - Per-user storage quotas with atomic reservation across concurrent and resumable uploads (accounting for active files, Trash, and in-flight upload sessions).
  - User-to-user folder sharing (`view` / `edit` permissions + instant revocation) integrated directly into the **Share** modal, with a compact **Shared with me** section in Folders.
  - Personal **Account** settings (profile, quota bar, self-service password change, personal API tokens, and Logout everywhere) while hiding global server/cloud/backup/update controls from non-admin users.
  - Reorganized **Settings** into 3 clear categories (`User`, `Storage`, `Admin`) with URL `?tab=` persistence, on-demand loading without losing unsaved edits across switches, and role-scoped visibility (regular users see only `User`).
  - Separated personal and global stats contracts, preserved exact byte quotas across unrelated edits, made `PATCH /api/admin/files/{id}` transactional and concurrent folder soft-delete idempotent, batched folder privacy resolution with a single recursive CTE, and polished Share modal (3 clear blocks + inline View/Edit switcher), Read-only shared folder UX, Multi-user disable confirmation, and Files quota display.

## [2.5.1] — 2026-12-19

### Fixed
- **Data Integrity & Trash**:
  - Made non-permanent delete requests for files, folders, and bulk actions idempotent when Trash is enabled — duplicate/repeated delete requests can no longer accidentally permanently delete an already-trashed item; delete confirmation modals also reflect disabled Trash accurately.
  - Restoring a trashed folder now only restores descendant folders and files trashed together with that folder, keeping previously separately-trashed items in Trash.
  - Made `PATCH /api/admin/folders/{id}` transactional so a failed move (e.g., cycle check) cannot partially commit a rename or visibility change.
  - Added atomic Trash-expiry verification inside `Cleaner` so a file restored concurrently with a purge pass cannot be deleted.
  - Resumable upload completion (`POST /api/uploads/{id}/complete`) now verifies the target folder is still active inside the commit transaction, returning `409 Conflict` instead of creating orphaned files in trashed folders.
- **Storage, Backups & Updates**:
  - Persisted UI storage settings (`storage_mode`, `local_storage_limit`, `retention_days`, `oci_auth_mode`) now survive restarts even when default values exist in `.env`, and `install.sh` no longer hardcodes `STORAGE_MODE=local` as an active override.
  - Added a bounded acknowledgement timeout for the systemd updater trigger so the server automatically exits maintenance mode and reports a clear error if the updater helper is inactive.
  - Serialized manual backup creation with collision-free naming so concurrent backup requests no longer fail within the same second.
  - Updated `analytics.Tracker` dynamically when the local storage limit is changed in Settings, and preserved separate S3 files bucket configuration in Settings.
- **Search & Frontend UX**:
  - Escaped SQL `LIKE` wildcards (`%`, `_`, `\`) in file search queries.
  - Fixed selection state drift across filter/sort/page changes, empty-page pagination traps after deleting the last item on a page, upload queue option snapshots on retry, resumable upload server-session cleanup on terminal failure, and clean `Upload cancelled` reporting on abort.
  - Fixed Analytics period switching race conditions and added explicit error/retry UI; fixed Note Editor mobile/small-viewport action button reachability, draft auto-save timer cleanup on unmount/submit, and honest clipboard fallback toast; fixed Tag Editor no-op Save state and Software Update `"Not checked"` / `"Check failed"` status display.

## [2.5.0] — 2026-12-19

### Added
- **Sharing & Privacy (SQLite migration v7)**:
  - Public and private visibility for files and folders with automatic privacy inheritance across nested folders (existing files and folders default to `public` for full backwards compatibility; `owner_id` columns prepared for future v2.6.0 multi-user support).
  - Share links (`/s/{token}` and custom short URLs `/{slug}`) for both files and folders with conflict detection and reserved-route protection.
  - Password-protected share links hashed with Argon2id (`32 MiB`, `t=3`, `p=1`) under the existing concurrency semaphore and IP rate limiter, with signed `HttpOnly` unlock cookies invalidated immediately on password change or link revocation.
  - Expiring share links, configurable download limits, and atomic one-time download links (`HEAD`, metadata/text preview, and crafted `Range` requests cannot accidentally consume or bypass quotas).
  - Public folder share viewer with scoped breadcrumbs, subfolder browsing, and strict subtree isolation.
  - Compact **Share** modal (mobile bottom-sheet + desktop dialog) to toggle Public/Private access, create/edit/copy/revoke share links, and view download/view statistics.
- **Security**: Centralized access checks across all public, viewer, raw, thumbnail, text, and legacy (`/screenshots/*`, `/videos/*`, `/raw/*`) routes including deduplicated blobs; private and shared responses set `Cache-Control: private, no-store` and immediately invalidate `metaCache`.

## [2.4.0] — 2026-12-19

### Changed
- **Admin UI & Information Architecture**: Streamlined the Files workspace while preserving Claudy's monochrome `#0a0a0a` / light aesthetic — compact single-row upload bar with collapsible upload options (`Target / Expires / Pin`), unified collapsible **Filters** panel with active-count badge and dismissible filter chips, cleaner empty states, and a shared file action menu across Grid and List views.
- **Mobile-First & Touch UX**: Added one-handed bottom navigation (`Files`, `Analytics`, `Settings`) with iOS safe-area support (`viewport-fit=cover`), collapsible mobile telemetry summary so files appear above the fold, horizontal-scrollable section tabs and breadcrumbs without wrapping or clipping down to `320px`, touch-friendly **Select** mode, sticky mobile bulk action bar with `More` menu, bottom-sheet file actions, touch-accessible folder rename/move/trash controls, and full-screen mobile note editing.
- **Settings Organization**: Grouped Settings into clear sections (**System & Updates**, **Storage & Retention**, **Access & Integrations**, **Backups & Security**), added one-click upload URL copy, and moved **Logout everywhere** out of the top header into a dedicated **Active Sessions** section.
- **Analytics & Public Viewer**: Improved mobile stacking in Analytics (`Storage Breakdown` and scrollable `Top Files`), collapsed Markdown Table of Contents by default on mobile in Viewer, added an **Open PDF** action, and added `f` keyboard shortcut for fullscreen media.
- **Accessibility**: Added `:focus-visible` outlines, `prefers-reduced-motion` support, and horizontal overflow protection.

## [2.3.1] — 2026-12-19

### Fixed
- Fixed direct login to `/settings` or `/analytics` getting stuck on the loading spinner because the lazy-loaded tab component was not initialized after `handleLogin()`.
- Added automatic page reload in **Settings → Software Update** once the restarted service reports a new `current_version`, so the updated frontend bundle and footer version appear immediately.
- Cleaned up release notes rendering in **Settings → Software Update** to wrap lines cleanly and strip raw markdown bold markers.

## [2.3.0] — 2026-12-19

### Added
- **Virtual Folders**: Nested folders stored in SQLite (`folders` table, migration v6) with create/rename/move/delete, breadcrumbs navigation, drag-and-drop for files and folders, direct upload into the selected folder, and transactional cycle protection — without moving physical objects or changing short URLs.
- **Tags**: Tag creation, renaming, deletion, optional palette colors, multiple tags per file, autocomplete picker, bulk add/remove tags, and tag-based search & filtering.
- **Favorites**: Independent Favorites flag (separate from auto-delete pinning), dedicated **Favorites** section, star toggle, and bulk favorite/unfavorite actions.
- **Trash & Soft Delete**: Soft delete for files and folders with a dedicated **Trash** section, individual and bulk restore, permanent delete, Empty Trash confirmation, configurable retention (default 7 days), ability to disable Trash, and Trash space reporting. Trashed items immediately return `404` on all public, direct, viewer, and legacy routes (with immediate `metaCache` invalidation) and restore back to working URLs. Deduplicated blobs are only physically removed when no references remain.
- **Advanced Search, Filters & UX**: Search by filename, ID, language, and tag; combined filtering by type, folder, storage, tag, date range, file size, pinned, and favorites; backend sorting and pagination; right-click context menu; keyboard shortcuts (`/`, `Escape`, `Delete`, `Cmd/Ctrl+A`, `Shift+Click`).

### Fixed
- Fixed Software Update **Check for updates** hanging on `Checking GitHub releases... (0%)` and toggling `Download & Install` to `Updating...` by separating `checking` from installation `state`, clearing `checking` before building the response, and adding a 15-second timeout for GitHub release checks.
- Blocked trashed files from being exported via bulk ZIP downloads (`POST /api/admin/files/zip`).

## [2.2.2] — 2026-12-19

### Added
- **In-App Software Update System**: Added **Software Update** in Settings with `Manual`, `Notify` (default, 24h check), `Auto Patch`, and `Auto All` modes, release changelog preview, progress bar, and status/error reporting.
- **Cryptographic Release Verification & Trusted Release Workflow**: Embedded permanent Ed25519 public key, re-verifying `checksums.txt.sig` + SHA-256 + ELF (`linux/amd64`, `linux/arm64`) + `--version` + SQLite backup integrity directly before install. Separated tag-only `.github/workflows/release.yml` (binds binaries, `install.sh`, checksums, and signature to one tag; fails closed if unsigned or key mismatched).
- **Root-Isolated Systemd Helper & Readiness Gating**: `install.sh` installs a root-only-writable updater helper in `/usr/local/libexec/claudy-updater-<service>` with pinned CLI target paths, exclusive flock, symlink rejection, and ownership/permission preservation on install & rollback. Added `/api/ready` readiness probe and startup gating that pauses mutating requests and background cleanup until post-update verification completes.
- **Single-Source Versioning & Commit SHA**: Added root `VERSION` file, `--version` flag, `/api/info` `commit` SHA, and SemVer comparison supporting standard releases while keeping compatibility with historical `-hotfix.N` tags.

### Fixed
- Fixed `/api/info` returning hardcoded `2.2.1` instead of the installed release/hotfix tag.
- Fixed OCI config persistence (`oci_config_path`, `oci_profile`, `storage_mode`) across restarts while keeping Instance Principal and explicit env precedence.
- Fixed OCI lifecycle rule checks across all distinct configured buckets (`screenshots`, `videos`, `files`), distinguishing HTTP 404 (no policy) from API/permission errors.
- Switched OCI/S3 backfill listing to page-by-page streaming (`ListPages`) instead of buffering entire buckets in RAM.
- Capped stalled `409 Conflict` retries in resumable uploads and enabled safe cleanup of orphaned `resumable-*` temp files not referenced by active DB sessions.
- Fixed scheduled SQLite backups across frequent restarts using persisted timestamps, and displayed last local vs. cloud backup times separately in Settings.
- Hardened OBS Lua helper script creation (`umask 077` + `install -m 700` before writing token), enforced 32-byte minimum for `SESSION_SECRET`, and aligned `Caddyfile.example` (`2060MiB`) with backend `2 GiB` multipart uploads.

## [2.2.1-hotfix.1] — 2026-12-18

- Moved S3 credentials to a mode-0600 file beside SQLite, with migration, WAL cleanup and documented backup and restore.
- Added persistent session revocation on logout and an option to sign out all admin sessions.
- Tightened outbound address and OCI credential path checks, systemd and FFmpeg isolation, and API error handling. Added CSP and HSTS.
- Bounded resumable sessions, enforced content-based size limits at completion, batched expired-file cleanup and protected streaming transfers from idle connections.
- Corrected SQLite paths, rate-limiter capacity handling, multiline highlighting and deployment rollback after a restart failure.

## [2.2.1] — 2026-12-17

- Fixed revocation of the initial upload token and applied environment password rotation before accepting requests. A changed stored credential invalidates previous sessions. API tokens require exact scopes and a valid expiration when set.
- Serialized conflicting resumable writes, enforced disk reservations and file type limits, and confined storage and thumbnail operations to the storage root.
- SQLite migrations 4 and 5 queue failed deletions with their storage destination and size. Pending local files count toward quota. Unbound v4 entries stay suspended for manual review.
- Shared bucket aliases now use the same reference and pending-delete checks. Moves verify exact length and SHA-256 before releasing the source. Ambiguous multipart responses require a matching upload marker.
- File references and upload sessions now commit together. Setup and storage changes use transactions.
- Fixed S3 backup bucket selection and multipart completion validation. Added network deadlines and unified SigV4 query encoding.
- Restricted forwarded client addresses to loopback proxies, preserved analytics on failed flushes and limited backup pruning to Claudy snapshots.
- Isolated concurrent storage operations by content and filename. Destination changes return 409 during transfers.
- ZIP downloads stream to disk, report request errors and abort interrupted archives. The JSON endpoint remains compatible.
- Protected publication against overwrites, validated S3 listings and included distinct file buckets during recovery.
- Made WAL commits durable before physical cleanup and published verified SQLite snapshots atomically.

## [2.2.0] — 2026-12-17

### Added
- **Universal S3-Compatible Object Storage**: Added pure-stdlib SigV4 S3 backend with presets for AWS S3, Cloudflare R2, Oracle S3-compatible, Backblaze B2, MinIO, Wasabi, DigitalOcean Spaces, Hetzner, and custom endpoints (streaming multipart uploads >64 MiB, bucket discovery, read/write probe testing, and UI support in Setup Wizard and Settings) — zero new external dependencies in `go.mod`, while preserving official `oci-go-sdk/v65` and Instance Principal.
- **Runtime Tuning Flags**: Added `SYNC_UPLOADS` (default `true` for crash-safe `fsync` on uploads) and `LOG_REQUESTS` (default `false` to skip verbose 200 GET/HEAD logs).

### Changed
- **SQLite & Analytics Performance**: Split SQLite WAL into dedicated writer (`MaxOpenConns=1`) and reader (`MaxOpenConns=4`, `query_only=ON`) pools with prepared statements, additive indexes (`idx_files_pinned_uploaded`, `idx_files_storage_path`), single-scan `StorageUsage` with 2-second generation-invalidated caching, atomic `DeleteFileAndReleaseBlob`, and dirty-tracked analytics flushing.
- **Zero-Copy Streaming & HTTP**: Enabled `sendfile(2)` via `ReadFrom`/`Unwrap` on response wrappers, skipped gzip on binary media/thumbnails/health/Range requests, increased streaming buffer pools to `256 KiB`, pre-serialized `/api/health`, and replaced stop-the-world `runtime.ReadMemStats` with lock-free `runtime/metrics`.
- **Thumbnail Resizer & Go Runtime**: Added typed fast paths (`RGBA`, `NRGBA`, `YCbCr`, `Paletted`) to `resizeAreaFast` (cutting allocations from 172k to 42 per 1600×1200 image), 64 KiB buffered I/O, and safe default `GOGC=50` + `GOMEMLIMIT=64 MiB` (without forced per-login GC).

### Security
- **S3 & Webhook SSRF Hardening**: Enforced DNS-resolved IP checks (no fallback on DNS failure), blocked IMDSv1/v2 (`169.254.0.0/16`, `fe80::/10`, `fd00:ec2::254`, `100.100.100.200`, `metadata.google.internal`, `instance-data`), required HTTPS for managed cloud S3 presets, validated S3 object keys against traversal/control chars, and disabled redirects on S3 and webhook requests.
- **Filesystem & Upload Hardening**: Rejected symlinks in local storage paths, OCI key files (with 64 KiB cap), and session secret files; added rate limiting on `POST /api/uploads` and temp-path confinement; enforced `expires_at` cleanup even when `RETENTION_DAYS=0`.

## [2.1.2] — 2026-12-16

### Changed
- **Argon2id Memory Optimization**: Reduced default Argon2id memory parameter from `64 MiB` to `32 MiB` (`m=32768`, `t=3`, `p=1`, 16-byte random salt, 32-byte key) to match legacy `scrypt` peak RAM (~67.5 MiB on Oracle E2.1.Micro, 2× lower than 64 MiB and 21% faster than `scrypt`).
- **No Automatic Downgrade**: Existing stronger hashes (e.g. `64 MiB` Argon2id) remain fully compatible and are never automatically downgraded on login; legacy `scrypt` and weaker hashes continue to upgrade transparently.

### Added
- **Explicit Admin Password Rehash API**: Added `POST /api/admin/auth/rehash` (session + CSRF + same-origin + current password verification + rate limiting) so operators can explicitly re-hash their existing password to current Argon2id defaults without changing the password.

## [2.1.1] — 2026-12-16

### Security & Authentication
- **Argon2id Password Hashing**: Migrated admin password hashing to `golang.org/x/crypto/argon2` (`m=64 MiB`, `t=3`, `p=1`, 16-byte random salt, 32-byte key) in standard PHC format (`$argon2id$v=19$m=65536,t=3,p=1$...`).
- **Transparent Hash Migration**: Legacy `scrypt` hashes and plaintext `.env` `ADMIN_PASSWORD` values automatically upgrade to Argon2id on successful login without resetting passwords or breaking existing sessions.
- **RAM-Exhaustion Protection**: Added a concurrency limiter for password hashing (`MAX_CONCURRENT_HASHES=1` by default for low-RAM servers) and a global authentication rate limiter alongside per-IP rate limiting, returning HTTP `429` with `Retry-After` under load.
- **Independent Session Secret**: Removed password-derived session signing keys; Claudy now uses an independent 32-byte cryptographically random `SessionSecret` stored in a dedicated `0600` file (`SESSION_SECRET_FILE`, default `./data/session.key`) outside SQLite and its backups (explicit `SESSION_SECRET` env var still takes precedence).
- **Unchanged Fast Hashes**: Kept SHA-256 for high-entropy API tokens and file deduplication.

## [2.1.0] — 2026-12-16

### Added
- **Universal Storage Modes**: `local` (default for fresh installs, without initializing OCI SDK), `object` (Oracle Object Storage), and `hybrid` (Local SSD + OCI with per-type routing).
- **OCI Config & Auto-Discovery**: Support for OCI config files / API keys alongside Instance Principal, read-only compartment & bucket discovery, and non-destructive read/write probe testing.
- **Web Setup Wizard**: Multi-step initial setup protected by a one-time cryptographic `X-Setup-Token`, permanently locked after completion; full headless `.env` support preserved.
- **Storage Settings Panel**: Mode switcher with safety checks preventing disabling a backend that still contains files, plus per-type routing controls.
- **Public Capabilities API**: `GET /api/info` returning version, API version, upload limits, license, optional `source_url`, and feature flags.
- **Markdown Enhancements**: Lazy-loaded Mermaid diagrams (`securityLevel: 'strict'`) and KaTeX inline/block math (`trust: false`) with complexity caps and light/dark theme sync.
- **Self-Hosted Packaging**: Universal `install.sh`, parameterized `deploy.sh`, GitHub Actions CI/release workflow, official `AGPL-3.0-only` `LICENSE`, English and Russian documentation.

### Changed
- Unified entire dark UI, navbar, footer, overscroll, and favicon to a crisp `#0a0a0a` monochrome palette.
- Migrated SQLite schema safely to v3 (`app_settings` table) while preserving backward compatibility with existing hybrid production installations.

## [2.0.0] — 2026-12-16

### Added
- Rebranded to **Claudy** with monochrome SVG logo and clean short URLs (`/{id}` universal viewer, `/{id}.{ext}` direct file, 12-char Base62 IDs).
- Arbitrary file type support (images, video, audio, PDF, archives, code, text, binaries) with sandboxed `attachment` serving for active formats (`.html`, `.svg`, `.js`, `.xml`).
- Resumable chunked uploads (`/api/uploads/*`), SHA-256 deduplication (`blobs` table), streaming bulk ZIP downloads (`ZIP Store`), pinning, custom retention, and live SSD ↔ OCI file migration.
- Built-in Markdown (GFM) & code Pastebin/Gist with Split live editor, `Cmd/Ctrl + V` image paste, syntax highlighting, and DOMPurify XSS sanitization.
- Single-worker background thumbnail generator (≤25 MP image guard + optional FFmpeg video thumbnails).
- Batched traffic analytics, storage threshold alerts (70/85/95% + optional webhook), scoped SHA-256 API tokens, and daily verified SQLite `VACUUM INTO` backups.

### Removed
- Removed legacy `/upload`, `/health`, and `/admin` API aliases (legacy public media links `/screenshots/*`, `/videos/*`, `/raw/*`, `/v/*` preserved).

## [1.0.0] — 2026-12-15

### Added
- Initial Go + Svelte 5 + SQLite WAL + Oracle Object Storage release with streaming uploads, HTTP Range / ETag / 304, admin panel, and macOS OBS Lua integration.
