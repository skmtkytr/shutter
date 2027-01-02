# shutter

Import Sony and Insta360 Luna Ultra photos and videos from your Mac’s built-in SD slot to an SMB share. Shutter sorts files by capture date, remembers SHA-256 verified copies, and leaves the originals on the card. Run it from Terminal, open the menu bar panel, or enable automatic imports.

## Install

Use [mise](https://mise.jdx.dev/) to install the prebuilt macOS release and ExifTool. The [public releases](https://github.com/skmtkytr/shutter/releases) include Apple silicon and Intel binaries. No GitHub login, token, or Go toolchain is required.

```sh
mise use -g github:skmtkytr/shutter@0.6.0 exiftool@13.72
```

If mise reports a 404 for Shutter, download the archive for your Mac from [GitHub Releases](https://github.com/skmtkytr/shutter/releases/tag/v0.6.0), verify it against `checksums.txt`, and extract `shutter` into a directory on your `PATH`. Install ExifTool separately with `mise use -g exiftool@13.72`.

If your shell does not have mise activated, prefix the commands below with `mise exec --`, for example `mise exec -- shutter doctor`.

## First import

### 1. Connect the share

In Finder, press **Command-K** and connect to `smb://example._smb._tcp.local/share`. Replace `example` and `share` with your server and share names. Save the credentials in Keychain if you want automatic reconnection.

Shutter checks the SMB server, share name, and mount point before writing. The current release expects a Bonjour URL in the format above. Keep credentials and subdirectories out of the URL.

### 2. Configure Shutter

Run this block to create `~/.config/shutter/config.toml`. It leaves an existing configuration in place.

```sh
(
umask 077
mkdir -p ~/.config/shutter
config=~/.config/shutter/config.toml
if [ ! -e "$config" ] && [ ! -L "$config" ]; then
  cat > "$config" <<'TOML'
[camera]
models = ["ILCE-7CM2"]

[nas]
url = "smb://example._smb._tcp.local/share"
mountpoint = "/Volumes/share"

[import]
photos = "photos"
videos = "video"
date_format = "20060102"

[behavior]
stage = false
verify = true
auto_eject = true
notify = true
TOML
fi
)
```

Open the file with `open -e ~/.config/shutter/config.toml`. Set `models` to the camera model identifiers in your media metadata. The example uses the Sony α7C II. Match `url` and `mountpoint` to the share you mounted in Finder.

To enable Luna Ultra, add the exact entry `"Insta360 Luna Ultra"` to `[camera]`. For both cameras, use `models = ["ILCE-7CM2", "Insta360 Luna Ultra"]`. For Luna alone, use `models = ["Insta360 Luna Ultra"]`.

The photo and video paths are relative to the share. With the example settings, a RAW and JPEG pair captured on May 12, 2026 goes to `photos/20260512/`. A clip from that day goes to `video/20260512/`. The date format uses Go’s reference date.

### 3. Preview the card

Insert the card in the built-in reader. External USB readers are excluded.

```sh
shutter doctor
shutter import --dry-run
```

`doctor` checks the configuration, tools, card, and mounted share. The dry run lists candidate paths without mounting the share, copying files, recording history, or ejecting the card. It does not determine which files already exist on the NAS.

### 4. Start an import

- **Terminal** — Run `shutter import`.
- **Menu bar** — Run `shutter menu` and leave the terminal open. Click the camera icon and select the import button above the two folder buttons. The interface is in Japanese.

The sample configuration enables verification, notifications, and automatic ejection after a successful import. **Leave the card inserted until the import finishes.** Check the destination before formatting the card.

## Eject the card before the NAS upload finishes

Set `stage = true` under `[behavior]` to use the Mac’s storage for photos and videos. Existing configurations keep direct imports by default.

1. Run `shutter import`. Shutter copies new media into `~/Library/Application Support/shutter/staging/`, computes SHA-256 as it reads the SD card and verifies the local copy. It commits a manifest under `queue/` before automatic ejection. You can import without a NAS connection if the Mac has enough space.
2. Wait for macOS to eject the card. If `auto_eject` is off, eject it in Finder after local verification. **Keep the originals on the card until the NAS upload succeeds.**
3. Run `shutter upload` or click the NAS button in the menu. For unattended transfers, install the upload LaunchAgent below. The upload works without the SD card and another card can be imported while it runs.

Shutter verifies the NAS copy, restores file and folder timestamps, and records the result before removing the local batch. On a network failure, reconnect and run `shutter upload` again. Incomplete batches may be checked again. A crash during a local copy, before a batch is committed, or during cleanup may leave unreferenced files in the staging directory. Check the card and the NAS before manually removing any leftovers. Keep the staging and queue directories together. Leave the destination and camera settings unchanged until the queue is empty. Turning staging off affects future imports. Already queued jobs still upload.

Shutter reserves 10 GiB of free space when deciding whether a batch fits. If space is insufficient, it uses direct import instead and the card must stay inserted until NAS verification succeeds. The same applies to `shutter import --full-verify`. A dry run neither queues files nor starts an upload.

## Monitor progress

Click the camera icon to see separate SD and NAS progress, open a destination in Finder or start either job. The detailed panel follows the SD import when both jobs are active. The SD status indicates when automatic ejection has succeeded. The NAS status indicates whether queued backups are waiting, transferring, on hold or complete.

- **Overall progress** shows file counts and the combined size of fully processed files. A file counts once, even if Shutter reads it several times. Files skipped using verified metadata count toward this total.
- **Current file** shows the file name, position in the queue, and progress through the current step. For example, the first of 16 clips may show 3.25 GB of 11.21 GB copied while the completed count is still zero. A new bar starts when Shutter switches from copying to verification. Only the SD job needs the card.
- **Speed and time remaining** are estimates. The step estimate uses the average byte rate since that step began. The overall estimate uses elapsed time and the sizes of completed files that required content reads. It needs at least one such file and includes time spent verifying and saving. Speeds use decimal units. When updates stall, the panel hides stale estimates.

The menu refreshes while open. If an older importer is running, the menu can still show file counts. An optional local `live-<PID>.json` sample beside `progress.json` can supply missing byte counters for that run. The menu ignores stale samples or mismatched jobs. New imports report bytes directly.

Starting the menu alone does not start an import. The menu and command line share a lock for card access and a separate lock for NAS writes. Closing the menu does not disable a separate LaunchAgent.

| Command | Purpose |
| --- | --- |
| `shutter status` | Check the card and SMB connection |
| `shutter upload` | Upload verified local batches and retry outstanding transfers |
| `shutter history` | List recorded import times and counts |
| `shutter doctor` | Diagnose configuration, dependencies, and mounted volumes |

Shutter stores card progress in `~/.config/shutter/progress.json`, NAS progress in `upload.json`, and completed backup history in `history.log` under the same directory. A check with no card present leaves the last result visible.

## Enable automatic imports (optional)

After a successful manual import, run the following block in zsh. It registers a per-user LaunchAgent that runs `shutter import` when a volume mounts and every five minutes while you are logged in. Skip this step if you already manage an import job. macOS may prompt for access to removable or network volumes.

```zsh
(
  set -eu
  label=com.skmtkytr.shutter
  plist="$HOME/Library/LaunchAgents/$label.plist"
  mkdir -p "$HOME/Library/LaunchAgents" "$HOME/Library/Logs"
  if [[ -e "$plist" || -L "$plist" ]]; then
    echo "Existing LaunchAgent found at $plist"
    exit 1
  fi
  bin=$(whence -p mise)
  plutil -create xml1 "$plist"
  plutil -insert Label -string "$label" "$plist"
  plutil -insert ProgramArguments -json '["exec","--","shutter","import"]' "$plist"
  plutil -insert ProgramArguments.0 -string "$bin" "$plist"
  plutil -insert WorkingDirectory -string "$HOME" "$plist"
  plutil -insert EnvironmentVariables -json '{"MISE_AUTO_INSTALL":"false","MISE_EXEC_AUTO_INSTALL":"false"}' "$plist"
  plutil -insert StartOnMount -bool YES "$plist"
  plutil -insert StartInterval -integer 300 "$plist"
  plutil -insert StandardErrorPath -string "$HOME/Library/Logs/shutter.log" "$plist"
  plutil -lint "$plist"
  launchctl bootstrap "gui/$(id -u)" "$plist"
)
```

### Automatic upload for staged imports

With `stage = true`, install this second job in zsh. It runs at login and checks for pending uploads every minute, even without an SD card. No upload takes place when the queue is empty.

```zsh
(
  set -eu
  label=com.skmtkytr.shutter.upload
  plist="$HOME/Library/LaunchAgents/$label.plist"
  mkdir -p "$HOME/Library/LaunchAgents" "$HOME/Library/Logs"
  if [[ -e "$plist" || -L "$plist" ]]; then
    echo "Existing LaunchAgent found at $plist"
    exit 1
  fi
  bin=$(whence -p mise)
  plutil -create xml1 "$plist"
  plutil -insert Label -string "$label" "$plist"
  plutil -insert ProgramArguments -json '["exec","--","shutter","upload"]' "$plist"
  plutil -insert ProgramArguments.0 -string "$bin" "$plist"
  plutil -insert WorkingDirectory -string "$HOME" "$plist"
  plutil -insert EnvironmentVariables -json '{"MISE_AUTO_INSTALL":"false","MISE_EXEC_AUTO_INSTALL":"false"}' "$plist"
  plutil -insert RunAtLoad -bool YES "$plist"
  plutil -insert StartInterval -integer 60 "$plist"
  plutil -insert StandardErrorPath -string "$HOME/Library/Logs/shutter-upload.log" "$plist"
  plutil -lint "$plist"
  launchctl bootstrap "gui/$(id -u)" "$plist"
)
```

These jobs run independently of the menu. Check `~/Library/Logs/shutter.log` or `~/Library/Logs/shutter-upload.log` if a job stalls. If registration fails after a plist is created, inspect it before retrying. The setup blocks refuse to overwrite existing files.

Wait for both jobs to finish and confirm the NAS backup before disabling automation. To unload the jobs and move their plists to your home directory, run the following for the agents you installed.

```zsh
for label in com.skmtkytr.shutter com.skmtkytr.shutter.upload; do
  plist="$HOME/Library/LaunchAgents/$label.plist"
  [[ -f "$plist" ]] || continue
  launchctl bootout "gui/$(id -u)/$label" && mv -i "$plist" ~/
done
```

## What gets copied

| Card path | Media | Default destination |
| --- | --- | --- |
| Sony `DCIM/` (except `Camera01/`) | ARW, JPEG, HEIF | `photos/YYYYMMDD/` |
| Sony `PRIVATE/M4ROOT/CLIP/` | MP4 | `video/YYYYMMDD/` |
| Luna `DCIM/Camera01/` | JPG, JPEG, DNG | `photos/YYYYMMDD/` |
| Luna `DCIM/Camera01/` | MP4 | `video/YYYYMMDD/` |

Shutter reads metadata in batches of up to 64 files. Sony XML sidecars help identify the camera and the local capture date for videos. The XML files stay on the card. If a camera or capture date cannot be verified, the scan stops before copying. Sony videos need a timestamp with a time zone.

### Luna Ultra limits

For automatic imports, use a microSD card in an SD adapter in the built-in reader. Internal camera storage and USB connections are outside the scope of the SD importer. Shutter accepts Luna files directly inside `DCIM/Camera01/` only. Each LRV preview requires an MP4 with the same filename stem or a matching `VID_` stem in place of `LRV_`. The importer also pairs an `LRV_` preview numbered `01` with a `VID_` master numbered `00` when their timestamp and sequence number match. Previews and the DCIM index files `fileinfo_list.list` and `.editinfo_list.list` stay on the card. An orphan preview or an unsupported media file stops the import and leaves the card mounted. See the [Luna Ultra guide](https://www.insta360.com/guide/lunaultra) and [SD card file formats](https://onlinemanual.insta360.com/lunaultra/en-us/operation-tutorials/sdcard-file-storage/file-format).

Shutter runs ExifTool with `-ee` only for Camera01 MP4s to read embedded metadata. The full model `Insta360 Luna Ultra` can stand alone. The short model `Luna Ultra` requires make `Insta360`. A conflicting make stops the import. Filenames never establish camera identity.

Luna videos use a zoned capture time when available. Otherwise, Shutter reads camera-local time from a valid name such as `VID_20261231_235959_00_001.mp4`. Renaming a clip can remove this fallback. Photos require a metadata date.

### Existing backups and interruptions

Shutter compares same-name files at the intended destination. It also checks older layouts that kept the original DCIM folder names or stored clips directly in the video folder. Matching content is skipped. The first comparison reads both files and can take time over SMB.

If the destination name is taken by different content, Shutter adds the SHA-256 digest to the new filename. Renaming or moving a backup can cause a later import to copy it again.

On shares without exclusive rename support, Shutter creates the final file exclusively and verifies it after writing. The file may be visible while it is still being written. A disconnection or forced exit can leave a partial file. Keep the card, resolve the reported error, and run the import again.

### Incremental verification

By default, Shutter keeps a local record of SHA-256 matches in `~/.config/shutter/verified-<VOLUME-UUID>.json`. On later imports it checks the card path, configuration, video sidecar, and the actual backup path, including legacy folders and conflict suffixes. It compares sizes, modification times, file IDs and macOS change times. For FAT and exFAT cards it uses creation time instead of file IDs and change times, which may vary across mounts. On macOS it fetches backup attributes by directory where supported. Unchanged matches skip ExifTool and content reads on both drives. A new copy made with `verify = false` must pass a later SHA-256 comparison before it can be reused.

When upgrading from v0.3.0, adding only `"Insta360 Luna Ultra"` preserves existing Sony verification records. Shutter rechecks Camera01 files. Other configuration changes invalidate the cache.

Missing or changed files go through the normal import checks. A missing volume UUID or an unreadable or corrupt record forces a fresh scan. Dry runs ignore these records and leave them untouched.

Metadata checks can miss changes that preserve all recorded attributes. Run `shutter import --full-verify` to read and compare media again, verify new copies even if verification is disabled in the configuration, and refresh the records after success. A full verification clears prior matches for the card before scanning. If it stops early, the next import performs a fresh scan.

### Timestamps

Shutter preserves the source modification time and, where supported, the creation time. It checks modification times to microsecond precision after closing the writer, even with `verify = false`. If that check fails, the import stops and the card stays mounted.

After adding a file, Shutter applies the source parent folder’s timestamps to the destination date folder. If multiple source folders contribute to one date, the last file added determines the folder timestamps. Ordinary duplicate checks leave existing timestamps alone. A retry can finish a pending timestamp update.

## Development

Review the repository’s `mise.toml` before trusting it. From a local checkout, run the following commands.

```sh
mise trust
mise install
mise run check
```

The checks build the CLI, lint the code, and run race-enabled tests in temporary directories without a physical card or NAS. The menu bar requires macOS and cgo. Pushing a `vX.Y.Z` tag triggers the release workflow for macOS arm64 and amd64 archives and their checksums.
