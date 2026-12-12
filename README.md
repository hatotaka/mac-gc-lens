# Mac GC Lens

**Find the folders and files using space on your Mac’s internal SSD.**

[日本語](README.ja.md)

Use Mac GC Lens when your Mac is running low on space and you want to know where to look first.

- **Find large folders and files.** Start a scan and follow the largest rectangles in the space map or the first entries in the size-sorted list. To check your home folder, open **Data → Users → your username**. Select a file to see its full path and allocated size so you can decide what to review or move.
- **Investigate space the files don’t account for.** Compare APFS usage with the scanned file totals. Check for unreadable locations and listed snapshots to decide what to investigate next. The difference can have several causes, and snapshot sizes are available separately in Disk Utility.

The scan is read-only. File sizes help you prioritize what to review. Free space recovered can differ because APFS files and snapshots can share blocks.

## Requirements

- macOS with APFS volumes on an internal physical SSD and the built-in `diskutil` utility.
- Go 1.26 or newer to build. No third-party Go packages or frontend build tools are required.
- A browser with JavaScript enabled and a normal user account with permission to run `sudo`.

Build targets are Apple Silicon (`arm64`) and Intel (`amd64`). Intel builds are cross-compiled; runtime behavior on Intel has not been verified. Windows, Linux, internal HDDs, external disks, network volumes, and non-APFS filesystems are outside the scan scope.

## Build and run

From the source directory:

```sh
make build
./bin/mac-gc-lens
```

Enter your sudo password in the terminal, then choose **Start scan** in the browser. Stop the server with **Ctrl+C** in the terminal.

Run the application as your normal user. It launches only the scanner as root; the browser server stays unprivileged. If sudo credentials expire before another scan, exit and restart the application to authenticate again.

Options:

```sh
./bin/mac-gc-lens -no-open       # Print the URL without opening a browser
./bin/mac-gc-lens -port 8765     # Use a particular localhost port
./bin/mac-gc-lens inspect        # Print APFS usage and snapshot inventory as JSON
```

Without `-port`, the application selects an available port. `-no-auth` skips initial authentication for diagnostics; scanning still needs valid sudo credentials. Open the complete printed URL, including the `#` fragment.

## Explore

- Choose a rectangle or a folder in the list to see its contents. Use the breadcrumb links or **Parent folder** to return.
- Home folders are under **Data → Users**. Data paths are shown from `/System/Volumes/Data` to distinguish them from the System volume.
- Choose a file to see its full path, allocated size, and logical size. Select the path to copy it.
- Filter names in the current folder and page through 100 items at a time. The space map shows the largest 80 items plus a combined remainder.
- Switch **English / 日本語** at any time. The initial language follows the browser’s Japanese preference, otherwise English. Only the language preference is saved in browser storage.

Choose **Size to display → Private size** to rank folders and files by the sum of their non-shared file storage. APFS clones can show bytes under **Allocated size** and zero under **Private size**. Unknown values are marked, and folder totals include only measured values. A single hard link cannot free the linked file's data. Shared space can become free when all remaining references are removed, so a folder's total can differ from the space recovered by removing it.

When macOS supplies the APFS clone reference count, file details show it and link to other scanned paths sharing the same data. Multiple hard links to one file can appear as separate paths but share a single reference in that count. The count can also include references outside the scanned paths. Ordinary copies stored independently are outside the APFS clone count.

## Physical usage and file accounting

The SSD accounting section shows OS-reported usage for each APFS container and volume, including snapshots and unmounted volumes. Compare each volume with its measured files, scan state and unreadable locations. Capacity information is measured before the file scan; its timestamp appears in the UI.

The difference may include snapshots, unscanned or unreadable paths, metadata and changes during scanning. Shared APFS blocks can also make file totals exceed physical usage. The difference is not a snapshot-size or removable-space estimate. Free space is shared within each container and is not added once per volume.

Snapshots are listed per volume. The standard `diskutil` snapshot inventory does not provide individual sizes, so they are shown as unavailable. To check them, open Disk Utility → View → Show APFS Snapshots, select the volume and inspect Private Size and Size. Snapshot storage is already included in OS-reported usage; do not add it again.

Physical SSD capacity, APFS capacity and capacity outside APFS are shown separately. Space outside APFS includes other partitions and partition maps; its contents and used space are not measured. `inspect` also returns capacity and snapshot inventory as JSON.

## Scan progress and limitations

The UI shows the operation in progress, its full target path, elapsed time, and the last operation to return. An independent reporter continues to notify the UI while a filesystem call is waiting. A call lasting 10 seconds is marked as long-running; missing notifications for 5 seconds are indicated separately. A slow OS call is not skipped automatically and can delay cancellation.

**Results are held in memory. Exiting the server loses all results.** Stopping a scan retains partial results only while the same server remains open. Scanning again replaces those results. There is no disk persistence, restart recovery, or incremental update support.

Allocated size is `st_blocks × 512`; logical size is `st_size`. Directory metadata is included. Units are decimal (1 GB = 1,000,000,000 bytes). Symbolic links are not followed; hard links are counted at the first reference encountered.

System and Data volumes are scanned separately. External disks and mounted disk images are not traversed, but their backing files on the internal SSD are counted. Unmounted or locked APFS volumes are reported without mounting them.

APFS clones, shared blocks, snapshots, metadata, unmounted volumes, unreadable paths, and files changed during scanning can make file totals differ from container usage. **A reported size is not a prediction of space freed by deletion.** A complete scan is not a point-in-time filesystem snapshot. Millions of entries can require substantial memory.

macOS can deny access even to root. Unreadable paths are listed as unmeasured, rather than silently counted as zero bytes. If necessary, grant **Full Disk Access** to the terminal used to launch the tool and restart it. The tool does not change system privacy settings. OS and `diskutil` diagnostics are shown in their original language beneath translated descriptions.

## Local access

The server binds only to `127.0.0.1` and protects its API with a random token generated at startup. The URL grants access to file names, paths, and sizes; keep it private. The application contains no file-content, deletion, or arbitrary-command API and does not send scan results to an external service.

Do not rebuild or replace an executable while a scan from it is running. `make build` uses a temporary output and rename to avoid overwriting an executable’s inode in place.

## Development

```sh
make test      # Go race tests, go vet, and UI tests (requires Node.js 24+)
make cross     # Build both macOS architectures in dist/
```

Go tests cover accounting, mount boundaries, hard links, symlinks, access failures, cancellation, restart of scans within a server, API authentication, and blocked-operation reporting. UI tests cover the map’s area ratios, safe name rendering, both languages, translation keys, and navigation preservation during language changes. CI runs these checks on macOS. Builds use `-trimpath`; generated binaries are ignored by Git.

## License

[MIT](LICENSE).
